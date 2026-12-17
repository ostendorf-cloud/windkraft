// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

type stopReason int32

const (
	stopNone stopReason = iota
	stopServer
	stopShutdown
)

const (
	spoolName    = "output.spool"
	finishedName = "finished.json"
	ackedName    = "acked"
	tailSize     = 16 << 10
)

// run is one run of an agent: its output, its state and its final frame.
type run struct {
	id, taskID, sessionID uuid.UUID
	taskNumber            int64
	log                   *slog.Logger

	stopOnce sync.Once
	stopCh   chan struct{}
	reason   atomic.Int32
	doneCh   chan struct{}

	mu         sync.Mutex
	dir        string
	spool      *os.File
	size       int64
	finished   *wire.Finished
	finSent    bool
	acked      bool
	changed    chan struct{}
	tail       []byte
	lastOutput time.Time
}

func newRun(id, taskID, sessionID uuid.UUID, number int64, log *slog.Logger) *run {
	return &run{
		id: id, taskID: taskID, sessionID: sessionID, taskNumber: number,
		log:    log.With("run_id", id, "task_id", taskID),
		stopCh: make(chan struct{}), doneCh: make(chan struct{}), changed: make(chan struct{}),
	}
}

func (u *run) broadcastLocked() {
	close(u.changed)
	u.changed = make(chan struct{})
}

func (u *run) requestStop(reason stopReason) {
	u.stopOnce.Do(func() {
		u.reason.Store(int32(reason))
		close(u.stopCh)
	})
}

func (u *run) stopReason() stopReason { return stopReason(u.reason.Load()) }

func (u *run) stopRequested() bool {
	select {
	case <-u.stopCh:
		return true
	default:
		return false
	}
}

// wait returns a channel that closes when the run has its final frame.
func (u *run) wait() <-chan struct{} { return u.doneCh }

// setDir creates the run directory and opens the spool.
func (u *run) setDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create run directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, spoolName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // the path is built by workspace.SafeJoin
	if err != nil {
		return fmt.Errorf("open spool: %w", err)
	}
	u.mu.Lock()
	u.dir, u.spool = dir, f
	u.mu.Unlock()
	return nil
}

// appendOutput writes terminal bytes to the spool and tells the pumps.
func (u *run) appendOutput(p []byte, now time.Time) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.spool == nil {
		return errors.New("run has no spool")
	}
	if _, err := u.spool.Write(p); err != nil {
		return fmt.Errorf("write spool: %w", err)
	}
	u.size += int64(len(p))
	u.tail = append(u.tail, p...)
	if len(u.tail) > 2*tailSize {
		u.tail = append([]byte(nil), u.tail[len(u.tail)-tailSize:]...)
	}
	u.lastOutput = now
	u.broadcastLocked()
	return nil
}

func (u *run) tailBytes() ([]byte, time.Time) {
	u.mu.Lock()
	defer u.mu.Unlock()
	t := u.tail
	if len(t) > tailSize {
		t = t[len(t)-tailSize:]
	}
	return append([]byte(nil), t...), u.lastOutput
}

func (u *run) snapshot() (size int64, fin *wire.Finished, acked bool, changed <-chan struct{}) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.size, u.finished, u.acked, u.changed
}

func (u *run) spoolPath() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return filepath.Join(u.dir, spoolName)
}

// reportState is the state of the hello, or "" for a run the server confirmed.
func (u *run) reportState() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	switch {
	case u.acked:
		return ""
	case u.finished != nil:
		return wire.RunFinished
	default:
		return wire.RunRunning
	}
}

func (u *run) pendingAck() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return !u.acked
}

// waitingToSend is true while a run has ended but its final frame has not left yet.
func (u *run) waitingToSend() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return !u.acked && !u.finSent
}

func (u *run) markSent() {
	u.mu.Lock()
	u.finSent = true
	u.mu.Unlock()
}

// finish stores the final frame. It runs once; the first call wins.
func (u *run) finish(f wire.Finished) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.finished != nil {
		return
	}
	f.Type = wire.TypeFinished
	f.RunID = u.id
	f.OutputSize = u.size
	if u.spool != nil {
		_ = u.spool.Close()
		u.spool = nil
	}
	if u.dir != "" {
		if data, err := json.Marshal(f); err == nil {
			if err := workspace.WriteFileAtomic(filepath.Join(u.dir, finishedName), data); err != nil {
				u.log.Error("keep the finished frame on disk", "error", err)
			}
		}
	}
	u.finished = &f
	close(u.doneCh)
	u.broadcastLocked()
}

