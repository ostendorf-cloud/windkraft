// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// The variables that name the temporary folder of a run. Claude Code puts its own files below the
// second one, which overrides the first.
const (
	envTempDir       = "TMPDIR"
	envClaudeTempDir = "CLAUDE_CODE_TMPDIR"
)

// boxTempDir is where a box shows the temporary folder of its run. The path is short, because
// programs put unix sockets below it.
const boxTempDir = "/tmp"

type stopReason int32

const (
	stopNone stopReason = iota
	stopServer
	stopShutdown
	stopOutput
	stopTokens
)

const (
	spoolName    = "output.spool"
	finishedName = "finished.json"
	ackedName    = "acked"
	tailSize     = 16 << 10
)

// run is one run of an agent: its output, its state and its final frame.
type run struct {
	skillFiles            map[string]string
	warning               atomic.Int64
	pushURL               string
	id, taskID, sessionID uuid.UUID
	// initiativeID is set instead of taskID for a turn of an initiative.
	initiativeID uuid.UUID
	taskNumber   int64
	// branch is the branch of the task, empty for a turn.
	branch string
	// lease is the lease of the start frame. Every frame of the run carries it.
	lease int64
	// meta is what the end of the run needs of the start frame.
	meta runMeta
	log  *slog.Logger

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
	limit      int64  // the most output the spool keeps
	failure    string // why the output could not be stored
	usageFlag  *bool  // usage flag from the first Started frame
	startHead  string // the tip of the task branch after the workspace was prepared
	// oomKills is the count before the agent started, when oomKnown is true. It is set once,
	// before the agent starts.
	oomKills uint64
	oomKnown bool

	secrets    *secrets.Set    // what is replaced in the texts of the run
	filter     *secrets.Filter // replaces it in the output, before the spool
	releaseSeq int             // counts the writes, so an older release does nothing
	reported   map[secrets.Match]bool
	onCatch    func(place string, m secrets.Match)
}

func newRun(id, taskID, sessionID uuid.UUID, number int64, limit int64, log *slog.Logger) *run {
	return &run{
		limit: limit, filter: (*secrets.Set)(nil).Filter(), // the patterns, until useSecrets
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

// appendOutput replaces the secrets in terminal bytes, writes them to the spool
// and tells the pumps. Size and offsets count the bytes after the replacement.
// An end that can be the start of a secret stays held until more follows or the
// output ends.
func (u *run) appendOutput(p []byte, now time.Time) error {
	u.mu.Lock()
	if u.failure != "" {
		u.mu.Unlock()
		return nil // the run is ending, the bytes are dropped
	}
	if u.spool == nil {
		defer u.mu.Unlock()
		return u.failLocked("the run has no spool")
	}
	out, found := u.filter.Write(p)
	u.lastOutput = now
	var err error
	if len(out) > 0 {
		err = u.storeLocked(out)
	}
	u.armReleaseLocked()
	u.mu.Unlock()
	u.caught(wire.PlaceOutput, found)
	return err
}

// storeLocked writes bytes to the spool. It keeps
// the spool and the size in step: a write that fails or would pass the limit
// leaves the spool as it was, so no offset ever shifts. The first failure ends
// the run.
func (u *run) storeLocked(p []byte) error {
	if u.size+int64(len(p)) > u.limit {
		return u.failLocked(fmt.Sprintf("the terminal output is larger than the limit of %d MiB", u.limit>>20))
	}
	n, err := u.spool.Write(p)
	if err != nil || n != len(p) {
		if terr := u.spool.Truncate(u.size); terr != nil {
			u.log.Error("cut the spool back", "error", terr)
		}
		if err == nil {
			err = io.ErrShortWrite
		}
		return u.failLocked("the terminal output could not be stored: " + err.Error())
	}
	u.size += int64(len(p))
	u.tail = append(u.tail, p...)
	if len(u.tail) > 2*tailSize {
		u.tail = append([]byte(nil), u.tail[len(u.tail)-tailSize:]...)
	}
	u.broadcastLocked()
	return nil
}

// fail records the first failure of the run and stops it.
func (u *run) fail(reason string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.failure == "" {
		_ = u.failLocked(reason)
	}
}

// failLocked records the first output failure and stops the run.
func (u *run) failLocked(reason string) error {
	u.failure = reason
	u.requestStop(stopOutput)
	return errors.New(reason)
}

// markStartedOnce is true for the first caller only.
func (u *run) markStartedOnce(enabled bool) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.usageFlag != nil {
		return false
	}
	u.usageFlag = &enabled
	return true
}

func (u *run) outputFailure() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.failure
}

func (u *run) outputSize() int64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.size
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

func (u *run) runDir() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.dir
}

func (u *run) spoolPath() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return filepath.Join(u.dir, spoolName)
}

// report repeats the timing from Started until the run ends. A successful
// socket write does not mean the hub stored it.
func (u *run) report() wire.RunReport {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.acked {
		return wire.RunReport{}
	}
	r := wire.RunReport{RunID: u.id, State: wire.RunRunning}
	if u.finished != nil {
		r.State = wire.RunFinished
	} else if u.usageFlag != nil && u.taskID != uuid.Nil {
		r.Lease, r.UsageEnabled = u.lease, u.usageFlag
	}
	return r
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
	// The output ended before: this only keeps the size right when it did not.
	if _, err := u.flushLocked(); err != nil {
		u.log.Error("spool output", "error", err)
	}
	f.Lease = u.lease
	f.OutputSize = u.size
	var skills []string
	if u.dir != "" {
		usage, names := readUsage(u.dir)
		if f.Usage == nil {
			f.Usage = usage
		}
		skills = names
	}
	if f.Context == nil {
		f.Context = u.contextLocked(f.Usage != nil, skills)
	}
	if _, err := wire.Marshal(f); err != nil && f.Usage != nil && len(f.Usage.Events) > 0 {
		// The single requests go first: the sums are what the run needs.
		f.Usage = withoutEvents(f.Usage)
	}
	if _, err := wire.Marshal(f); err != nil {
		// A result that cannot be sent must not leave the run unreported.
		msg := "the result cannot be sent: " + err.Error()
		if f.Error != nil {
			msg = *f.Error + "; " + msg
		}
		f.Result, f.Error = nil, &msg
	}
	if u.spool != nil {
		_ = u.spool.Close()
		u.spool = nil
	}
	if u.dir != "" {
		if data, err := wire.Marshal(f); err == nil {
			if err := workspace.WriteFileAtomic(filepath.Join(u.dir, finishedName), data); err != nil {
				u.log.Error("keep the finished frame on disk", "error", err)
			}
		}
	}
	u.finished = &f
	close(u.doneCh)
	u.broadcastLocked()
}

// contextLocked builds the context of the final frame, or nil when nothing of
// it is known. The skills are known only when they are collected and the agent
// reported at least one request: without one, nothing says the export arrived.
func (u *run) contextLocked(reported bool, skills []string) *wire.RunContext {
	c := wire.RunContext{Reading: u.meta.Reading, BriefBytes: u.meta.BriefBytes, Plugins: u.meta.Plugins}
	if u.meta.SkillsCollected && reported {
		c.Skills = append([]string{}, skills...)
	}
	if c.Reading == nil && c.BriefBytes == nil && c.Plugins == nil && c.Skills == nil {
		return nil
	}
	return &c
}

// keepStart stores the size of the brief file and the loaded plugins for the
// end of the run, also on disk for a restarted runner. A failure is a warning
// and never ends the run.
func (u *run) keepStart(briefFile string, loaded []wire.RunPlugin, start *wire.Start, reading wire.Reading) {
	var size *int64
	if st, err := os.Stat(briefFile); err != nil {
		u.log.Warn("measure the brief", "error", err)
	} else {
		n := st.Size()
		size = &n
	}
	u.keepMeta(func(m *runMeta) {
		m.BriefBytes, m.Plugins = size, loaded
		if start.Sections != nil && size != nil && *size >= int64(len(start.Brief)) {
			reading.Sections = maps.Clone(start.Sections)
			reading.Sections["skills"] = *size - int64(len(start.Brief))
			if !reading.Valid(size) {
				reading.Sections = nil
			}
		}
		if reading.Valid(size) && reading.Consistent(loaded) && (reading.Sections != nil || reading.Expected != nil || reading.Available != nil) {
			m.Reading = &reading
		}
	})
}

// keepMeta changes the settings of the run and writes them into its directory.
func (u *run) keepMeta(change func(*runMeta)) {
	u.mu.Lock()
	change(&u.meta)
	m, dir := u.meta, u.dir
	u.mu.Unlock()
	if err := writeRunMeta(dir, m); err != nil {
		u.log.Warn("keep what the run started with", "error", err)
	}
}

// refuse ends a run the runner will not start. It leaves no finished frame and
// no run directory: nothing of the run is worth keeping, and a restart must not
// find it. It returns false when the run has its final frame already.
func (u *run) refuse() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.finished != nil {
		return false
	}
	if u.spool != nil {
		_ = u.spool.Close()
		u.spool = nil
	}
	if u.dir != "" {
		if err := os.RemoveAll(u.dir); err != nil {
			u.log.Warn("remove the directory of a refused run", "error", err)
		}
	}
	// An acknowledged run needs no more output: the pumps of the run end.
	u.acked = true
	close(u.doneCh)
	u.broadcastLocked()
	return true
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

