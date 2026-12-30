// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
	usagepkg "github.com/ostendorf-cloud/windkraft/internal/usage"
)

const (
	// eventLineLimit is the longest line of the event stream that is read for an
	// event. A longer line still goes to the spool, cut at this size.
	eventLineLimit = 4 << 20
	// stderrNoteLimit is how much of the last error line goes into the reason of a failed start.
	stderrNoteLimit = 300
)

// stream is what the readers of a headless agent learned from its output. The
// monitor reads it on every tick.
type stream struct {
	mu        sync.Mutex
	sessionID string
	final     bool
	finalAt   time.Time
	failure   string
	limit     agent.UsageLimit
	stderr    string // the last line of the error output that was not empty
	open      []agent.OpenCommand
}

// take merges one event into the state.
func (s *stream) take(e agent.Event, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.SessionID != "" {
		s.sessionID = e.SessionID
	}
	if e.Final && !s.final {
		s.final, s.finalAt = true, now
	}
	if e.Failure != "" && s.failure == "" {
		s.failure = e.Failure
	}
	if e.UsageLimit.Hit && !s.limit.Hit {
		s.limit = e.UsageLimit
	}
	if e.CommandStarted != nil {
		s.open = append(s.open, *e.CommandStarted)
	}
	if e.CommandEnded != "" {
		s.open = slices.DeleteFunc(s.open, func(c agent.OpenCommand) bool { return c.ID == e.CommandEnded })
	}
}

func (s *stream) setStderr(line string) {
	s.mu.Lock()
	s.stderr = line
	s.mu.Unlock()
}

// snapshot returns a copy of the state.
func (s *stream) snapshot() (c struct {
	sessionID, failure, stderr string
	final                      bool
	finalAt                    time.Time
	limit                      agent.UsageLimit
	open                       []agent.OpenCommand
},
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.sessionID, c.failure, c.stderr = s.sessionID, s.failure, s.stderr
	c.final, c.finalAt, c.limit = s.final, s.finalAt, s.limit
	c.open = slices.Clone(s.open)
	return c
}

// spoolLines copies the lines of a pipe to the spool, so the live output shows what
// the agent prints. Each line ends with CR LF, as a terminal shows it. The lines of
// both pipes never mix in the middle. onLine gets every line that is short enough to
// be an event.
func (r *Runner) spoolLines(run *run, pipe io.Reader, mu *sync.Mutex, onLine func(line []byte)) {
	rd := bufio.NewReaderSize(pipe, 64<<10)
	var line []byte
	over := false
	for {
		frag, prefix, err := rd.ReadLine()
		if len(line)+len(frag) > eventLineLimit {
			over = true
			frag = frag[:max(0, eventLineLimit-len(line))]
		}
		line = append(line, frag...)
		if !prefix && (err == nil || len(line) > 0) {
			mu.Lock()
			if werr := run.appendOutput(append(line[:len(line):len(line)], '\r', '\n'), r.o.Now()); werr != nil {
				run.log.Error("spool output", "error", werr)
			}
			mu.Unlock()
			if !over && onLine != nil {
				// What is read from the line is kept and sent on, so it is clean.
				clean, _ := run.secretSet().Redact(string(line))
				onLine([]byte(clean))
			}
			line, over = line[:0], false
		}
		if err != nil {
			return
		}
	}
}

