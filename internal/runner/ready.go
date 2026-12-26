// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// DefaultReadyInterval is how often a runner that is not ready checks its host.
const DefaultReadyInterval = time.Minute

// readyCheckTimeout limits one check.
const readyCheckTimeout = 10 * time.Minute

// readiness is the state "not ready" of a runner and what its check repeats.
type readiness struct {
	// mu is also held while the refused and the ready frame are sent, so their
	// order on the wire is the order of the changes of the state: a refused
	// frame never follows the ready frame of a check that did not know it.
	mu    sync.Mutex
	cause gen.RunnerNotReadyCause // "" while the runner is ready
	// reason is the text of the error.
	reason string
	// repositories are those that failed, true when the push failed.
	repositories map[string]bool
	// agents are the agent types whose preflight refused a run.
	agents map[gen.AgentType]bool
	// version counts the failures, so a check never clears one it did not see.
	version int
	// wake asks for a check now.
	wake chan struct{}
}

func newReadiness() *readiness {
	return &readiness{repositories: map[string]bool{}, agents: map[gen.AgentType]bool{}, wake: make(chan struct{}, 1)}
}

// failure is why a run cannot be prepared on this host.
type failure struct {
	cause      gen.RunnerNotReadyCause
	repository string
	push       bool
	// agent is the agent type whose host preflight failed.
	agent gen.AgentType
	// check says that the check of the repository failed.
	check bool
}

// addLocked puts the runner into the state. The caller holds n.mu.
func (n *readiness) addLocked(f failure, reason string) {
	if n.cause == "" {
		n.cause, n.reason = f.cause, reason
	}
	if f.repository != "" {
		n.repositories[f.repository] = n.repositories[f.repository] || f.push
	}
	if f.agent != "" {
		n.agents[f.agent] = true
	}
	n.version++
}

// adopt takes over the state the server holds. It runs before the connection
// takes frames, so no check can end the state while the welcome is applied.
func (r *Runner) adopt(check *wire.NotReadyCheck) {
	n := r.ready
	n.mu.Lock()
	defer n.mu.Unlock()
	if check != nil {
		f := failure{cause: gen.Preflight}
		if wire.ValidRepositoryAddress(check.RepositoryURL) {
			f.repository, f.push = check.RepositoryURL, check.Push
		}
		n.addLocked(f, "the check of the runner did not pass yet")
	}
}

// wakeCheck asks a runner that is not ready to check now.
func (r *Runner) wakeCheck() {
	n := r.ready
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.cause == "" {
		return
	}
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

// refuseIfNotReady refuses a start while the runner is not ready and reports
// whether it did.
func (r *Runner) refuseIfNotReady(runID uuid.UUID) bool {
	n := r.ready
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.cause == "" {
		return false
	}
	r.log.Warn("refused a start, the runner is not ready", "run_id", runID, "cause", n.cause)
	r.emit(wire.Refused{Type: wire.TypeRefused, RunID: runID, Reason: n.reason, Host: &wire.HostFailure{Cause: n.cause}}, uuid.Nil)
	return true
}

// readyLoop checks the host of a runner that is not ready until the check
// passes: at once after a connect and then every interval.
func (r *Runner) readyLoop(ctx context.Context) {
	ticker := time.NewTicker(r.o.ReadyInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-r.ready.wake:
		}
		r.checkReady(ctx)
	}
}

// checkReady runs one check of a runner that is not ready.
func (r *Runner) checkReady(ctx context.Context) {
	n := r.ready
	n.mu.Lock()
	cause, version := n.cause, n.version
	repositories, agents := maps.Clone(n.repositories), maps.Clone(n.agents)
	n.mu.Unlock()
	if cause == "" {
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, readyCheckTimeout)
	defer cancel()
	problem := r.hostProblem(checkCtx, repositories, agents)
	if ctx.Err() != nil {
		return
	}
	passed := problem == ""
	if passed {
		n.mu.Lock()
		// The state ends only when the server hears it. A ready frame never
		// waits for a connection: the welcome of the next one could say "not
		// ready" again after the server had started runs for it. The check
		// after that connect sends it.
		if n.version == version && r.sendNow(wire.Ready{Type: wire.TypeReady}) {
			n.cause, n.reason = "", ""
			clear(n.repositories)
			clear(n.agents)
			r.log.Info("the runner is ready again")
		} else {
			passed = false
		}
		n.mu.Unlock()
	} else {
		r.log.Info("the runner is not ready yet", "cause", cause, "problem", problem)
	}
	if r.o.ReadyChecked != nil {
		r.o.ReadyChecked(passed)
	}
}

// hostProblem returns the first error of the host the check finds, or "". A git
// call without an answer counts as one: it shows nothing. Every other error
// that is not one of the host counts as passed: a deleted repository must not
// keep the runner out for good.
func (r *Runner) hostProblem(ctx context.Context, repositories map[string]bool, failed map[gen.AgentType]bool) string {
	if problem := r.diskProblem(); problem != "" {
		return problem
	}
	if err := r.o.Workspace.CheckWrite(); err != nil {
		return err.Error()
	}
	if problem := r.preflightProblem(ctx, failed); problem != "" {
		return problem
	}
	for _, url := range slices.Sorted(maps.Keys(repositories)) {
		if err := r.o.Workspace.ReadBranches(ctx, url); notPassed(err) {
			return err.Error()
		}
		if !repositories[url] {
			continue
		}
		if err := r.o.Workspace.CheckPush(ctx, url); notPassed(err) {
			return err.Error()
		}
	}
	return ""
}

// notPassed reports whether a git call of the check did not pass.
func notPassed(err error) bool {
	return workspace.HostCause(err) != "" || workspace.NoAnswer(err)
}

// preflightProblem runs the host preflight for every agent program the host
// has and for every one whose run it refused.
func (r *Runner) preflightProblem(ctx context.Context, failed map[gen.AgentType]bool) string {
	var adapters []agent.Adapter
	for _, a := range r.o.Adapters {
		if failed[a.Type()] || a.Probe() == nil {
			adapters = append(adapters, a)
		}
	}
	dir, err := os.MkdirTemp(r.o.Workspace.Root(), "ready-check-*")
	if err != nil {
		return err.Error()
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := r.sandbox.Probe(ctx); err != nil {
		return err.Error()
	}
	for _, a := range adapters {
		if problems := r.probeBox(ctx, a); len(problems) > 0 {
			return problems[0]
		}
		if r.o.HostPreflight == nil {
			continue
		}
		if found := r.o.HostPreflight(ctx, a, dir); len(found.Problems) > 0 {
			return found.Problems[0]
		}
	}
	return ""
}