// tipMoved tells whether the run moved the tip of the task branch, or returns
// nil when that cannot be said. Ask before the push: commits of an earlier run
// that were never pushed count as moved.
func (r *Runner) tipMoved(ctx context.Context, run *run, taskID uuid.UUID, startHead, branch, base string) *bool {
	if startHead == "" {
		return nil
	}
	head, err := r.o.Workspace.Head(ctx, taskID)
	if err != nil {
		run.log.Warn("read the tip of the task branch", "error", err)
		return nil
	}
	moved := head != startHead
	if unpushed, err := r.o.Workspace.Unpushed(ctx, taskID, branch, base); err != nil {
		run.log.Warn("look for unpushed commits of the task branch", "error", err)
	} else if unpushed {
		moved = true
	}
	return &moved
}

// movedTipPushed tells whether the tip moved as tipMoved says and the remote
// holds it, or returns nil when that cannot be said. Ask after the push.
func (r *Runner) movedTipPushed(ctx context.Context, run *run, taskID uuid.UUID, moved *bool, branch, base string) *bool {
	if moved == nil {
		return nil
	}
	unpushed, err := r.o.Workspace.Unpushed(ctx, taskID, branch, base)
	if err != nil {
		run.log.Warn("look whether the tip of the task branch is on the remote", "error", err)
		return nil
	}
	pushed := *moved && !unpushed
	return &pushed
}

// pushedCommit is the commit of the task branch on the remote, or nil when the
// branch is not there or it cannot be read. Ask after the push.
func (r *Runner) pushedCommit(ctx context.Context, run *run, taskID uuid.UUID, branch string) *string {
	if branch == "" {
		return nil
	}
	commit, err := r.o.Workspace.RemoteCommit(ctx, taskID, branch)
	if err != nil {
		run.log.Warn("read the commit of the task branch on the remote", "error", err)
		return nil
	}
	if commit == "" {
		return nil
	}
	return &commit
}

// recoverRuns reads the run directories of earlier processes. A run without a
// finished frame was running when the process ended. When it left a valid
// result file, it is reported with that result and its branch is pushed.
// Otherwise it is reported as ended.
func (r *Runner) recoverRuns(ctx context.Context) {
	refs := r.o.Workspace.Runs()
	// At start no run of this runner is active, and the IDs of this work directory never belong
	// to another runner on the host: what still carries one of them was left by an earlier
	// process. The lines go to the log of the runner with the ID of the run.
	ids := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.RunID)
	}
	r.endLeftovers(r.log, ids...)
	// No box lives now: what a crash left in the homes goes, also in those of
	// tasks that never run again.
	for _, id := range r.o.Workspace.Tasks() {
		if dir, err := r.o.Workspace.TaskDir(id); err == nil {
			removeCopies(filepath.Join(dir, "home"), r.log)
		}
	}
	for _, ref := range refs {
		if ref.InitiativeID != uuid.Nil {
			removeCopies(filepath.Join(ref.Dir, "home"), r.log)
		}
	}
	// A crash leaves the homes of sign-in checks, with their copies of logins.
	if err := os.RemoveAll(filepath.Join(r.o.Workspace.Root(), signInHomes)); err != nil {
		r.log.Warn("remove the homes of sign-in checks", "error", err)
	}
	r.warnLongTempDir()
	r.sweepTemp()
	for _, ref := range refs {
		if _, err := os.Stat(filepath.Join(ref.Dir, ackedName)); err == nil && ref.InitiativeID != uuid.Nil {
			// The runner ended between the acknowledgment and the removal.
			if err := r.o.Workspace.RemoveInitiativeRun(ref.InitiativeID, ref.RunID); err != nil {
				r.log.Warn("remove the directory of a turn", "run_id", ref.RunID, "error", err)
			}
			continue
		}
		run := newRun(ref.RunID, ref.TaskID, uuid.Nil, 0, r.o.SpoolLimit, r.log)
		run.initiativeID = ref.InitiativeID
		r.reportCatches(run)
		if ref.InitiativeID == uuid.Nil {
			run.branch, _, _ = r.o.Workspace.TaskBranch(ref.TaskID)
		}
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
		r.runs[ref.RunID] = run
		if run.finished == nil {
			// The push can take minutes: the connection must not wait for it.
			r.jobs.Add(1)
			go func() {
				defer r.jobs.Done()
				r.finishRecovered(ctx, run, ref)
			}()
		}
	}
}

func (r *Runner) finishRecovered(ctx context.Context, run *run, ref workspace.RunRef) {
	run.useSecrets(r.secretSet(ctx, ""))
	msg := "the runner restarted while the run was active"
	resultFile := filepath.Join(ref.Dir, workspace.OutDir, workspace.ResultFile)
	if _, err := os.Lstat(resultFile); err != nil {
		resultFile = filepath.Join(ref.Dir, workspace.ResultFile) // a run of an earlier release
	}
	result, valid, rerr := readResult(resultFile)
	if rerr != nil {
		msg += "; " + rerr.Error()
	}
	meta, haveMeta := readRunMeta(run.log, ref.Dir)
	if meta.PushState == nil {
		// Earlier runners kept the prepared tip only in the task metadata.
		meta.PushState = &pushState{Expected: r.o.Workspace.RecordedTip(ctx, ref.TaskID, run.branch)}
	}
	run.lease = meta.Lease
	run.mu.Lock()
	run.meta = meta // the final frame says what the run started with
	run.mu.Unlock()
	fin := wire.Finished{TimedOut: meta.TimedOut, Stopped: meta.Stopped, StoppedByTokenLimit: meta.StoppedByTokenLimit, WarningTokensUsed: meta.WarningTokensUsed}
	if meta.StoppedByTokenLimit {
		valid = false
		msg = ""
	}
	if valid {
		redacted := run.redact(wire.PlaceResult, *result)
		fin.Result = &redacted
	}
	if valid && ref.InitiativeID != uuid.Nil {
		// A turn of an initiative has no branch to push.
		r.log.Warn("run ended with the runner and left a result", "run_id", ref.RunID)
		run.finish(fin)
		return
	}
	var branch, base string
	var known bool
	if ref.InitiativeID == uuid.Nil {
		// BranchMoved stays nil without a known branch or start tip.
		if branch, base, known = r.o.Workspace.TaskBranch(ref.TaskID); known {
			fin.BranchMoved = r.tipMoved(ctx, run, ref.TaskID, meta.StartHead, branch, base)
		}
		if meta.BranchMoved {
			// A push before the restart can hide that the tip moved.
			moved := true
			fin.BranchMoved = &moved
		} else if haveMeta && fin.BranchMoved != nil && *fin.BranchMoved {
			// The next restart may come after the push below.
			meta.BranchMoved = true
			if err := writeRunMeta(ref.Dir, meta); err != nil {
				run.log.Warn("keep how the run ended", "error", err)
			}
		}
	}
	if valid || meta.StoppedByTokenLimit {
		problem := "the branch of the task is unknown, it was not pushed"
		if known {
			if !haveMeta || meta.DefaultBranch == "" {
				// A run an older runner started: it has no lease and no rule, at most the start tip.
				meta = runMeta{Push: true, DefaultBranch: base, StartHead: meta.StartHead}
			}
			problem = r.deliver(ctx, run, ref.TaskID, branch, meta, fin.Result, &fin)
		}
		if fin.StoppedByTokenLimit {
			msg = problem
		} else if problem != "" {
			msg += "; " + problem
			fin.Result = nil
		}
	}
	fin.MovedTipPushed = r.movedTipPushed(ctx, run, ref.TaskID, fin.BranchMoved, branch, base)
	fin.PushedCommit = r.pushedCommit(ctx, run, ref.TaskID, branch) // a turn has no branch
	r.settlePush(ctx, run, branch, &fin)
	if ref.InitiativeID == uuid.Nil && ctx.Err() != nil {
		return // shut down, also in the middle of a check: the next start recovers the run again
	}
	if fin.StoppedByTokenLimit {
		if msg != "" {
			msg = clip(run.redact(wire.PlaceError, msg), 4000)
			fin.Error = &msg
		}
		run.finish(fin)
		return
	}
	if fin.Result != nil {
		r.log.Warn("run ended with the runner and left a result", "run_id", ref.RunID)
		run.finish(fin)
		return
	}
	msg = clip(run.redact(wire.PlaceError, msg), 4000)
	fin.Error = &msg
	// A valid result that does not count is a failure of the run, not an interruption.
	fin.Interrupted = !valid && !fin.TimedOut && !fin.Stopped
	r.finishWithoutResult(ctx, run, fin)
	r.log.Warn("run ended with the runner", "run_id", ref.RunID)
}

// A recording that cannot be read is tried again a few times on a connection.
const (
	readTries = 3
	readPause = 200 * time.Millisecond
)