// tellHeadless starts the session of a headless agent that stood still again, once, with a
// message about it: there is no terminal to type into. out and ps are how the first start ended,
// began when it began, spec and prior what it was started with.
func (r *Runner) tellHeadless(ctx context.Context, run *run, f *wire.Start, adapter agent.Adapter, h agent.Headless, prep workspace.Prepared,
	box *runBox, spec agent.Spec, prior *workspace.UsageTotal, began time.Time, out outcome, ps *os.ProcessState,
) (outcome, *os.ProcessState, error) {
	lines := stillLines(run, out.tell.commands)
	id := out.sessionID
	if id == "" && spec.Resume {
		id = spec.AgentSessionID
	}
	if id == "" || !h.ResumeWith(id) {
		out.exitNote = stillReason(out.tell.since, "its session cannot be resumed", lines)
		return out, ps, nil
	}
	if run.stopRequested() {
		out.stopped = run.stopReason() == stopServer
		out.shutdown = run.stopReason() == stopShutdown
		return out, ps, nil
	}
	left := time.Duration(f.TimeoutSecs)*time.Second - r.o.Now().Sub(began)
	if left < time.Second {
		out.timedOut = true
		return out, ps, nil
	}
	next := *f
	next.TimeoutSecs = int64(left / time.Second)
	// The tokens the first start counted are not counted again. A session that began with it and
	// reported none so far has all of them still to report.
	switch {
	case out.usageTotal != nil:
		prior = out.usageTotal
	case !spec.Resume:
		prior = &workspace.UsageTotal{AgentSession: id}
	}
	spec.Resume, spec.AgentSessionID = true, id
	spec.Message = stillMessage("The runner ended your program because nothing had happened for "+stillFor(r.o.StillLimit)+".", lines, true)
	run.log.Warn("resuming the session of the agent with a message", "seconds_left", next.TimeoutSecs)
	again, ps, err := r.launch(ctx, run, &next, adapter, prep, box, spec, prior)
	if again.usageTotal == nil {
		again.usageTotal = out.usageTotal
	}
	if again.sessionID == "" {
		again.sessionID = id
	}
	return again, ps, err
}

// usageEvent is a request of the usage report.
type usageEvent = usagepkg.Event

// usageSince turns the totals of an agent session into the tokens of this run. Agents
// such as Codex report the tokens of the whole thread with every turn, so a resumed
// session would count the earlier runs again.
//
//   - A session that starts fresh has no earlier tokens.
//   - A resumed session subtracts the totals kept from the earlier runs of the same
//     agent session. A total below the kept one is a new start, so nothing is subtracted.
//   - A resumed session whose earlier totals are unknown (another host, a lost file, a
//     session of an older runner) reports nothing: the total would count tokens of runs
//     that were reported before, or never, and no number is the honest answer. It
//     returns false.
func usageSince(total usagepkg.Event, thread string, resumed bool, prior *workspace.UsageTotal) (usagepkg.Event, bool) {
	var base workspace.UsageTotal
	switch {
	case prior != nil && prior.AgentSession == thread:
		base = *prior
		if total.InputTokens < base.InputTokens || total.OutputTokens < base.OutputTokens ||
			total.CacheReadTokens < base.CacheReadTokens || total.CacheCreationTokens < base.CacheCreationTokens {
			base = workspace.UsageTotal{}
		}
	case resumed:
		return usagepkg.Event{}, false
	}
	d := total
	d.InputTokens -= base.InputTokens
	d.OutputTokens -= base.OutputTokens
	d.CacheReadTokens -= base.CacheReadTokens
	d.CacheCreationTokens -= base.CacheCreationTokens
	return d, true
}