// ack records the confirmation of the server and frees the spool.
func (u *run) ack() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.acked {
		return nil
	}
	u.acked = true
	u.broadcastLocked()
	if u.dir == "" {
		return nil
	}
	var errs []error
	if err := os.WriteFile(filepath.Join(u.dir, ackedName), nil, 0o600); err != nil {
		errs = append(errs, err)
	}
	if err := os.Remove(filepath.Join(u.dir, spoolName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// recoverRuns reads the run directories of earlier processes. A run without a
// finished frame was running when the process ended: it is reported as ended.
func (r *Runner) recoverRuns() {
	for _, ref := range r.o.Workspace.Runs() {
		run := newRun(ref.RunID, ref.TaskID, uuid.Nil, 0, r.log)
		run.dir = ref.Dir
		if st, err := os.Stat(filepath.Join(ref.Dir, spoolName)); err == nil {
			run.size = st.Size()
		}
		if _, err := os.Stat(filepath.Join(ref.Dir, ackedName)); err == nil {
			run.acked = true
			run.finished = &wire.Finished{}
			close(run.doneCh)
		} else if data, err := os.ReadFile(filepath.Join(ref.Dir, finishedName)); err == nil { //nolint:gosec // the path comes from the work directory
			var fin wire.Finished
			if json.Unmarshal(data, &fin) == nil {
				run.finished = &fin
				close(run.doneCh)
			}
		}
		if run.finished == nil {
			msg := "the runner restarted while the run was active"
			run.finish(wire.Finished{Error: &msg})
			r.log.Warn("run ended with the runner", "run_id", ref.RunID)
		}
		r.runs[ref.RunID] = run
	}
}

// pump sends the output of a run from offset on, then its finished frame.
func (r *Runner) pump(s *session, run *run, offset int64) {
	var spool *os.File
	defer func() {
		if spool != nil {
			_ = spool.Close()
		}
	}()
	buf := make([]byte, wire.MaxOutputPayload)
	for {
		size, fin, acked, changed := run.snapshot()
		if acked {
			return
		}
		offset = min(offset, size)
		if offset < size {
			if spool == nil {
				f, err := os.Open(run.spoolPath())
				if err != nil {
					run.log.Error("open spool for sending", "error", err)
					return
				}
				spool = f
			}
			n := int(min(size-offset, int64(len(buf))))
			read, err := spool.ReadAt(buf[:n], offset)
			if read != n && err != nil && !errors.Is(err, io.EOF) {
				run.log.Error("read spool", "error", err)
				return
			}
			if read != n {
				run.log.Error("spool is shorter than its size", "want", n, "got", read)
				return
			}
			frame, err := wire.EncodeOutput(run.id, offset, buf[:n])
			if err != nil {
				run.log.Error("encode output", "error", err)
				return
			}
			if err := s.conn.Write(s.ctx, websocket.MessageBinary, frame); err != nil {
				return
			}
			offset += int64(n)
			continue
		}
		if fin != nil {
			data, err := wire.Marshal(fin)
			if err != nil {
				run.log.Error("encode finished frame", "error", err)
				return
			}
			if err := s.conn.Write(s.ctx, websocket.MessageText, data); err != nil {
				return
			}
			run.markSent()
			run.log.Info("finished frame sent", "output_size", fin.OutputSize)
			return
		}
		select {
		case <-changed:
		case <-s.ctx.Done():
			return
		}
	}
}

// handleStart starts a run. The run belongs to the runner, not to the connection:
// it uses workCtx, so a lost connection does not end it.
func (r *Runner) handleStart(_ context.Context, f *wire.Start) {
	if f.RunID == uuid.Nil || f.TaskID == uuid.Nil {
		r.log.Warn("refused a start without run_id or task_id")
		return
	}
	r.mu.Lock()
	if !r.accepting {
		r.mu.Unlock()
		r.log.Warn("refused a start during the shutdown", "run_id", f.RunID)
		return
	}
	if _, known := r.runs[f.RunID]; known {
		r.mu.Unlock()
		r.log.Info("ignored a start with a known run_id", "run_id", f.RunID)
		return
	}
	run := newRun(f.RunID, f.TaskID, f.SessionID, f.TaskNumber, r.log)
	r.runs[f.RunID] = run
	r.jobs.Add(1)
	s := r.cur
	if s != nil {
		r.startPump(s, run, 0)
	}
	r.mu.Unlock()

	go func() {
		defer r.jobs.Done()
		r.execute(r.workCtx, run, f)
	}()
}

// execute prepares, runs and reports one run.
func (r *Runner) execute(ctx context.Context, run *run, f *wire.Start) {
	fail := func(format string, args ...any) {
		msg := clip(fmt.Sprintf(format, args...), 4000)
		run.log.Error("run failed before the agent ran", "error", msg)
		run.finish(wire.Finished{Error: &msg})
	}
	dir, err := r.o.Workspace.RunDir(f.TaskID, f.RunID)
	if err == nil {
		err = run.setDir(dir)
	}
	if err != nil {
		fail("prepare the run directory: %v", err)
		return
	}
	if err := f.Validate(); err != nil {
		fail("invalid start frame: %v", err)
		return
	}
	adapter, ok := r.adapters[f.AgentType]
	if !ok {
		fail("agent type %s is not available on this runner", f.AgentType)
		return
	}
	prep, err := r.o.Workspace.Prepare(ctx, workspace.PrepareInput{
		TaskID: f.TaskID, RunID: f.RunID, TaskNumber: f.TaskNumber,
		RepositoryURL: f.RepositoryURL, DefaultBranch: f.DefaultBranch, Brief: f.Brief,
	})
	if err != nil {
		fail("prepare the workspace: %v", err)
		return
	}
	agentSession, resumed, err := r.o.Workspace.AgentSession(f.TaskID, f.SessionID, f.Resume)
	if err != nil {
		fail("%v", err)
		return
	}
	command, err := adapter.Command(agent.Spec{Model: f.Model, Arguments: f.Arguments, SessionID: agentSession, Resume: resumed})
	if err != nil {
		fail("build the agent command: %v", err)
		return
	}
	if run.stopRequested() {
		fin := wire.Finished{Stopped: run.stopReason() == stopServer}
		if !fin.Stopped {
			msg := "the runner shut down"
			fin.Error = &msg
		}
		run.finish(fin)
		return
	}

	cmd := exec.Command(command.Path, command.Args...) //nolint:gosec // the program comes from the adapter, arguments are an argument list
	cmd.Dir = prep.Worktree
	cmd.Env = agentEnv(os.Environ(), prep)
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(f.Rows), Cols: uint16(f.Cols)}) //nolint:gosec // validated to 1..1000
	if err != nil {
		fail("start the agent: %v", err)
		return
	}
	run.log.Info("agent started", "pid", cmd.Process.Pid, "step_key", f.StepKey, "resume", resumed)
	r.emit(wire.Started{Type: wire.TypeStarted, RunID: f.RunID}, uuid.Nil)

	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				if werr := run.appendOutput(buf[:n], r.o.Now()); werr != nil {
					run.log.Error("spool output", "error", werr)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	exitCh := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exitCh)
	}()

	outcome := r.monitor(run, f, adapter, cmd, exitCh, prep)

	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // stragglers of the process group
	select {
	case <-readerDone:
	case <-time.After(2 * time.Second):
	}
	_ = ptmx.Close()
	<-readerDone

	r.report(ctx, run, f, adapter, cmd.ProcessState, outcome, prep)
}