// pump sends the output of a run from offset on, then its finished frame. When
// the recording cannot be read, the output ends there: a run that is still
// active is stopped, and the finished frame names the size that was sent.
func (r *Runner) pump(s *session, run *run, offset int64) {
	// Replay the first crossing on reconnect, including when a failed
	// write raced with attaching this session. The hub stores it once.
	if used := run.warning.Load(); used > 0 {
		r.sendNow(wire.TokenWarning{Type: wire.TypeTokenWarning, RunID: run.id, Lease: run.lease, Used: used})
	}
	buf := make([]byte, wire.MaxOutputPayload)
	failed, lost := 0, false
	for {
		size, fin, acked, changed := run.snapshot()
		if acked {
			return
		}
		offset = min(offset, size)
		if offset < size && !lost {
			n, err := readSpool(run.spoolPath(), buf[:min(size-offset, int64(len(buf)))], offset)
			if n == 0 {
				// The acknowledgment removes the recording.
				if !run.pendingAck() {
					return
				}
				failed++
				if failed < readTries {
					run.log.Warn("read the recording, trying again", "error", err)
					select {
					case <-time.After(readPause):
					case <-s.ctx.Done():
						return
					}
					continue
				}
				lost = true
				run.log.Error("the recording cannot be read, the output ends here", "offset", offset, "size", size, "error", err)
				if fin == nil {
					run.fail("the terminal output could not be read: " + err.Error())
				}
				continue
			}
			failed = 0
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
			// The server waits for every byte the frame names.
			last := *fin
			if offset < last.OutputSize {
				run.log.Warn("the recording is shorter than the output of the run", "sent", offset, "output_size", last.OutputSize)
				last.OutputSize = offset
			}
			data, err := wire.Marshal(last)
			if err != nil {
				run.log.Error("encode finished frame", "error", err)
				return
			}
			if err := s.conn.Write(s.ctx, websocket.MessageText, data); err != nil {
				return
			}
			run.markSent()
			run.log.Info("finished frame sent", "output_size", last.OutputSize)
			return
		}
		select {
		case <-changed:
		case <-s.ctx.Done():
			return
		}
	}
}

// readSpool reads the recording at offset. It returns an error only with no bytes.
func readSpool(path string, buf []byte, offset int64) (int, error) {
	f, err := os.Open(path) //nolint:gosec // the path is built by workspace.SafeJoin
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	n, err := f.ReadAt(buf, offset)
	if n > 0 {
		return n, nil
	}
	return 0, err
}

// handleStart starts a run. The run belongs to the runner, not to the connection:
// it uses workCtx, so a lost connection does not end it.
func (r *Runner) handleStart(_ context.Context, f *wire.Start) {
	if f.RunID == uuid.Nil || (f.TaskID == uuid.Nil) == (f.InitiativeID == uuid.Nil) {
		r.log.Warn("refused a start without run_id or without exactly one of task_id and initiative_id")
		return
	}
	r.mu.Lock()
	_, running := r.runs[f.RunID]
	refusable := r.accepting && !running
	r.mu.Unlock()
	// Without r.mu: the refusal sends a frame. Only this goroutine adds runs.
	if refusable && r.refuseIfNotReady(f.RunID) {
		return
	}
	r.mu.Lock()
	if !r.accepting {
		r.mu.Unlock()
		r.log.Warn("refused a start during the shutdown", "run_id", f.RunID)
		if !running {
			// Without an answer the server would count the run as lost.
			r.emit(wire.Refused{Type: wire.TypeRefused, RunID: f.RunID, Reason: "the runner is shutting down"}, uuid.Nil)
		}
		return
	}
	if _, known := r.runs[f.RunID]; known {
		r.mu.Unlock()
		r.log.Info("ignored a start with a known run_id", "run_id", f.RunID)
		return
	}
	run := newRun(f.RunID, f.TaskID, f.SessionID, f.TaskNumber, r.o.SpoolLimit, r.log)
	run.initiativeID = f.InitiativeID
	r.reportCatches(run)
	var earlier []<-chan struct{}
	if f.InitiativeID != uuid.Nil {
		run.log = run.log.With("initiative_id", f.InitiativeID)
	} else {
		run.branch = f.Branch
		for _, other := range r.runs {
			if other.taskID == f.TaskID {
				earlier = append(earlier, other.wait())
			}
		}
		if cleaned := r.cleaning[f.TaskID]; cleaned != nil {
			earlier = append(earlier, cleaned)
		}
	}
	run.lease = f.Lease
	run.meta = runMeta{Lease: f.Lease, PrepareRebase: f.PrepareRebase, Push: f.Push, PushRule: f.PushRule, DefaultBranch: f.DefaultBranch, RepositoryURL: f.RepositoryURL}
	r.runs[f.RunID] = run
	r.jobs.Add(1)
	if s := r.cur; s != nil {
		r.startPump(s, run, 0)
	}
	r.mu.Unlock()

	go func() {
		defer r.jobs.Done()
		r.execute(r.workCtx, run, f, earlier)
	}()
}