// runHeadless starts an agent without a terminal. Standard input is closed, the
// output goes through pipes into the spool line by line, and each line of standard
// output goes to the adapter as an event. No start-up screen can stop it and no key
// is ever typed. It ends with the process, the timeout, a stop, the result file, a
// failure the agent reported, or the end of the turn: after that the agent gets the
// settle time to finish the result file, then it is terminated, because a program
// may stay alive after its last event. The first call of a run announces the start.
func (r *Runner) runHeadless(ctx context.Context, run *run, f *wire.Start, adapter agent.Adapter, h agent.Headless, prep workspace.Prepared, box *runBox, spec agent.Spec, prior *workspace.UsageTotal) (outcome, *os.ProcessState, error) {
	command, err := h.HeadlessCommand(spec)
	if err != nil {
		return outcome{}, nil, fmt.Errorf("build the agent command: %w", err)
	}
	var credential launchCredential
	cmd, endUsage, usageEnabled, err := r.agentCommand(ctx, run, f, adapter, prep, box, command, &credential)
	if err != nil {
		return outcome{}, nil, err
	}
	defer endUsage()
	defer cmd.Close()
	var usage *usageLog
	if r.o.Usage {
		if usage, err = openUsageLog(run.runDir(), run.log); err != nil {
			run.log.Warn("the agent runs without usage collection", "error", err.Error())
			usage = nil
		} else {
			defer usage.close()
		}
	}

	// A nil standard input is the null device: the program reads the end of the file at once.
	cmd.Stdin = nil
	ownProcessGroup(cmd.Cmd)
	outR, outW, err := os.Pipe()
	if err != nil {
		return outcome{}, nil, fmt.Errorf("start the agent: %w", err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_, _ = outR.Close(), outW.Close()
		return outcome{}, nil, fmt.Errorf("start the agent: %w", err)
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	r.gate.mu.Lock()
	blocked := credential.incomplete || r.gate.blocked(f)
	if !blocked {
		err = cmd.Start()
	}
	r.gate.mu.Unlock()
	if blocked {
		_, _ = outW.Close(), errW.Close()
		_, _ = outR.Close(), errR.Close()
		return outcome{signedOut: true}, nil, nil
	}
	cmd.Started()
	// The child has its ends now.
	_, _ = outW.Close(), errW.Close()
	if err != nil {
		_, _ = outR.Close(), errR.Close()
		return outcome{}, nil, fmt.Errorf("start the agent: %w", err)
	}
	r.announceStart(run, f, cmd, spec, usageEnabled)

	var st stream
	observed := observations{readonly: prep.ReadonlyDir, files: run.skillFiles}
	var spoolMu sync.Mutex
	// totals is what the agent reported as the tokens of its session so far.
	var totals *workspace.UsageTotal
	last := prior
	var readers sync.WaitGroup
	readers.Add(2)
	go func() {
		defer readers.Done()
		r.spoolLines(run, outR, &spoolMu, func(line []byte) {
			now := r.o.Now()
			e := h.ReadEvent(line, now)
			st.take(e, now)
			if f.AgentType == "codex" {
				observed.take(e)
			}
			if e.UsageTotal && len(e.Usage) == 1 {
				thread := st.snapshot().sessionID
				if thread == "" {
					thread = spec.AgentSessionID
				}
				delta, ok := usageSince(e.Usage[0], thread, spec.Resume, last)
				total := workspace.UsageTotal{
					AgentSession: thread, InputTokens: e.Usage[0].InputTokens, OutputTokens: e.Usage[0].OutputTokens,
					CacheReadTokens: e.Usage[0].CacheReadTokens, CacheCreationTokens: e.Usage[0].CacheCreationTokens,
				}
				if thread != "" && h.ResumeWith(thread) {
					totals, last = &total, &total
				}
				e.Usage = nil
				switch {
				case !ok:
					run.log.Warn("the tokens of the resumed session cannot be told from the tokens of earlier runs, none are reported")
				case delta.InputTokens != 0 || delta.OutputTokens != 0 || delta.CacheReadTokens != 0 || delta.CacheCreationTokens != 0:
					e.Usage = []usageEvent{delta}
				}
			}
			if len(e.Usage) > 0 && usage != nil {
				for i := range e.Usage {
					if e.Usage[i].Model == "" {
						e.Usage[i].Model = f.Model
					}
				}
				usage.add(e.Usage)
			}
		})
	}()
	go func() {
		defer readers.Done()
		r.spoolLines(run, errR, &spoolMu, func(line []byte) {
			if text := strings.TrimSpace(string(line)); text != "" {
				st.setStderr(clip(text, stderrNoteLimit))
			}
		})
	}()
	exitCh := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exitCh)
	}()

	out := r.monitorHeadless(run, f, cmd, exitCh, prep, &st, spec.Message != "")

	cmd.Close() // stragglers of the process group, or of the box
	readersDone := make(chan struct{})
	go func() {
		readers.Wait()
		close(readersDone)
	}()
	select {
	case <-readersDone:
	case <-time.After(2 * time.Second):
	}
	_, _ = outR.Close(), errR.Close()
	<-readersDone
	if observed.stats != nil {
		run.keepMeta(observed.save)
	}

	snap := st.snapshot()
	out.sessionID, out.failure, out.usageTotal = snap.sessionID, snap.failure, totals
	if out.usageLimit.Hit {
		return out, cmd.ProcessState, nil
	}
	if snap.limit.Hit {
		out.usageLimit = snap.limit
	}
	if f.AgentType == "codex" && codexRejected(snap.stderr) && snap.sessionID == "" && snap.failure == "" &&
		!out.usageLimit.Hit && !out.timedOut && !out.stopped && !out.shutdown && !out.failed && !run.stopRequested() && ctx.Err() == nil &&
		cmd.ProcessState != nil && cmd.ProcessState.ExitCode() > 0 {
		if _, valid, _ := readResult(prep.ResultFile); !valid {
			r.gate.reject(f.Login, credential.id, credentialID(r.signInEnv(adapter)))
			out.signedOut = true
		}
	}
	if out.exitNote != "" && snap.stderr != "" {
		out.exitNote += ": " + snap.stderr
	}
	return out, cmd.ProcessState, nil
}

