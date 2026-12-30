// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// DefaultConfirmTimeout is how long the runner waits for the answer of the
// server before it pushes or merges.
const DefaultConfirmTimeout = 30 * time.Second

// errNotConfirmed is the error of a run whose push the server did not confirm.
var errNotConfirmed = errors.New("the server did not confirm that this runner is still responsible; the branch was not pushed")

// errMergeNotConfirmed is the error of a merge the server did not confirm.
var errMergeNotConfirmed = errors.New("the server did not confirm that this runner is still responsible")

const metaName = "run.json"

// runMeta is what the runner keeps of a start frame in the directory of the
// run, so a restarted runner can still push the branch of a run it finds
// finished. It holds no brief and no token.
type runMeta struct {
	PrepareRebase       bool          `json:"prepare_rebase,omitempty"`
	StoppedByTokenLimit bool          `json:"stopped_by_token_limit,omitempty"`
	WarningTokensUsed   int64         `json:"warning_tokens_used,omitempty"`
	PushState           *pushState    `json:"push_state"`
	Lease               int64         `json:"lease"`
	Push                bool          `json:"push"`
	PushRule            wire.PushRule `json:"push_rule"`
	DefaultBranch       string        `json:"default_branch"`
	// StartHead is the commit of the branch when the run started.
	StartHead string `json:"start_head,omitempty"`
	// RepositoryURL is the repository a pull request of the result must be in.
	RepositoryURL string `json:"repository_url,omitempty"`
	// The rest is known when the agent ended: the push hides that the tip moved,
	// and only the process that ran the agent saw the timeout and the stop.
	TimedOut    bool `json:"timed_out,omitempty"`
	Stopped     bool `json:"stopped,omitempty"`
	BranchMoved bool `json:"branch_moved,omitempty"`
	// What the server is told about the start of the agent. They are written
	// under the mutex of the run, because the end of a run can read them from
	// another goroutine. A nil list of plugins is unknown, an empty one is none.
	BriefBytes *int64           `json:"brief_bytes,omitempty"`
	Reading    *wire.Reading    `json:"reading,omitempty"`
	Plugins    []wire.RunPlugin `json:"plugins"`
	// SkillsCollected tells that the agent reports the skills it uses.
	SkillsCollected bool `json:"skills_collected,omitempty"`
}

// readRunMeta reads what a run kept. There is none when an older runner kept
// none, and when a restart came before it was written.
func readRunMeta(log *slog.Logger, dir string) (runMeta, bool) {
	data, err := os.ReadFile(filepath.Join(dir, metaName)) //nolint:gosec // the path comes from the work directory
	var m runMeta
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warn("read the settings of the run", "error", err)
		}
		return runMeta{}, false
	}
	return m, true
}

func writeRunMeta(dir string, m runMeta) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return workspace.WriteFileAtomic(filepath.Join(dir, metaName), data)
}