// execute prepares, runs and reports one run.
func (r *Runner) execute(ctx context.Context, run *run, f *wire.Start, earlier []<-chan struct{}) {
	fail := func(format string, args ...any) {
		msg := clip(run.redact(wire.PlaceError, fmt.Sprintf(format, args...)), 4000)
		run.log.Error("run failed before the agent ran", "error", msg)
		r.finishWithoutResult(ctx, run, wire.Finished{Error: &msg})
	}
	run.useSecrets(r.secretSet(ctx, f.ReadToken))
	// An earlier run of the task may still be ending, for example one the server
	// gave up after a long absence: two runs never share the worktree.
	// A cleanup of the task may still run: it would remove the directory made below.
	for _, done := range earlier {
		select {
		case <-done:
		case <-run.stopCh:
		case <-ctx.Done():
		}
	}
	if r.finishStopped(run) {
		return
	}
	// A run on a nearly full disk would fail halfway.
	if problem := r.diskProblem(); problem != "" {
		r.refuse(run, []string{problem}, failure{cause: gen.Disk})
		r.wakeTrim()
		return
	}
	var dir string
	var err error
	if f.InitiativeID != uuid.Nil {
		dir, err = r.o.Workspace.InitiativeRunDir(f.InitiativeID, f.RunID)
	} else {
		dir, err = r.o.Workspace.RunDir(f.TaskID, f.RunID)
	}
	if err == nil {
		err = run.setDir(dir)
	}
	// The lease, the push flag and the rule stay on disk for a restarted runner, from the start: the
	// runner can die during the preparation, and its report needs the lease of the run.
	if err == nil && f.InitiativeID == uuid.Nil {
		err = writeRunMeta(dir, run.meta)
	}
	if err != nil {
		r.failPreparation(run, failure{cause: workspace.HostCause(err)}, fmt.Sprintf("prepare the run directory: %v", err))
		return
	}
	if err := f.Validate(r.o.Policy); err != nil {
		fail("invalid start frame: %v", err)
		return
	}
	if f.AgentType == wire.Publication {
		r.publish(ctx, run, f)
		return
	}
	adapter, err := r.adapterFor(f.AgentType, f.Login)
	if err != nil {
		fail("%v", err)
		return
	}
	r.gate.mu.Lock()
	blocked := r.gate.blocked(f)
	r.gate.mu.Unlock()
	if blocked {
		r.finishWithoutResult(ctx, run, wire.Finished{SignedOut: true})
		return
	}
	// A stop during the preflight and the preparation ends them.
	prepCtx, cancelPrep := context.WithCancel(ctx)
	defer cancelPrep()
	go func() {
		select {
		case <-run.stopCh:
			cancelPrep()
		case <-prepCtx.Done():
		}
	}()
	if problems := r.probeBox(prepCtx, adapter); len(problems) > 0 {
		if r.finishStopped(run) {
			return
		}
		r.refuse(run, problems, failure{cause: gen.Preflight, agent: f.AgentType})
		return
	}
	// An unboxed process can read the host login even with a clean environment.
	if f.PublicationHelper && !r.sandbox.Boxed() {
		fail("Open PR assistance requires a sandbox to isolate the GitHub login")
		return
	}
	if r.o.HostPreflight != nil {
		found := r.o.HostPreflight(prepCtx, adapter, dir)
		if r.finishStopped(run) {
			return
		}
		if problems := found.All(); len(problems) > 0 {
			var why failure // Without a cause the runner stays ready.
			if len(found.Problems) > 0 {
				why = failure{cause: gen.Preflight, agent: f.AgentType}
			}
			r.refuse(run, problems, why)
			return
		}
	}
	var prep workspace.Prepared
	if f.InitiativeID != uuid.Nil {
		prep, err = r.o.Workspace.PrepareScratch(f.InitiativeID, f.RunID, f.Brief)
	} else {
		prep, err = r.o.Workspace.Prepare(prepCtx, workspace.PrepareInput{
			TaskID: f.TaskID, RunID: f.RunID, TaskNumber: f.TaskNumber, Branch: f.Branch, BranchPushed: f.BranchPushed, PendingPushCommit: f.PendingPushCommit,
			RepositoryURL: f.RepositoryURL, DefaultBranch: f.DefaultBranch, Brief: f.Brief,
			Readonly: r.allowedReadonly(run, f),
		})
	}
	if r.finishStopped(run) {
		return
	}
	if err != nil {
		r.failPreparation(run, failure{cause: workspace.HostCause(err), repository: f.RepositoryURL}, fmt.Sprintf("prepare the workspace: %v", err))
		return
	}
	run.keepStart(prep.BriefFile, nil, f, wire.Reading{})
	if f.InitiativeID == uuid.Nil {
		r.reportIndexes(prepCtx, run, f, prep)
	}

	box, err := r.newRunBox(prepCtx, run, f, adapter, prep)
	if r.finishStopped(run) {
		r.closeBox(run, box)
		return
	}
	if err != nil {
		r.refuse(run, []string{"prepare the box of the agent: " + err.Error()}, failure{cause: gen.Preflight, agent: f.AgentType})
		return
	}
	defer r.closeBox(run, box)
	if box != nil && box.statusFile != "" {
		if claude, ok := adapter.(agent.Claude); ok {
			inside := filepath.Join(box.realHome, ".windkraft", "status-line.json")
			adapter = claude.WithStatusLineFile(inside)
		}
	}
	// The status line calls the runner, which may lie elsewhere in the box.
	if box != nil && box.runnerAt != "" {
		if claude, ok := adapter.(agent.Claude); ok {
			claude.StatusLineCommand = strings.ReplaceAll(claude.StatusLineCommand, box.runnerFrom, box.runnerAt)
			adapter = claude
		}
	}
	if r.o.RepositoryPreflight != nil && f.InitiativeID == uuid.Nil { // A scratch directory has no repository.
		checkout := host.Checkout{
			Worktree: prep.Worktree, Mirror: prep.Mirror, Ref: prep.Ref, RunID: f.RunID.String(),
			LockInstall: r.lockInstall(f.TaskID, box != nil),
		}
		if box != nil {
			checkout.Install = box.exec(r.o.Workspace.BaseEnv(), prep.Worktree, host.MiseTimeout)
		}
		result := r.o.RepositoryPreflight(prepCtx, checkout)
		if result.Retried != "" {
			run.log.Warn("ran mise install a second time", "first_failure", clip(run.redact(wire.PlaceError, result.Retried), wire.MaxRefusedReason))
		}
		if r.finishStopped(run) {
			return
		}
		if len(result.Problems) > 0 {
			r.refuse(run, result.Problems, failure{cause: result.Cause, repository: f.RepositoryURL, push: result.Push, check: true})
			return
		}
	}
	if f.InitiativeID == uuid.Nil {
		if err := box.pullLFS(prepCtx, r.o.Workspace.BaseEnv(), prep.Worktree); err != nil {
			if r.finishStopped(run) {
				return
			}
			fail("fetch the files of Git LFS: %v", err)
			return
		}
	}
	if f.InitiativeID == uuid.Nil {
		if head, err := r.o.Workspace.Head(ctx, f.TaskID); err != nil {
			run.log.Warn("read the tip of the task branch", "error", err)
		} else {
			run.startHead = head
		}
		run.meta.StartHead = run.startHead
		run.meta.PushState = &pushState{Expected: prep.RemoteTip}
		run.pushURL = prep.PushURL
		if prep.RemoteTip != "" && prep.RemoteTip == f.PendingPushCommit {
			run.meta.PushState.Verified = prep.RemoteTip
		}
		if err := writeRunMeta(dir, run.meta); err != nil {
			fail("keep the settings of the run: %v", err)
			return
		}
	}

	for _, skipped := range prep.ReadonlySkipped {
		run.log.Warn("read-only repository skipped", "repository", skipped)
	}
	if prep.StaleBase != "" {
		run.log.Warn("the empty task branch stays on an old commit of the default branch", "reason", prep.StaleBase)
	}
	var reading wire.Reading
	loaded, err := r.checkPlugins(ctx, run, adapter, prep, box, &reading)
	// The brief is complete now, also when a missing plugin ends the run.
	run.keepStart(prep.BriefFile, loaded, f, reading)
	if err != nil {
		fail("%v", err)
		return
	}
	// The agent reads the read-only repositories.
	var addDirs []string
	if prep.ReadonlyDir != "" {
		addDirs = append(addDirs, prep.ReadonlyDir)
	}
	spec := agent.Spec{CommandOutputChars: f.CommandOutputChars, Model: f.Model, Thinking: f.Thinking, SessionID: uuid.NewString(), AddDirs: addDirs}
	headless, isHeadless := adapter.(agent.Headless)
	terminal, isTerminal := adapter.(agent.Terminal)
	// A headless agent resumes with the ID it reported itself. Another agent resumes only when it takes the
	// session ID of the runner, the others start fresh with the full prompt.
	// A turn of an initiative never resumes: its input is built again each time.
	if stored, ok := r.o.Workspace.StoredAgentSession(f.TaskID, f.SessionID); ok && f.Resume && f.InitiativeID == uuid.Nil {
		switch {
		case isHeadless && headless.ResumeWith(stored):
			spec.AgentSessionID, spec.Resume = stored, true
		case !isHeadless && isTerminal && terminal.Resumable() && uuid.Validate(stored) == nil:
			spec.SessionID, spec.Resume = stored, true
		}
	}
	var prior *workspace.UsageTotal
	if isHeadless && spec.Resume {
		if t, ok := r.o.Workspace.StoredUsageTotal(f.TaskID, f.SessionID); ok {
			prior = &t
		}
	}
	run.oomKills, run.oomKnown = r.o.OOMKills()
	began := r.o.Now()
	out, ps, err := r.launch(ctx, run, f, adapter, prep, box, spec, prior)
	if err == nil && spec.Resume && !out.tokenStop && !out.stood && out.tell == nil && r.resumeFailed(run, out, ps, prep, r.o.Now().Sub(began)) {
		run.log.Warn("the resumed agent session ended at once without a result, starting a fresh session")
		spec = agent.Spec{CommandOutputChars: f.CommandOutputChars, Model: f.Model, Thinking: f.Thinking, SessionID: uuid.NewString(), AddDirs: addDirs}
		began, prior = r.o.Now(), nil
		out, ps, err = r.launch(ctx, run, f, adapter, prep, box, spec, prior)
	}
	if err == nil && out.tell != nil {
		out, ps, err = r.tellHeadless(ctx, run, f, adapter, headless, prep, box, spec, prior, began, out, ps)
	}
	if err != nil {
		fail("%v", err)
		return
	}
	// The agent has a session to resume only after a run that produced output.
	if run.outputSize() > 0 && f.InitiativeID == uuid.Nil {
		id := ""
		switch {
		case isHeadless && out.sessionID != "" && headless.ResumeWith(out.sessionID):
			id = out.sessionID
		case !isHeadless && isTerminal && terminal.Resumable():
			id = spec.SessionID
		}
		if out.usageTotal != nil {
			if err := r.o.Workspace.StoreUsageTotal(f.TaskID, f.SessionID, *out.usageTotal); err != nil {
				run.log.Warn("store the usage total", "error", err)
			}
		}
		if id != "" {
			if err := r.o.Workspace.StoreAgentSession(f.TaskID, f.SessionID, id); err != nil {
				run.log.Warn("store the agent session", "error", err)
			}
		}
	}
	r.report(ctx, run, f, ps, out, prep)
}

// finishStopped ends a run that was stopped before the agent started and
// reports whether it did.
func (r *Runner) finishStopped(run *run) bool {
	if !run.stopRequested() {
		return false
	}
	fin := wire.Finished{Stopped: run.stopReason() == stopServer}
	if !fin.Stopped {
		msg := "the runner shut down"
		fin.Error, fin.Interrupted = &msg, true
	}
	r.finishWithoutResult(r.workCtx, run, fin)
	return true
}

// failPreparation ends a run that could not be prepared: an error of the host
// refuses it, any other one fails it.
func (r *Runner) failPreparation(run *run, f failure, msg string) {
	if f.cause != "" {
		r.refuse(run, []string{msg}, f)
		return
	}
	msg = clip(run.redact(wire.PlaceError, msg), 4000)
	run.log.Error("run failed before the agent ran", "error", msg)
	r.finishWithoutResult(r.workCtx, run, wire.Finished{Error: &msg})
}

// finishWithoutResult ends a run that has no result for the server. It still
// says when the branch of the task is on the remote, because the agent may have
// pushed it.
func (r *Runner) finishWithoutResult(ctx context.Context, run *run, fin wire.Finished) {
	if run.branch != "" && r.o.Workspace.OwnsRemoteBranch(context.WithoutCancel(ctx), run.taskID, run.branch) {
		pushed := true
		fin.Pushed = &pushed
	}
	r.settlePush(ctx, run, run.branch, &fin)
	run.finish(fin)
}

// refuse ends a run before the agent started because the preflight found
// problems or the host could not prepare it. It tells the server with a refused
// frame and forgets the run: the run is no failed run. With a cause the runner
// is not ready until its check passes. The worktree stays for the next run of
// the task. A frame lost with the connection is fine: the server loses a run
// that stays starting too long.
func (r *Runner) refuse(run *run, problems []string, f failure) {
	reason := clip(run.redact(wire.PlaceError, strings.Join(problems, "; ")), wire.MaxRefusedReason)
	run.log.Warn("refused the run", "reason", reason, "cause", f.cause)
	if !run.refuse() {
		return
	}
	r.mu.Lock()
	delete(r.runs, run.id)
	r.mu.Unlock()
	frame := wire.Refused{Type: wire.TypeRefused, RunID: run.id, Reason: reason}
	if f.cause == "" {
		frame.Repository = f.check
		r.emit(frame, uuid.Nil)
		return
	}
	if !wire.ValidRepositoryAddress(f.repository) {
		f.repository, f.push = "", false
	}
	frame.Host = &wire.HostFailure{Cause: f.cause, RepositoryURL: f.repository, Push: f.push}
	r.ready.mu.Lock()
	defer r.ready.mu.Unlock()
	r.ready.addLocked(f, reason)
	r.emit(frame, uuid.Nil)
}