type outcome struct {
	timedOut   bool
	stopped    bool
	shutdown   bool
	usageLimit agent.UsageLimit
}

// monitor waits for the end of the agent and ends it when it must.
func (r *Runner) monitor(run *run, f *wire.Start, adapter agent.Adapter, cmd *exec.Cmd, exitCh <-chan struct{}, prep workspace.Prepared) outcome {
	var out outcome
	timeout := time.NewTimer(time.Duration(f.TimeoutSecs) * time.Second)
	defer timeout.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()

	type fileKey struct {
		size int64
		mod  time.Time
	}
	var last fileKey
	var stable time.Time

	for {
		select {
		case <-exitCh:
			return out
		case <-timeout.C:
			out.timedOut = true
			run.log.Warn("run timed out, ending the agent")
		case <-run.stopCh:
			out.stopped = run.stopReason() == stopServer
			out.shutdown = run.stopReason() == stopShutdown
			run.log.Info("stop requested, ending the agent")
		case now := <-tick.C:
			st, err := os.Stat(prep.ResultFile)
			if err == nil {
				key := fileKey{st.Size(), st.ModTime()}
				if key != last {
					last, stable = key, now
				}
				if st.Size() > 0 && now.Sub(stable) >= r.o.Settle {
					run.log.Info("result file is stable, ending the agent")
					r.terminate(cmd, exitCh)
					return out
				}
				continue
			}
			tail, lastOutput := run.tailBytes()
			if len(tail) > 0 && now.Sub(lastOutput) >= r.o.QuietLimit {
				if u := adapter.DetectUsageLimit(tail, r.o.Now()); u.Hit {
					run.log.Warn("agent stopped at a usage limit, ending it")
					out.usageLimit = u
					r.terminate(cmd, exitCh)
					return out
				}
			}
			continue
		}
		r.terminate(cmd, exitCh)
		return out
	}
}