// confirm asks the server whether this runner is still responsible for a task
// and returns nil only when the server says yes. It waits at most
// Options.ConfirmTimeout, a connection that is not there yet included. The
// frame goes out on the live connection only: an answer that comes after a
// reconnect would be too late to act on.
func (r *Runner) confirm(ctx context.Context, taskID uuid.UUID, lease int64, effect string, request wire.Confirm) error {
	id := uuid.New()
	answer := make(chan wire.Confirmed, 1)
	r.mu.Lock()
	r.confirms[id] = answer
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.confirms, id)
		r.mu.Unlock()
	}()
	request.Type, request.ConfirmID, request.TaskID, request.Lease, request.Effect = wire.TypeConfirm, id, taskID, lease, effect
	frame, err := wire.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode the confirm frame: %w", err)
	}
	timer := time.NewTimer(r.o.ConfirmTimeout)
	defer timer.Stop()

	for sent := false; !sent; {
		r.mu.Lock()
		s := r.cur
		r.mu.Unlock()
		if s != nil {
			// The write belongs to the connection, not to the run: it ends with the connection.
			wctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
			err := s.conn.Write(wctx, websocket.MessageText, frame) //nolint:contextcheck // the context of the session
			cancel()
			sent = err == nil
		}
		if sent {
			break
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-timer.C:
			r.log.Warn("no connection to ask the server for a confirmation", "task_id", taskID, "effect", effect)
			return errNotConfirmed
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case a := <-answer:
		if a.OK {
			return nil
		}
		r.log.Warn("the server did not confirm", "task_id", taskID, "effect", effect, "reason", a.Reason)
		return errNotConfirmed
	case <-timer.C:
		r.log.Warn("the server did not answer the confirm frame in time", "task_id", taskID, "effect", effect)
		return errNotConfirmed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// confirmMerge confirms a change of a merge check: the push of a rebase or the merge.
func (r *Runner) confirmMerge(ctx context.Context, taskID uuid.UUID, lease int64) error {
	if err := r.confirm(ctx, taskID, lease, wire.EffectMerge, wire.Confirm{}); err != nil {
		return errMergeNotConfirmed
	}
	return nil
}

func (r *Runner) handleConfirmed(f *wire.Confirmed) {
	r.mu.Lock()
	ch := r.confirms[f.ConfirmID]
	r.mu.Unlock()
	if ch == nil {
		return // The runner gave up: the answer is too late.
	}
	select {
	case ch <- *f:
	default:
	}
}

// pushStep pushes the branch of a finished step, when the step may push, the
// push rule of the project allows it and the server confirms that this runner
// is still responsible. It reports whether the branch is on the remote.
func (r *Runner) pushStep(ctx context.Context, u *run, taskID uuid.UUID, branch string, m runMeta) (bool, error) {
	ws := r.o.Workspace
	if m.PrepareRebase {
		return false, nil
	}
	if !m.Push {
		if m.StartHead == "" {
			return false, nil
		}
		n, err := ws.NewCommits(ctx, taskID, branch, m.DefaultBranch, m.StartHead)
		if err != nil {
			return false, fmt.Errorf("look for commits of the step: %w", err)
		}
		if n > 0 {
			return false, errors.New("the step may not push, but it left commits")
		}
		return false, nil
	}
	if m.PushRule.Active() {
		violations, err := ws.CheckPushRule(ctx, taskID, branch, m.DefaultBranch, m.PushRule)
		if err != nil {
			return false, fmt.Errorf("check the push rule of the project: %w", err)
		}
		if len(violations) > 0 {
			return false, fmt.Errorf("the push rule of the project is not met, the branch was not pushed: %s", strings.Join(violations, "; "))
		}
	}
	pushCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	pushed, err := ws.Push(pushCtx, taskID, branch, m.DefaultBranch, u.secretSet(), func(ctx context.Context, tip, seen string) error {
		return r.authorizePush(ctx, u, branch, tip, seen)
	})
	if errors.Is(err, errNotConfirmed) {
		return false, err
	}
	if err != nil {
		reportCommitSecrets(u, err)
		return false, fmt.Errorf("push the branch %s: %w", branch, err)
	}
	return pushed, nil
}

// pushState survives a restart. Only the fetched tip and verified updates
// can become the expected old value of a replacement.
type pushState struct {
	Expected string
	Attempts []string
	Verified string
}

func (r *Runner) authorizePush(ctx context.Context, u *run, branch, tip, old string) error {
	actual, err := r.o.Workspace.OriginTip(ctx, u.taskID, branch)
	if err != nil {
		return err
	}
	state := *u.meta.PushState
	if n := len(state.Attempts); n > 0 {
		if actual == state.Attempts[n-1] {
			state.Attempts = nil
			state.Expected, state.Verified = actual, actual
		} else if actual != state.Expected {
			return errors.New("the previous push is unresolved")
		}
	}
	if actual != old || actual != state.Expected || actual == tip {
		return errors.New("the task branch changed on origin before the push")
	}
	// The server may record the attempt even if its answer never arrives.
	state.Attempts = append(state.Attempts, tip)
	u.mu.Lock()
	u.meta.PushState = &state
	err = writeRunMeta(u.dir, u.meta)
	u.mu.Unlock()
	if err != nil {
		return fmt.Errorf("save the push attempt: %w", err)
	}
	return r.confirm(ctx, u.taskID, u.lease, wire.EffectPush, wire.Confirm{RunID: &u.id, Branch: branch, Commit: tip})
}

// settlePush runs after the agent and its Git processes have exited.
func (r *Runner) settlePush(ctx context.Context, u *run, branch string, fin *wire.Finished) {
	state := u.meta.PushState
	if state == nil || branch == "" || (len(state.Attempts) == 0 && state.Verified == "") {
		return
	}
	actual, err := r.o.Workspace.OriginTip(ctx, u.taskID, branch)
	if err != nil {
		return
	}
	switch {
	case len(state.Attempts) > 0 && actual == state.Attempts[len(state.Attempts)-1]:
		fin.VerifiedPush = actual
	case actual == state.Expected:
		fin.FailedPushes = state.Attempts
		fin.VerifiedPush = state.Verified
	}
	if fin.VerifiedPush != "" {
		fin.Pushed = new(true)
		fin.PushedCommit = &fin.VerifiedPush
	}
}