// pluginLister is implemented by an adapter whose agent loads plugins.
type pluginLister interface{ PluginBinary() string }

// checkPlugins lists the plugins the session loads and compares them with the
// plugins the repository enables: it logs both and names loaded and missing
// plugins in the brief. A missing plugin is a warning, or
// an error when the runner requires enabled plugins. It returns every loaded
// plugin: nil when they are unknown, an empty list when there are none.
func (r *Runner) checkPlugins(ctx context.Context, run *run, adapter agent.Adapter, prep workspace.Prepared, box *runBox, reading *wire.Reading) ([]wire.RunPlugin, error) {
	lister, ok := adapter.(pluginLister)
	if !ok {
		return nil, nil
	}
	enabled, err := plugins.Enabled(prep.Worktree)
	if err != nil {
		run.log.Warn("the plugins of the repository cannot be read", "error", err)
		enabled = nil
	} else if wire.ValidIdentifiers(enabled) {
		reading.Expected = append([]string{}, enabled...)
	}
	var exec checks.Exec
	var tree plugins.ClaudeTree
	switch {
	case r.o.PluginExec != nil:
		exec = r.o.PluginExec(prep.Worktree)
	case box != nil:
		// The program reads what the repository says, so it runs in the box.
		tree = box.claudeTree
		exec = box.exec(loginEnv(adapter, r.o.Workspace.BaseEnv()), prep.Worktree, time.Minute)
	default:
		env := r.signInEnv(adapter)
		if adapter.Type() == gen.Codex {
			var finish func()
			env, finish, err = r.privateCodexHome(env)
			if err != nil {
				return nil, fmt.Errorf("prepare the Codex login for plugin inventory: %w", err)
			}
			defer finish()
		}
		exec = checks.WithEnvironment(prep.Worktree, time.Minute, env)
	}
	installed, err := plugins.InstalledIn(ctx, exec, string(adapter.Type()), lister.PluginBinary(), prep.Worktree, tree)
	if err != nil {
		run.log.Warn("the loaded plugins cannot be listed", "error", err, "enabled", enabled)
		if r.o.RequireEnabledPlugins && len(enabled) > 0 {
			return nil, fmt.Errorf("enabled plugin %s is not loaded on this runner: %w", enabled[0], err)
		}
		return nil, nil
	}
	loaded := recordInventory(reading, installed)
	run.skillFiles = plugins.SkillFiles(prep.Worktree, prep.ReadonlyDir, reading.Owners)
	all := reportedPlugins(loaded)
	if len(enabled) == 0 {
		return all, nil
	}
	own := plugins.Enabling(enabled, loaded)
	versions, pluginSkills := make([]string, len(own)), []string{}
	for i, p := range own {
		versions[i] = p.Label()
		pluginSkills = append(pluginSkills, p.Skills...)
	}
	run.log.Info("plugins of the session", "enabled", enabled, "loaded", versions, "skills", pluginSkills)
	missing := plugins.Missing(enabled, loaded)
	for _, id := range missing {
		run.log.Warn("enabled plugin is not loaded", "plugin", id)
	}
	line := pluginSummary(own, missing)
	if line != "" {
		f, err := os.OpenFile(prep.BriefFile, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // the brief file of the run
		if err == nil {
			_, err = f.WriteString("\n# Skills\n\n" + line + "\n")
			err = errors.Join(err, f.Close())
		}
		if err != nil {
			run.log.Warn("the plugin line cannot be added to the brief", "error", err)
		}
	}
	if len(missing) > 0 && r.o.RequireEnabledPlugins {
		return all, fmt.Errorf("enabled plugin %s is not loaded on this runner", missing[0])
	}
	return all, nil
}

// Keep repository text in the brief within the same limits as the run report.
func pluginSummary(own []plugins.Plugin, missing []string) string {
	var loaded []plugins.Plugin
	for _, p := range own {
		if len(loaded) == wire.MaxRunPlugins {
			break
		}
		if (wire.RunPlugin{ID: p.ID, Version: p.Version}).Valid() {
			loaded = append(loaded, p)
		}
	}
	lines := []string{}
	if line := plugins.Line(loaded); line != "" {
		lines = append(lines, line)
	}
	var ids []string
	for _, id := range missing {
		if len(loaded)+len(ids) == wire.MaxRunPlugins {
			break
		}
		if (wire.RunPlugin{ID: id}).Valid() {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		lines = append(lines, "Missing plugins: "+strings.Join(ids, ", ")+".")
	}
	if len(loaded)+len(ids) < len(own)+len(missing) {
		lines = append(lines, "Some plugin entries exceeded the report limits.")
	}
	return strings.Join(lines, "\n")
}

// reportedPlugins are the loaded plugins as the server is told them. An entry
// outside the limits is left out.
func reportedPlugins(loaded []plugins.Plugin) []wire.RunPlugin {
	out := []wire.RunPlugin{}
	for _, p := range loaded {
		rp := wire.RunPlugin{ID: p.ID, Version: p.Version}
		if len(out) < wire.MaxRunPlugins && rp.Valid() {
			out = append(out, rp)
		}
	}
	return out
}

// allowedReadonly keeps the read-only repositories of a start frame that the
// policy of the runner allows and logs the others.
func (r *Runner) allowedReadonly(run *run, f *wire.Start) []wire.ReadonlyRepository {
	var out []wire.ReadonlyRepository
	for _, ro := range f.ReadonlyRepositories {
		repo, err := wire.ParseRepository(ro.RepositoryURL)
		if err != nil {
			continue // Validate refused it before.
		}
		if !r.o.Policy.RepositoryAllowed(repo) {
			run.log.Info("read-only repository skipped: not on the list of repositories of this runner", "repository", repo.Slug())
			continue
		}
		out = append(out, ro)
	}
	return out
}

// resumeFailed tells that a resumed start ended within the probe time with
// nothing useful: no result, no stop, no timeout, no output failure.
func (r *Runner) resumeFailed(run *run, out outcome, ps *os.ProcessState, prep workspace.Prepared, took time.Duration) bool {
	if out.signedOut || took > r.o.ResumeProbe || out.timedOut || out.stopped || out.shutdown || out.failed || out.usageLimit.Hit || ps == nil {
		return false
	}
	if _, err := os.Lstat(prep.ResultFile); err == nil {
		return false
	}
	return !run.stopRequested()
}

// launch starts the agent the way its adapter asks for: without a terminal when
// the adapter reads an event stream, in a pseudo terminal when it reads a screen.
//
// Whatever way the agent ends, the processes the run left behind end before launch returns, so
// the run is reported and its directory removed only after them. The temporary folder of the run
// is made empty before the start and removed after those processes ended.
func (r *Runner) launch(ctx context.Context, run *run, f *wire.Start, adapter agent.Adapter, prep workspace.Prepared, box *runBox, spec agent.Spec, prior *workspace.UsageTotal) (outcome, *os.ProcessState, error) {
	r.sweepTemp()
	tmp, err := r.o.Workspace.CreateTempDir(run.id)
	if err != nil {
		return outcome{}, nil, fmt.Errorf("create the temporary folder of the run: %w", err)
	}
	prep.TempDir = tmp
	var inBox *runBox
	if box != nil {
		// The box of this start: its temporary folder, the signing socket in it
		// and the renewed logins that are copied back while it runs.
		started := *box
		// The last mount of a path wins, so nothing else takes the place of the folder.
		started.box.Mounts = append(slices.Clone(box.box.Mounts), boundary.Mount{Source: tmp, Target: boxTempDir, Writable: true})
		prep.TempDir = boxTempDir
		if box.signer != nil {
			socket := filepath.Join(tmp, "sign")
			stop, err := box.signer.Serve(ctx, socket)
			if err != nil {
				return outcome{}, nil, fmt.Errorf("serve the signing key: %w", err)
			}
			defer stop()
			started.env = append(slices.Clone(box.env), "SSH_AUTH_SOCK="+boxTempDir+"/sign")
		}
		inBox = &started
		done := make(chan struct{})
		var watch sync.WaitGroup
		watch.Add(1)
		go func() {
			defer watch.Done()
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-done:
					return
				case <-tick.C:
					r.logins.sync(box.logins)
				}
			}
		}()
		defer watch.Wait()
		defer close(done)
	}
	// Deferred calls run last first: no process of the run writes there when the folder goes.
	defer r.removeTemp(run)
	defer r.endLeftovers(run.log, run.id)
	defer run.flushOutput() // the agent ended, and with it its output
	if f.InitiativeID == uuid.Nil {
		dir, stop, err := r.servePushes(ctx, run, f, inBox, tmp, prep.TempDir)
		if err != nil {
			return outcome{}, nil, fmt.Errorf("prepare Git hooks: %w", err)
		}
		defer stop()
		prep.HooksDir = dir
	}
	h, headless := adapter.(agent.Headless)
	var turn *turnFiles
	if reporter, ok := adapter.(agent.TurnReporter); ok && !headless {
		hostEnv := lookupEnv(r.o.Workspace.BaseEnv())(reporter.EnvFileVar())
		files, with, env, err := newTurnFiles(tmp, prep.TempDir, hostEnv, reporter)
		if err != nil {
			run.log.Warn("the runner cannot tell whether the agent stands still", "error", err)
		} else {
			turn, adapter = files, with
			prep.EnvFileVar, prep.EnvFile = reporter.EnvFileVar(), env
		}
	}
	if headless {
		return r.runHeadless(ctx, run, f, adapter, h, prep, inBox, spec, prior)
	}
	if t, ok := adapter.(agent.Terminal); ok {
		return r.runAgent(ctx, run, f, adapter, t, prep, inBox, spec, turn)
	}
	return outcome{}, nil, fmt.Errorf("the adapter of %s names no way to run its program", adapter.Type())
}