// terminate ends the agent gracefully: SIGTERM to its process group, SIGKILL after the grace period.
func (r *Runner) terminate(cmd *exec.Cmd, exitCh <-chan struct{}) {
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-exitCh:
		return
	case <-time.After(r.o.TermGrace):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	<-exitCh
}

// report reads the result, pushes the branch and stores the final frame.
func (r *Runner) report(ctx context.Context, run *run, f *wire.Start, adapter agent.Adapter, ps *os.ProcessState, out outcome, prep workspace.Prepared) {
	fin := wire.Finished{TimedOut: out.timedOut, Stopped: out.stopped}
	if ps != nil {
		code := ps.ExitCode()
		if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			code = 128 + int(ws.Signal())
		}
		fin.ExitCode = &code
	}

	result, valid, rerr := readResult(prep.ResultFile)
	var problems []string
	if out.shutdown {
		problems = append(problems, "the runner shut down")
	}
	if rerr != nil {
		problems = append(problems, rerr.Error())
	}
	if valid {
		pushCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		err := r.o.Workspace.Push(pushCtx, f.TaskID, f.TaskNumber)
		cancel()
		if err != nil {
			problems = append(problems, fmt.Sprintf("push the branch %s: %v", workspace.Branch(f.TaskNumber), err))
			result = nil
		}
	}
	fin.Result = result

	if !valid {
		tail, _ := run.tailBytes()
		u := out.usageLimit
		if !u.Hit {
			u = adapter.DetectUsageLimit(tail, r.o.Now())
		}
		if u.Hit {
			fin.UsageLimit = true
			fin.UsageLimitUtil = u.Until
		}
	}
	if len(problems) > 0 {
		msg := clip(strings.Join(problems, "; "), 4000)
		fin.Error = &msg
	}
	run.log.Info("run ended", "timed_out", fin.TimedOut, "stopped", fin.Stopped, "valid_result", valid, "usage_limit", fin.UsageLimit)
	run.finish(fin)
}

// readResult reads the result file. It returns the raw text when the file is
// there and small enough, and whether it is JSON with an outcome.
func readResult(path string) (raw *string, valid bool, err error) {
	f, err := os.Open(path) //nolint:gosec // the path is built by workspace.SafeJoin
	if err != nil {
		return nil, false, nil //nolint:nilerr // a missing result is no error of the runner: the server fails the run
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, wire.MaxResultSize+1))
	if err != nil {
		return nil, false, fmt.Errorf("read the result file: %w", err)
	}
	if len(data) > wire.MaxResultSize {
		return nil, false, errors.New("the result file is larger than 1 MiB")
	}
	text := string(data)
	var head struct {
		Outcome string `json:"outcome"`
	}
	if json.Unmarshal(data, &head) == nil && head.Outcome != "" {
		return &text, true, nil
	}
	return &text, false, nil
}

// agentEnv is the environment of the agent: the one of the runner without its
// own settings, plus the two files of the run and a terminal type.
func agentEnv(base []string, prep workspace.Prepared) []string {
	env := make([]string, 0, len(base)+3)
	for _, kv := range base {
		if strings.HasPrefix(kv, config.Prefix) ||
			strings.HasPrefix(kv, agent.EnvBriefFile+"=") || strings.HasPrefix(kv, agent.EnvResultFile+"=") ||
			strings.HasPrefix(kv, "TERM=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"TERM=xterm-256color",
		agent.EnvBriefFile+"="+prep.BriefFile,
		agent.EnvResultFile+"="+prep.ResultFile,
	)
}
