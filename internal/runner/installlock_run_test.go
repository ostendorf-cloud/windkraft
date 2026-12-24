// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// fakeMise answers the calls of the repository check. `mise install` fails when
// two calls overlap, as parallel installs into one mise data folder do.
type fakeMise struct {
	installing atomic.Int32
	overlaps   atomic.Int32
}

func (m *fakeMise) exec(_ context.Context, name string, args ...string) (checks.Output, error) {
	if name != "mise" || len(args) == 0 || args[len(args)-1] != "install" {
		return checks.Output{}, nil
	}
	defer m.installing.Add(-1)
	if m.installing.Add(1) > 1 {
		m.overlaps.Add(1)
		return checks.Output{ExitCode: 1, Stderr: "mise ERROR `go` not found\n"}, nil
	}
	time.Sleep(50 * time.Millisecond) // long enough for another run to arrive
	if m.installing.Load() > 1 {
		return checks.Output{ExitCode: 1, Stderr: "mise ERROR `go` not found\n"}, nil
	}
	return checks.Output{}, nil
}

// onBranch gives a run a task branch of its own: the runs share the repository.
func onBranch(n int) startOption {
	return func(s *wire.Start) {
		s.TaskNumber = int64(100 + n)
		s.Branch = fmt.Sprintf("windkraft/%d", 100+n)
	}
}

// withMise runs the real check of a repository that has a mise.toml.
func withMise(mise checks.Exec, enter func()) rigOption {
	return func(o *runner.Options) {
		o.RepositoryPreflight = func(ctx context.Context, in host.Checkout) host.RepositoryResult {
			if err := os.WriteFile(filepath.Join(in.Worktree, "mise.toml"), nil, 0o600); err != nil {
				return host.RepositoryResult{Problems: []string{err.Error()}}
			}
			if enter != nil {
				enter()
			}
			return host.RepositoryPreflight(ctx, mise, mise, in)
		}
	}
}

func TestRunsOfOneRepositoryDoNotInstallAtOnce(t *testing.T) {
	t.Parallel()
	const runs = 6
	mise := &fakeMise{}
	// The checks start together, so their installs would overlap without the lock.
	var arrived sync.WaitGroup
	arrived.Add(runs)
	g := newRig(t, withMise(mise.exec, func() { arrived.Done(); arrived.Wait() }))
	g.start()
	starts := make([]wire.Start, runs)
	for i := range starts {
		starts[i] = newStart("mode=ok\n", onBranch(i))
		g.srv.send(starts[i])
	}
	g.srv.waitFor("every run to start or be refused", func() bool {
		n := 0
		for _, s := range starts {
			n += g.srv.started[s.RunID] + len(g.srv.refused[s.RunID])
		}
		return n == runs
	})
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	for _, s := range starts {
		if got := g.srv.refused[s.RunID]; len(got) != 0 {
			t.Errorf("refused: %s", got[0].Reason)
		}
	}
	if n := mise.overlaps.Load(); n != 0 {
		t.Errorf("%d calls of mise install overlapped", n)
	}
}

func TestAStopWhileARunWaitsForTheInstallLockEndsItAsStopped(t *testing.T) {
	t.Parallel()
	release, installing := make(chan struct{}), make(chan struct{}, 3)
	var checking atomic.Int32
	mise := func(ctx context.Context, name string, args ...string) (checks.Output, error) {
		if name == "mise" && args[len(args)-1] == "install" {
			installing <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return checks.Output{}, ctx.Err()
			}
		}
		return checks.Output{}, nil
	}
	g := newRig(t, withMise(mise, func() { checking.Add(1) }))
	g.start()
	first, waiting, next := newStart("mode=ok\n", onBranch(1)), newStart("mode=ok\n", onBranch(2)), newStart("mode=ok\n", onBranch(3))
	g.srv.send(first)
	<-installing
	g.srv.send(waiting)
	for deadline := time.Now().Add(20 * time.Second); checking.Load() < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the second check did not start")
		}
	}
	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: waiting.RunID})
	if fin := g.srv.waitFinished(waiting.RunID, 1); !fin.Stopped {
		t.Errorf("finished = %+v, want stopped", fin)
	}
	g.srv.send(next)
	close(release)
	g.srv.waitFor("both other runs to start", func() bool { return g.srv.started[first.RunID] == 1 && g.srv.started[next.RunID] == 1 })
}

func TestARefusedFrameSaysThatTheRepositoryFailed(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		option rigOption
		want   bool
	}{
		{"the check of the repository", func(o *runner.Options) {
			o.RepositoryPreflight = func(context.Context, host.Checkout) host.RepositoryResult {
				return host.RepositoryResult{Problems: []string{"mise install failed"}}
			}
		}, true},
		{"the check of the repository with an error of the host", func(o *runner.Options) {
			o.RepositoryPreflight = func(context.Context, host.Checkout) host.RepositoryResult {
				return host.RepositoryResult{Problems: []string{"git cannot push"}, Cause: "network"}
			}
		}, false},
		{"the check of the host", func(o *runner.Options) {
			o.HostPreflight = func(context.Context, agent.Adapter, string) host.Result {
				return host.Result{AgentOnly: []string{"codex-code-mode-host is missing"}}
			}
		}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newRig(t, tt.option)
			start := newStart("mode=ok\n")
			g.start()
			g.srv.send(start)
			if got := g.refusal(start).Repository; got != tt.want {
				t.Errorf("repository = %v, want %v", got, tt.want)
			}
		})
	}
}