// agentCommand builds the process of a start for both ways: it removes the result
// file of an earlier attempt, sets the directory and the environment, and starts
// the receiver of the usage export when the runner collects usage. The caller ends
// the receiver with the returned cleanup function.
func (r *Runner) agentCommand(ctx context.Context, run *run, f *wire.Start, adapter agent.Adapter, prep workspace.Prepared, box *runBox, command agent.Command, credential *launchCredential) (*boundary.Command, func(), bool, error) {
	// A result file of an earlier attempt of this run must not count for the next.
	_ = os.Remove(prep.ResultFile)

	allow := r.envAllow(adapter)
	base := r.o.Workspace.BaseEnv()
	// Resolve the host login before adding any values from the run.
	var home string
	if f.AgentType == gen.Codex {
		login := loginEnv(adapter, statusEnv(base, allow))
		if box == nil {
			home = agent.CodexHome(login)
		} else {
			// The box already maps the login, including the default under HOME.
			home = lookupEnv(login)("CODEX_HOME")
		}
	}
	var telemetry []string
	enabled := false
	done := func() {}
	if r.o.Usage {
		sink, err := startUsageSink(ctx, run.runDir(), run.log)
		if err != nil {
			// The run goes on without the numbers.
			run.log.Warn("the agent runs without usage collection", "error", err.Error())
		} else {
			enabled = true
			done = func() { sink.Close(ctx, r.o.UsageGrace) }
			if f.AgentType == gen.Claude && f.TaskID != uuid.Nil {
				sink.out.watchTokens(run.runDir(), f.RunWarningTokens, f.RunStopTokens, func(used int64, stop bool) {
					first := used > 0 && run.warning.CompareAndSwap(0, used)
					if stop {
						run.requestStop(stopTokens)
					}
					if first {
						r.sendNow(wire.TokenWarning{Type: wire.TypeTokenWarning, RunID: f.RunID, Lease: f.Lease, Used: used})
					}
				})
			}
			telemetry = adapter.TelemetryEnv(sink.Endpoint())
			if len(telemetry) > 0 {
				run.keepMeta(func(m *runMeta) { m.SkillsCollected = true })
			}
		}
	}
	env := loginEnv(adapter, agentEnv(base, allow, prep, r.o.ServerURL, f.ReadToken, f.RunID, telemetry...))
	if f.AgentType == gen.Opencode && f.CommandOutputChars > 0 {
		var configErr error
		env, configErr = openCodeOutput(env, f.CommandOutputChars)
		if configErr != nil {
			done()
			return nil, nil, false, configErr
		}
	}
	if f.PublicationHelper {
		env = without(env, []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_CONFIG_DIR", "SSH_AUTH_SOCK"})
	}
	env, err := hookEnv(env, prep, f.RepositoryURL, box != nil)
	if err != nil {
		done()
		return nil, nil, false, err
	}
	var cmd *boundary.Command
	if box != nil {
		if f.AgentType == gen.Codex {
			env = withCodexHome(env, home)
		}
		// The program of the command, where the adapter names another one.
		program := *box
		program.addAgent(ctx, r.o.Workspace.BaseEnv(), command.Path)
		if err = program.mountPoints(); err != nil {
			done()
			return nil, nil, false, fmt.Errorf("prepare the box of the agent: %w", err)
		}
		box = &program
		cmd, err = box.command(ctx, prep.Worktree, env, command.Path, command.Args...)
	} else {
		if f.AgentType == gen.Codex {
			var finish finishHome
			home, finish, err = r.openCodexHome(home, false)
			if err != nil {
				done()
				return nil, nil, false, err
			}
			env = withCodexHome(env, home)
			end := done
			done = func() { _ = finish(true); end() }
		}
		cmd, err = boundary.None{}.Command(ctx, boundary.Box{Dir: prep.Worktree, Env: env}, command.Path, command.Args...)
	}
	if err != nil {
		done()
		return nil, nil, false, fmt.Errorf("build the box of the agent: %w", err)
	}
	if credential != nil && f.AgentType == gen.Codex {
		*credential = commandCredential(env, home, box)
	}
	return cmd, done, enabled, nil
}

// announceStart logs the start and sends the started frame once per run.
func (r *Runner) announceStart(run *run, f *wire.Start, cmd *boundary.Command, spec agent.Spec, enabled bool) {
	run.log.Info("agent started", "pid", cmd.Process.Pid, "step_key", f.StepKey, "resume", spec.Resume)
	if run.markStartedOnce(enabled) {
		r.emit(wire.Started{UsageEnabled: &enabled, Type: wire.TypeStarted, RunID: f.RunID, Lease: f.Lease}, uuid.Nil)
	}
}

// runAgent starts the agent in a pseudo terminal, copies its output to the spool
// and waits for its end. The first call of a run announces the start. The
// context ends only after the runs ended, so the monitor stops the agent first.
func (r *Runner) runAgent(ctx context.Context, run *run, f *wire.Start, adapter agent.Adapter, terminal agent.Terminal, prep workspace.Prepared, box *runBox, spec agent.Spec, turn *turnFiles) (outcome, *os.ProcessState, error) {
	command, err := terminal.Command(spec)
	if err != nil {
		return outcome{}, nil, fmt.Errorf("build the agent command: %w", err)
	}
	if box != nil {
		withTTY := *box
		withTTY.box.Terminal = true
		box = &withTTY
	}
	cmd, endUsage, usageEnabled, err := r.agentCommand(ctx, run, f, adapter, prep, box, command, nil)
	if err != nil {
		return outcome{}, nil, err
	}
	defer endUsage()
	defer cmd.Close()
	ptmx, tty, err := startTerminal(cmd.Cmd, &pty.Winsize{Rows: uint16(f.Rows), Cols: uint16(f.Cols)}) //nolint:gosec // validated to 1..1000
	cmd.Started()
	if err != nil {
		return outcome{}, nil, fmt.Errorf("start the agent: %w", err)
	}
	r.announceStart(run, f, cmd, spec, usageEnabled)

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

	stopKeys := make(chan struct{})
	// The keys of an answer go out from a goroutine, so the monitor never waits for them.
	send := func(steps []agent.KeyStep) {
		go func() {
			for _, step := range steps {
				select {
				case <-stopKeys:
					return
				default:
				}
				_, _ = ptmx.Write(step.Keys)
				select {
				case <-time.After(step.Pause):
				case <-stopKeys:
					return
				}
			}
		}()
	}
	out := r.monitor(run, f, terminal, cmd, exitCh, prep, send, turn)
	close(stopKeys) // before the terminal is closed: no key is written to a closed terminal

	cmd.Close()     // stragglers of the process group, or of the box
	_ = tty.Close() // the agent ended: the read gets the rest of the output and then ends
	select {
	case <-readerDone:
	case <-time.After(2 * time.Second):
	}
	_ = ptmx.Close()
	<-readerDone
	return out, cmd.ProcessState, nil
}

// startupWatch is the state of the watch for start-up dialogs.
type startupWatch struct {
	active     bool
	began      time.Time
	answered   map[string]bool
	answeredAt time.Time
	pending    string // why the last reading shows a screen that waits, "" when it does not
	// workingSince is when the readings began to show a working session without a break, zero
	// when the last reading that said anything was not working. The mode line of a session
	// without a login shows before its "Not logged in" footer, so one reading does not count.
	workingSince time.Time
}

// failStart ends the run because the start did not reach a session. It is the one place
// where a failed start ends a run.
func failStart(run *run, why string) {
	run.fail("the agent waits for input at start: " + why)
}

// watchStartup answers the known start-up dialogs once each and ends the run
// when a dialog stays after its answer or an unknown prompt waits for input.
// It reads the last rows of the screen and never sleeps: the keys of an answer
// go out from their own goroutine. It returns true when the run must end.
func (r *Runner) watchStartup(run *run, terminal agent.Terminal, sw *startupWatch, send func([]agent.KeyStep), now time.Time) bool {
	if now.Sub(sw.began) > r.o.StartupWindow {
		// Working sets active to false, so the session never started when it is still set.
		sw.active = false
		if sw.pending != "" {
			failStart(run, sw.pending)
			return true
		}
		// No dialog waits and no reading showed a working session. That is not proof of a
		// dead start: on a busy host a session takes longer than the window, and a screen
		// the adapter does not know reads as nothing. Ending such a run kills healthy work,
		// so the watch only stops here. The timeout of the run ends a session that is dead.
		run.log.Warn("no working session seen within the start window, the run goes on", "window", r.o.StartupWindow.String())
		return false
	}
	screen, last := run.tailBytes()
	if len(screen) == 0 {
		return false
	}
	st := terminal.Startup(screen)
	sw.pending = ""
	if st.Dialog != "" || st.Blocked != "" {
		sw.workingSince = time.Time{}
	}
	switch {
	case st.Working:
		if sw.workingSince.IsZero() {
			sw.workingSince = now
		}
		if now.Sub(sw.workingSince) >= r.o.StartupSettle {
			sw.active = false // the session works and held for the settle time
		}
	case st.Dialog != "":
		sw.pending = "the " + st.Dialog + " dialog is still shown"
		if sw.answered[st.Dialog] {
			// Still the newest thing on screen. A late redraw of the answered dialog
			// restarts the wait, so only a screen that stays counts as stuck.
			if now.Sub(sw.answeredAt) >= r.o.StartupStuck && now.Sub(last) >= r.o.StartupRearm {
				failStart(run, "the "+st.Dialog+" dialog is still shown after the answer")
				return true
			}
			return false
		}
		if now.Sub(last) < r.o.StartupQuiet {
			return false // the dialog is still drawn
		}
		run.log.Info("answering a start-up dialog", "dialog", st.Dialog)
		send(st.Keys)
		sw.answered[st.Dialog] = true
		sw.answeredAt = now
	case st.Blocked != "":
		sw.pending = st.Blocked
		if now.Sub(last) >= r.o.StartupSettle {
			failStart(run, st.Blocked)
			return true
		}
	}
	return false
}

type outcome struct {
	tokenStop  bool
	signedOut  bool
	failed     bool
	timedOut   bool
	stopped    bool
	shutdown   bool
	usageLimit agent.UsageLimit
	// exitNote says that the agent ended without a valid result file, with the last line of its
	// error output, or that the runner ended it because it stood still. A valid result file
	// outweighs it.
	exitNote string
	// stood is set when the runner ended the agent because it stood still.
	stood bool
	// The rest is set by a headless run only.
	// tell is set when the runner ended an agent that stood still, to start its session again
	// with a message.
	tell *stillHang
	// sessionID is the session ID the agent reported in its event stream.
	sessionID string
	// usageTotal is the token total of the agent session the agent reported last.
	usageTotal *workspace.UsageTotal
	// failure is why the agent reported that the run cannot succeed.
	failure string
}

// monitor waits for the end of the agent and ends it when it must.
func (r *Runner) monitor(run *run, f *wire.Start, terminal agent.Terminal, cmd *boundary.Command, exitCh <-chan struct{}, prep workspace.Prepared, send func([]agent.KeyStep), turn *turnFiles) outcome {
	var out outcome
	sw := startupWatch{active: true, began: r.o.Now(), answered: map[string]bool{}}
	timeout := time.NewTimer(time.Duration(f.TimeoutSecs) * time.Second)
	defer timeout.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()

	watch := resultWatch{path: prep.ResultFile}
	still := r.newStillWatch(stillBusyTerminal, false)

	for {
		select {
		case <-exitCh:
			return out
		case <-timeout.C:
			out.timedOut = true
			run.log.Warn("run timed out, ending the agent")
		case <-run.stopCh:
			out.tokenStop = run.stopReason() == stopTokens
			out.stopped = run.stopReason() == stopServer
			out.shutdown = run.stopReason() == stopShutdown
			out.failed = run.stopReason() == stopOutput
			run.log.Info("stop requested, ending the agent")
		case now := <-tick.C:
			if sw.active && r.watchStartup(run, terminal, &sw, send, now) {
				// The start may have stopped at a login screen: read the state again.
				r.checkSignIn()
				out.failed = true
				r.terminate(cmd, exitCh)
				return out
			}
			switch watch.check(now, r.o.Settle) {
			case resultSettled:
				run.log.Info("result file is stable, ending the agent")
				r.terminate(cmd, exitCh)
				return out
			case resultPresent:
				continue
			case resultAbsent:
			}
			tail, lastOutput := run.tailBytes()
			if len(tail) > 0 && now.Sub(lastOutput) >= r.o.QuietLimit {
				if u := terminal.DetectUsageLimit(tail, r.o.Now()); u.Hit {
					run.log.Warn("agent stopped at a usage limit, ending it")
					out.usageLimit = u
					r.terminate(cmd, exitCh)
					return out
				}
			}
			if turn == nil || !still.due(now) {
				continue
			}
			sample := stillSampleOf(run)
			turn.sample(&sample)
			switch still.check(now, sample) {
			case stillTell:
				run.log.Warn("the agent stands still, telling it")
				message := stillMessage("Your turn ended and nothing has happened for "+stillFor(r.o.StillLimit)+".", stillLines(run, still.hang.commands), false)
				// A bracketed paste arrives whole, and the Enter after it sends it.
				send([]agent.KeyStep{{Keys: []byte("\x1b[200~" + message + "\x1b[201~"), Pause: 500 * time.Millisecond}, {Keys: []byte("\r")}})
			case stillEnd:
				run.log.Warn("the agent still stands still, ending it")
				out.stood, out.exitNote = true, stillReason(still.hang.since, "did not go on after a message", stillLines(run, still.hang.commands))
				r.terminate(cmd, exitCh)
				return out
			case stillNothing:
			}
			continue
		}
		r.terminate(cmd, exitCh)
		return out
	}
}

// resultWatch watches the result file of a run until it stops changing.
type resultWatch struct {
	path   string
	size   int64
	mod    time.Time
	stable time.Time
}

type resultState int

const (
	resultAbsent  resultState = iota // no file yet
	resultPresent                    // a file that is not done, or that is refused when the result is read
	resultSettled                    // a file that did not change for the settle time
)

// check looks at the file once. A file that is not a regular file is present and never settles.
func (w *resultWatch) check(now time.Time, settle time.Duration) resultState {
	st, err := os.Lstat(w.path)
	if err != nil {
		return resultAbsent
	}
	if !st.Mode().IsRegular() {
		return resultPresent
	}
	if st.Size() != w.size || !st.ModTime().Equal(w.mod) {
		w.size, w.mod, w.stable = st.Size(), st.ModTime(), now
	}
	if st.Size() > 0 && now.Sub(w.stable) >= settle {
		return resultSettled
	}
	return resultPresent
}

// terminate ends the agent gracefully: SIGTERM to it, and after the grace period
// SIGKILL to everything it started.
func (r *Runner) terminate(cmd *boundary.Command, exitCh <-chan struct{}) {
	cmd.Terminate()
	select {
	case <-exitCh:
		return
	case <-time.After(r.o.TermGrace):
	}
	cmd.Close()
	<-exitCh
}

// report reads the result, pushes the branch and stores the final frame.
func (r *Runner) report(ctx context.Context, run *run, f *wire.Start, ps *os.ProcessState, out outcome, prep workspace.Prepared) {
	fin := wire.Finished{StoppedByTokenLimit: out.tokenStop, WarningTokensUsed: run.warning.Load(), SignedOut: out.signedOut, TimedOut: out.timedOut, Stopped: out.stopped}
	if ps != nil {
		code := exitCode(ps)
		fin.ExitCode = &code
	}

	result, valid, rerr := readResult(prep.ResultFile)
	if out.tokenStop {
		result, valid, rerr = nil, false, nil
	}
	if out.signedOut && !valid {
		result = nil
	}
	if result != nil {
		redacted := run.redact(wire.PlaceResult, *result)
		result = &redacted
	}
	var problems []string
	// The agent may end by the signal of the shutdown before the monitor sees the stop.
	shutdown := out.shutdown || (run.stopReason() == stopShutdown && !out.timedOut)
	if shutdown {
		problems = append(problems, "the runner shut down")
	}
	if rerr != nil {
		problems = append(problems, rerr.Error())
	}
	if why := run.outputFailure(); why != "" {
		problems = append(problems, why)
	}
	if out.failure != "" {
		problems = append(problems, out.failure)
	}
	if out.exitNote != "" && !valid {
		problems = append(problems, out.exitNote)
	}
	fin.BranchMoved = r.tipMoved(ctx, run, f.TaskID, run.startHead, f.Branch, f.DefaultBranch)
	run.meta.StoppedByTokenLimit, run.meta.WarningTokensUsed = out.tokenStop, fin.WarningTokensUsed
	run.meta.TimedOut, run.meta.Stopped = fin.TimedOut, fin.Stopped
	run.meta.BranchMoved = fin.BranchMoved != nil && *fin.BranchMoved
	if err := writeRunMeta(prep.RunDir, run.meta); err != nil {
		run.log.Warn("keep how the run ended", "error", err)
	}
	if (valid || out.tokenStop) && f.InitiativeID == uuid.Nil {
		if problem := r.deliver(ctx, run, f.TaskID, f.Branch, run.meta, result, &fin); problem != "" {
			problems = append(problems, problem)
			result = nil
		}
	}
	fin.Result = result
	// After the push, and for every ended run: the agent may have pushed the
	// branch itself before its run failed.
	fin.MovedTipPushed = r.movedTipPushed(ctx, run, f.TaskID, fin.BranchMoved, f.Branch, f.DefaultBranch)
	if f.InitiativeID == uuid.Nil {
		fin.PushedCommit = r.pushedCommit(ctx, run, f.TaskID, f.Branch)
		r.settlePush(ctx, run, f.Branch, &fin)
	}

	// Only what the monitor saw while the agent ran counts. An agent that
	// timed out, was stopped, crashed or was shut down is never read for a limit.
	if !valid && out.usageLimit.Hit {
		fin.UsageLimit = true
		fin.UsageLimitUtil = out.usageLimit.Until
	}
	if !valid && !out.tokenStop && !out.stopped && !out.shutdown && !out.usageLimit.Hit && run.oomKnown {
		// With runs in parallel the runner cannot tell whose process it was.
		if kills, ok := r.o.OOMKills(); ok && kills > run.oomKills {
			problems = append(problems, "the kernel killed a process of this runner for lack of memory while the run was active")
		}
	}
	if len(problems) > 0 {
		msg := clip(run.redact(wire.PlaceError, strings.Join(problems, "; ")), 4000)
		fin.Error = &msg
	}
	fin.Interrupted = shutdown && !valid
	run.log.Info("run ended", "timed_out", fin.TimedOut, "stopped", fin.Stopped, "valid_result", valid, "usage_limit", fin.UsageLimit)
	if fin.Result == nil {
		r.finishWithoutResult(ctx, run, fin)
		return
	}
	run.finish(fin)
}

// deliver identifies the diff, pushes the branch and checks the repository and title of the
// pull request of a run with a valid result. It fills DiffIdentity,
// ChangeIdentity and Pushed of the final frame and returns why the result does not count, or "".
func (r *Runner) deliver(ctx context.Context, run *run, taskID uuid.UUID, branch string, meta runMeta, result *string, fin *wire.Finished) string {
	fin.CheckedHead, _ = r.o.Workspace.Head(ctx, taskID)
	// Before the push, so it describes the tip that is pushed.
	if id, own, err := r.o.Workspace.DiffIdentity(ctx, taskID, branch, meta.DefaultBranch); err != nil {
		run.log.Warn("identify the diff of the task branch, a review runs again", "error", err)
	} else {
		fin.DiffIdentity, fin.ChangeIdentity = &id, &own
	}
	pushed, err := r.pushStep(ctx, run, taskID, branch, meta)
	fin.Pushed = &pushed
	if err != nil {
		return err.Error()
	}
	return r.pullRequestProblem(ctx, meta.RepositoryURL, result)
}

// pullRequestProblem checks a non-blocked result's pull request and uses
// the project address in the frame sent to the server after a rename.
func (r *Runner) pullRequestProblem(ctx context.Context, repositoryURL string, result *string) string {
	if result == nil || r.o.Checker == nil {
		return ""
	}
	var head struct {
		Outcome        string `json:"outcome"`
		PullRequestURL string `json:"pull_request_url"`
	}
	if json.Unmarshal([]byte(*result), &head) != nil || head.Outcome == "blocked" || head.PullRequestURL == "" {
		return ""
	}
	titleCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	const invalid = "the pull request of the result does not count: "
	pr, err := r.o.Checker.ResolvePullRequest(titleCtx, head.PullRequestURL, repositoryURL)
	if err != nil {
		return invalid + err.Error()
	}
	title, err := r.o.Checker.PullRequestTitle(titleCtx, pr)
	if err != nil {
		return fmt.Sprintf("the pull request title could not be read: %v", err)
	}
	if problem := checks.TitleProblem(title); problem != "" {
		return "the pull request title breaks the rule: " + problem
	}
	if !strings.EqualFold(pr.URL(), head.PullRequestURL) {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(*result), &fields); err != nil {
			return invalid + err.Error()
		}
		address, err := json.Marshal(pr.URL())
		if err != nil {
			return invalid + err.Error()
		}
		fields["pull_request_url"] = address
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(fields); err != nil {
			return invalid + err.Error()
		}
		*result = strings.TrimSuffix(buf.String(), "\n")
	}
	return ""
}