// monitorHeadless waits for the end of a headless agent and ends it when it must. told is true
// for a start that carries the message about a standstill.
func (r *Runner) monitorHeadless(run *run, f *wire.Start, cmd *boundary.Command, exitCh <-chan struct{}, prep workspace.Prepared, st *stream, told bool) outcome {
	var out outcome
	timeout := time.NewTimer(time.Duration(f.TimeoutSecs) * time.Second)
	defer timeout.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	watch := resultWatch{path: prep.ResultFile}
	still := r.newStillWatch(stillBusyHeadless, told)

	for {
		select {
		case <-exitCh:
			if !run.stopRequested() {
				out.exitNote = fmt.Sprintf("the agent ended with exit code %d and no valid result file", exitCode(cmd.ProcessState))
			}
			return out
		case <-timeout.C:
			out.timedOut = true
			run.log.Warn("run timed out, ending the agent")
		case <-run.stopCh:
			out.stopped = run.stopReason() == stopServer
			out.shutdown = run.stopReason() == stopShutdown
			out.failed = run.stopReason() == stopOutput
			run.log.Info("stop requested, ending the agent")
		case now := <-tick.C:
			snap := st.snapshot()
			switch {
			case snap.failure != "":
				run.log.Warn("the agent reported a failure, ending it", "failure", snap.failure)
			case snap.limit.Hit:
				run.log.Warn("agent stopped at a usage limit, ending it")
				out.usageLimit = snap.limit
			default:
				switch watch.check(now, r.o.Settle) {
				case resultSettled:
					run.log.Info("result file is stable, ending the agent")
				case resultPresent:
					continue
				case resultAbsent:
					if !snap.final {
						if !still.due(now) {
							continue
						}
						sample := stillSampleOf(run)
						sample.waiting, sample.commands = len(snap.open) > 0, snap.open
						switch still.check(now, sample) {
						case stillTell:
							// There is no terminal to type into: the caller starts the session again.
							run.log.Warn("the agent stands still, ending it to tell it")
							out.tell = &still.hang
						case stillEnd:
							run.log.Warn("the agent still stands still, ending it")
							out.exitNote = stillReason(still.hang.since, "did not go on after a message", stillLines(run, still.hang.commands))
						case stillNothing:
							continue
						}
						break
					}
					if now.Sub(snap.finalAt) < r.o.Settle {
						continue
					}
					run.log.Info("the turn ended without a result file, ending the agent")
					out.exitNote = "the agent ended its turn and wrote no valid result file"
				}
			}
			r.terminate(cmd, exitCh)
			return out
		}
		r.terminate(cmd, exitCh)
		return out
	}
}
