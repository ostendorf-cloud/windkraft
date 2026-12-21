// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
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
},
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.sessionID, c.failure, c.stderr = s.sessionID, s.failure, s.stderr
	c.final, c.finalAt, c.limit = s.final, s.finalAt, s.limit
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
				onLine(line)
			}
			line, over = line[:0], false
		}
		if err != nil {
			return
		}
	}
}

// runHeadless starts an agent without a terminal. Standard input is closed, the
// output goes through pipes into the spool line by line, and each line of standard
// output goes to the adapter as an event. No start-up screen can stop it and no key
// is ever typed. It ends with the process, the timeout, a stop, the result file, a
// failure the agent reported, or the end of the turn: after that the agent gets the
// settle time to finish the result file, then it is terminated, because a program
// may stay alive after its last event. The first call of a run announces the start.
func (r *Runner) runHeadless(ctx context.Context, run *run, f *wire.Start, adapter agent.Adapter, h agent.Headless, prep workspace.Prepared, spec agent.Spec) (outcome, *os.ProcessState, error) {
	command, err := h.HeadlessCommand(spec)
	if err != nil {
		return outcome{}, nil, fmt.Errorf("build the agent command: %w", err)
	}
	cmd, endUsage := r.agentCommand(ctx, run, f, adapter, prep, command)
	defer endUsage()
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
	ownProcessGroup(cmd)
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
	err = cmd.Start()
	// The child has its ends now.
	_, _ = outW.Close(), errW.Close()
	if err != nil {
		_, _ = outR.Close(), errR.Close()
		return outcome{}, nil, fmt.Errorf("start the agent: %w", err)
	}
	r.announceStart(run, f, cmd, spec)

	var st stream
	var spoolMu sync.Mutex
	var readers sync.WaitGroup
	readers.Add(2)
	go func() {
		defer readers.Done()
		r.spoolLines(run, outR, &spoolMu, func(line []byte) {
			now := r.o.Now()
			e := h.ReadEvent(line, now)
			if len(e.Usage) > 0 && usage != nil {
				for i := range e.Usage {
					if e.Usage[i].Model == "" {
						e.Usage[i].Model = f.Model
					}
				}
				usage.add(e.Usage)
			}
			st.take(e, now)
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

	out := r.monitorHeadless(run, f, cmd, exitCh, prep, &st)

	killGroup(cmd.Process.Pid) // stragglers of the process group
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

	snap := st.snapshot()
	out.sessionID, out.failure = snap.sessionID, snap.failure
	if out.usageLimit.Hit {
		return out, cmd.ProcessState, nil
	}
	if snap.limit.Hit {
		out.usageLimit = snap.limit
	}
	if out.exitNote != "" && snap.stderr != "" {
		out.exitNote += ": " + snap.stderr
	}
	return out, cmd.ProcessState, nil
}

// monitorHeadless waits for the end of a headless agent and ends it when it must.
func (r *Runner) monitorHeadless(run *run, f *wire.Start, cmd *exec.Cmd, exitCh <-chan struct{}, prep workspace.Prepared, st *stream) outcome {
	var out outcome
	timeout := time.NewTimer(time.Duration(f.TimeoutSecs) * time.Second)
	defer timeout.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	watch := resultWatch{path: prep.ResultFile}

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
					if !snap.final || now.Sub(snap.finalAt) < r.o.Settle {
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