// maxTempDirLen is the longest temporary folder that leaves room for a unix socket below it: a
// test database of this repository adds 44 bytes and allows 103.
const maxTempDirLen = 59

func (r *Runner) warnLongTempDir() {
	if runtime.GOOS == "windows" || r.sandbox.Boxed() {
		return // Windows starts no agent, and a box shows the folder under a short path
	}
	if dir, err := r.o.Workspace.TempDir(uuid.Nil); err == nil && len(dir) > maxTempDirLen {
		r.log.Warn("the temporary folders of the runs have long paths, programs may fail to make a socket there: use a shorter work directory",
			"path_bytes", len(dir), "limit_bytes", maxTempDirLen)
	}
}

// liveRuns are the runs that have no final frame yet.
func (r *Runner) liveRuns() []uuid.UUID {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []uuid.UUID
	for id, run := range r.runs {
		select {
		case <-run.wait():
		default:
			ids = append(ids, id)
		}
	}
	return ids
}

// sweepTemp removes the temporary folders that runs left behind.
func (r *Runner) sweepTemp() {
	if err := r.o.Workspace.SweepTempDirs(r.liveRuns); err != nil {
		r.log.Warn("remove the temporary folders left behind", "error", err)
	}
}

// removeTemp removes the temporary folder of a run. A failure never changes the result of the run.
func (r *Runner) removeTemp(run *run) {
	if err := r.o.Workspace.RemoveTempDir(run.id); err != nil {
		run.log.Warn("remove the temporary folder of the run", "error", err)
	}
}

