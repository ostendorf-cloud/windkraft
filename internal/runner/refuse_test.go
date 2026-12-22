// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestFailingPreflightRefusesTheRun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		option rigOption
		// repository is true when the check runs after the workspace is prepared.
		repository bool
		want       string
	}{
		{
			name: "host",
			option: func(o *runner.Options) {
				o.HostPreflight = func(context.Context, agent.Adapter, string) host.Result {
					return host.Result{Problems: []string{"the required plugin skills@market is not loaded", "git cannot sign a commit"}}
				}
			},
			want: "the required plugin skills@market is not loaded; git cannot sign a commit",
		},
		{
			name: "repository",
			option: func(o *runner.Options) {
				o.RepositoryPreflight = func(context.Context, string, uuid.UUID) host.RepositoryResult {
					return host.RepositoryResult{Problems: []string{"mise install failed in the repository"}}
				}
			},
			repository: true,
			want:       "mise install failed in the repository",
		},
		{
			name: "reason is clipped",
			option: func(o *runner.Options) {
				o.HostPreflight = func(context.Context, agent.Adapter, string) host.Result {
					return host.Result{Problems: []string{strings.Repeat("x", 5000)}}
				}
			},
			want: strings.Repeat("x", wire.MaxRefusedReason),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newRig(t, tt.option)
			start := newStart("mode=ok\n")
			g.start()
			g.srv.send(start)
			g.srv.waitFor("a refused frame", func() bool { return len(g.srv.refused[start.RunID]) == 1 })

			g.srv.mu.Lock()
			got := g.srv.refused[start.RunID][0]
			started, finished := g.srv.started[start.RunID], len(g.srv.finished[start.RunID])
			g.srv.mu.Unlock()
			if got.Reason != tt.want || got.Type != wire.TypeRefused {
				t.Errorf("refused frame = %+v, want reason %q", got, tt.want)
			}
			if started != 0 || finished != 0 {
				t.Errorf("started %d, finished %d frames: a refused run sends neither", started, finished)
			}
			if out := g.srv.output(start.RunID); out != "" {
				t.Errorf("the agent ran: %q", out)
			}
			// The run directory is gone, so a restart does not report the run.
			if _, err := os.Stat(mustRunDir(t, g, start)); !os.IsNotExist(err) {
				t.Errorf("the run directory of a refused run stays: %v", err)
			}
		})
	}
}

func TestPassingPreflightStartsTheRun(t *testing.T) {
	t.Parallel()
	var hostChecks, repository atomic.Int32
	g := newRig(t, func(o *runner.Options) {
		o.HostPreflight = func(context.Context, agent.Adapter, string) host.Result { hostChecks.Add(1); return host.Result{} }
		o.RepositoryPreflight = func(_ context.Context, worktree string, _ uuid.UUID) host.RepositoryResult {
			repository.Add(1)
			if _, err := os.Stat(worktree); err != nil {
				return host.RepositoryResult{Problems: []string{"the worktree is missing"}}
			}
			return host.RepositoryResult{}
		}
	})
	start, fin := runOne(t, g, "mode=ok\n")
	g.srv.waitFor("started", func() bool { return g.srv.started[start.RunID] == 1 })
	if fin.Error != nil || hostChecks.Load() != 1 || repository.Load() != 1 {
		t.Fatalf("error %v, host checks %d, repository checks %d", fin.Error, hostChecks.Load(), repository.Load())
	}
	if len(g.srv.refused[start.RunID]) != 0 {
		t.Fatal("a passing run was refused")
	}
}

func TestStopDuringThePreflightEndsTheRunAsStopped(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		option func(entered chan<- struct{}) rigOption
	}{
		{"host", func(entered chan<- struct{}) rigOption {
			return func(o *runner.Options) {
				o.HostPreflight = func(ctx context.Context, _ agent.Adapter, _ string) host.Result {
					close(entered)
					<-ctx.Done() // a long check ends with the stop
					return host.Result{}
				}
			}
		}},
		{"repository", func(entered chan<- struct{}) rigOption {
			return func(o *runner.Options) {
				o.RepositoryPreflight = func(ctx context.Context, _ string, _ uuid.UUID) host.RepositoryResult {
					close(entered)
					<-ctx.Done()
					return host.RepositoryResult{} // a check that passed late must not start the agent
				}
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entered := make(chan struct{})
			g := newRig(t, tt.option(entered))
			start := newStart("mode=ok\n")
			g.start()
			g.srv.send(start)
			select {
			case <-entered:
			case <-time.After(20 * time.Second):
				t.Fatal("the preflight did not start")
			}
			g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: start.RunID})
			fin := g.srv.waitFinished(start.RunID, 1)
			if !fin.Stopped {
				t.Errorf("finished = %+v, want stopped", fin)
			}
			g.srv.mu.Lock()
			started, refused := g.srv.started[start.RunID], len(g.srv.refused[start.RunID])
			g.srv.mu.Unlock()
			if started != 0 || refused != 0 || g.srv.output(start.RunID) != "" {
				t.Errorf("started %d, refused %d, output %q: a stopped run starts no agent and is not refused", started, refused, g.srv.output(start.RunID))
			}
		})
	}
}
