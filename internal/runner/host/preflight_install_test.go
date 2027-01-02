// SPDX-License-Identifier: Elastic-2.0

package host_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
)

// installAnswer is one answer of `mise install`.
type installAnswer struct {
	out checks.Output
	err error
}

func TestMiseInstallIsRepeatedOnceUnderTheLock(t *testing.T) {
	t.Parallel()
	ok := installAnswer{}
	broken := installAnswer{out: checks.Output{ExitCode: 1, Stderr: "mise ERROR `go` not found\n"}}
	offline := installAnswer{out: checks.Output{ExitCode: 1, Stderr: "curl: (6) Could not resolve host: example.com\n"}}
	timeout := installAnswer{err: errors.New("mise did not end in time")}
	tests := []struct {
		name    string
		answers []installAnswer
		calls   int
		problem bool
		cause   gen.RunnerNotReadyCause
		retried bool
	}{
		{name: "passes", answers: []installAnswer{ok}, calls: 1},
		{name: "fails once and passes on the second try", answers: []installAnswer{broken, ok}, calls: 2, retried: true},
		{name: "fails twice", answers: []installAnswer{broken, broken}, calls: 2, problem: true, retried: true},
		{name: "an error is not repeated", answers: []installAnswer{timeout}, calls: 1, problem: true},
		{name: "an error of the host that passes later gives no cause", answers: []installAnswer{offline, ok}, calls: 2, retried: true},
		{name: "the second answer gives the cause", answers: []installAnswer{broken, offline}, calls: 2, problem: true, cause: gen.Network, retried: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree := miseWorktree(t)
			locked, listed, calls := false, false, 0
			install := func(_ context.Context, _ string, args ...string) (checks.Output, error) {
				if !locked {
					t.Errorf("mise %q runs without the lock", args)
				}
				if slices.Contains(args, "ls") {
					listed = true
					return checks.Output{Stdout: "{}"}, nil
				}
				calls++
				if calls > len(tt.answers) {
					t.Fatalf("call %d of mise install", calls)
				}
				return tt.answers[calls-1].out, tt.answers[calls-1].err
			}
			run := func(_ context.Context, name string, _ ...string) (checks.Output, error) {
				if name == "git" && locked {
					t.Error("the lock is held during the push")
				}
				return checks.Output{}, nil
			}
			result := host.RepositoryPreflight(t.Context(), run, install, host.Checkout{
				Worktree: worktree, Mirror: worktree, Ref: "HEAD", RunID: "run1",
				LockInstall: func(context.Context) (func(), error) {
					locked = true
					return func() { locked = false }, nil
				},
			})
			if calls != tt.calls {
				t.Errorf("%d calls of mise install, want %d", calls, tt.calls)
			}
			if listed == tt.problem {
				t.Errorf("the tools are checked: %v, want it only after a mise install that worked", listed)
			}
			if locked {
				t.Error("the lock is not released")
			}
			if got := len(result.Problems); (got == 1) != tt.problem || got > 1 {
				t.Errorf("problems = %q, want a problem: %v", result.Problems, tt.problem)
			}
			if result.Cause != tt.cause {
				t.Errorf("cause = %q, want %q", result.Cause, tt.cause)
			}
			if (result.Retried != "") != tt.retried {
				t.Errorf("retried = %q, want a retry: %v", result.Retried, tt.retried)
			}
		})
	}
}

func TestWaitingForAnotherMiseInstallCanEnd(t *testing.T) {
	t.Parallel()
	worktree := miseWorktree(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := host.RepositoryPreflight(ctx,
		func(context.Context, string, ...string) (checks.Output, error) { return checks.Output{}, nil },
		func(context.Context, string, ...string) (checks.Output, error) {
			t.Error("mise install runs without the lock")
			return checks.Output{}, nil
		},
		host.Checkout{
			Worktree: worktree, Mirror: worktree, Ref: "HEAD", RunID: "run1",
			LockInstall: func(ctx context.Context) (func(), error) {
				cancel()
				<-ctx.Done()
				return nil, ctx.Err()
			},
		})
	if len(result.Problems) != 1 || !strings.Contains(result.Problems[0], "waited for another mise install") {
		t.Errorf("problems = %q, want one that says it waited", result.Problems)
	}
}

func miseWorktree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}