// agentEnv is the environment of the agent: of the one of the runner only the
// variables allow names, plus the two files of the run, the marker of the run
// (endLeftovers finds the processes of the run by it), its temporary folder, a
// terminal type and the switches that keep agy and Claude Code from updating themselves. A run with a
// read token also gets the server URL and the token. Values of the same names in
// the environment of the runner never reach the agent.
//
// With telemetry, the variables of the adapter come last and the telemetry
// variables the runner inherited are removed first, so the agent exports to
// the runner and nowhere else.
func agentEnv(base []string, allow envAllow, prep workspace.Prepared, serverURL, readToken string, runID uuid.UUID, telemetry ...string) []string {
	var kept []string
	for _, kv := range base {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || !allow.allows(name) {
			continue
		}
		// The runner sets these switches below even when the host allows them.
		switch name {
		case agent.EnvAgyNoUpdate, agent.EnvClaudeNoUpdate, checks.PlaywrightSkipBrowserGC:
			continue
		}
		if prep.TempDir != "" && (strings.HasPrefix(kv, envTempDir+"=") || strings.HasPrefix(kv, envClaudeTempDir+"=")) {
			continue
		}
		if len(telemetry) > 0 && isTelemetryVar(kv) {
			continue
		}
		kept = append(kept, kv)
	}
	if prep.EnvFileVar != "" {
		kept = slices.DeleteFunc(kept, func(kv string) bool { return strings.HasPrefix(kv, prep.EnvFileVar+"=") })
	}
	extra := []string{
		"TERM=xterm-256color",
		agent.EnvBriefFile + "=" + prep.BriefFile,
		agent.EnvResultFile + "=" + prep.ResultFile,
		agent.EnvRunMarker + "=" + runID.String(),
		// The command windkraft of the run never reads a context of the host.
		agent.EnvNoConfig + "=1",
		// For every agent type: a session of any agent may start agy or Claude Code.
		agent.EnvAgyNoUpdate + "=" + agent.AgyNoUpdateValue,
		agent.EnvClaudeNoUpdate + "=" + agent.ClaudeNoUpdateValue,
		checks.PlaywrightBrowserEnv,
	}
	if prep.TempDir != "" {
		extra = append(extra, envTempDir+"="+prep.TempDir, envClaudeTempDir+"="+prep.TempDir)
	}
	if readToken != "" {
		extra = append(extra, agent.EnvServerURL+"="+serverURL, agent.EnvServer+"="+serverURL, agent.EnvToken+"="+readToken)
	}
	if prep.EnvFileVar != "" {
		extra = append(extra, prep.EnvFileVar+"="+prep.EnvFile)
	}
	if prep.ReadonlyDir != "" {
		extra = append(extra, agent.EnvReadonlyDir+"="+prep.ReadonlyDir)
	}
	return config.ChildEnv(kept, append(extra, telemetry...)...)
}

// isTelemetryVar tells whether an environment entry configures the telemetry of the agent.
func isTelemetryVar(kv string) bool {
	for _, p := range agent.EnvTelemetryPrefixes {
		if strings.HasPrefix(kv, p) {
			return true
		}
	}
	return false
}

// reportCommitSecrets tells the server about the logins a refused push found. A
// commit that only matches a pattern says nothing: the agent repairs it.
func reportCommitSecrets(u *run, err error) {
	var refused *workspace.SecretError
	if !errors.As(err, &refused) {
		return
	}
	for _, f := range refused.Findings {
		if f.Match.Source != secrets.Pattern {
			u.caught(wire.PlaceCommit, []secrets.Match{f.Match})
		}
	}
}

func openCodeOutput(env []string, chars int) ([]string, error) {
	const key = "OPENCODE_CONFIG_CONTENT"
	config := map[string]json.RawMessage{}
	if raw := lookupEnv(env)(key); raw != "" && (json.Unmarshal([]byte(raw), &config) != nil || config == nil) {
		return nil, errors.New("invalid OpenCode configuration")
	}
	output := map[string]json.RawMessage{}
	if raw := config["tool_output"]; raw != nil && (json.Unmarshal(raw, &output) != nil || output == nil) {
		return nil, errors.New("invalid OpenCode tool output configuration")
	}
	output["max_bytes"] = json.RawMessage(fmt.Sprint(chars))
	config["tool_output"], _ = json.Marshal(output)
	data, err := json.Marshal(config)
	if err != nil {
		return nil, fmt.Errorf("encode OpenCode configuration: %w", err)
	}
	return append(slices.DeleteFunc(env, func(v string) bool { return strings.HasPrefix(v, key+"=") }), key+"="+string(data)), nil
}
