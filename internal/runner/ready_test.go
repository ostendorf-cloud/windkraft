// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// gitHost is a Git host that asks for a login, or fails in another way.
type gitHost struct {
	srv    *httptest.Server
	status atomic.Int32
}

// breakRepository points the address of one repository at a server that
// answers with status, and returns the repair.
func breakRepository(t *testing.T, address string, status int) (repair func()) {
	t.Helper()
	h := &gitHost{}
	h.status.Store(int32(status)) //nolint:gosec // an HTTP status
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if h.status.Load() == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		}
		w.WriteHeader(int(h.status.Load()))
	}))
	t.Cleanup(h.srv.Close)
	config := os.Getenv("GIT_CONFIG_GLOBAL")
	original, err := os.ReadFile(config) //nolint:gosec // the configuration of the test
	if err != nil {
		t.Fatal(err)
	}
	// git takes the longest prefix, so this rule wins over the one of GitRemote.
	broken := string(original) + "\n[url \"" + h.srv.URL + "/\"]\n\tinsteadOf = " + address + "\n"
	write := func(content string) {
		// A rename, so git never reads half a file.
		if err := workspace.WriteFileAtomic(config, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	write(broken)
	return func() { write(string(original)) }
}

// checked collects the results of the checks of a runner that is not ready.
func checked(results chan bool) rigOption {
	return func(o *runner.Options) {
		o.ReadyInterval = 50 * time.Millisecond
		o.ReadyChecked = func(passed bool) {
			select {
			case results <- passed:
			default:
			}
		}
	}
}

func (g *rig) refusal(start wire.Start) wire.Refused {
	g.t.Helper()
	g.srv.waitFor("a refused frame", func() bool { return len(g.srv.refused[start.RunID]) == 1 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if n := len(g.srv.finished[start.RunID]); n != 0 {
		g.t.Errorf("%d finished frames of a refused run", n)
	}
	return g.srv.refused[start.RunID][0]
}

func awaitResult(t *testing.T, results chan bool, want bool) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		select {
		case got := <-results:
			if got == want {
				return
			}
			if got {
				t.Fatal("the check passed although the host is still broken")
			}
		case <-deadline:
			t.Fatalf("no check with the result %t", want)
		}
	}
}

func TestAHostErrorRefusesTheRunAndTheRunnerIsReadyAfterTheRepair(t *testing.T) {
	const (
		shop   = "https://github.com/example/shop"
		skills = "https://github.com/example/skills"
	)
	for _, tt := range []struct{ name, broken string }{{"the repository", shop}, {"the skills repository", skills}} {
		t.Run(tt.name, func(t *testing.T) {
			results := make(chan bool, 100)
			g := newRig(t, checked(results))
			repair := breakRepository(t, tt.broken, http.StatusUnauthorized)
			start := newStart("mode=ok\n")
			g.start()
			g.srv.send(start)

			got := g.refusal(start)
			want := &wire.HostFailure{Cause: gen.Login, RepositoryURL: tt.broken}
			if got.Host == nil || *got.Host != *want {
				t.Fatalf("refused frame = %+v, host %+v, want %+v", got, got.Host, want)
			}

			// A second start is refused at once, without a try.
			second := newStart("mode=ok\n")
			g.srv.send(second)
			if got := g.refusal(second); got.Host == nil || got.Host.Cause != gen.Login {
				t.Errorf("second refusal = %+v", got)
			}

			awaitResult(t, results, false)
			g.srv.mu.Lock()
			ready := g.srv.ready
			g.srv.mu.Unlock()
			if ready != 0 {
				t.Fatal("ready before the read works")
			}
			repair()
			awaitResult(t, results, true)
			g.srv.waitFor("a ready frame", func() bool { return g.srv.ready == 1 })

			third := newStart("mode=ok\n", func(s *wire.Start) { s.TaskID = start.TaskID })
			g.srv.send(third)
			if fin := g.srv.waitFinished(third.RunID, 1); fin.Error != nil {
				t.Errorf("a run after the repair failed: %s", *fin.Error)
			}
		})
	}
}

func TestAnErrorThatIsNotOfTheHostFailsTheRun(t *testing.T) {
	g := newRig(t)
	breakRepository(t, "https://github.com/example/shop", http.StatusServiceUnavailable)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "503") {
		t.Errorf("finished = %+v", fin)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if len(g.srv.refused[start.RunID]) != 0 {
		t.Error("the run was refused")
	}
}

// A runner that restarted learns from the welcome what it must check.
func TestARestartedRunnerGoesOnFromTheWelcome(t *testing.T) {
	results := make(chan bool, 100)
	g := newRig(t, checked(results))
	repair := breakRepository(t, "https://github.com/example/shop", http.StatusUnauthorized)
	g.srv.notReady = &wire.NotReadyCheck{RepositoryURL: "https://github.com/example/shop"}
	g.start()
	awaitResult(t, results, false)
	start := newStart("mode=ok\n")
	g.srv.send(start)
	if got := g.refusal(start); got.Host == nil {
		t.Errorf("refused frame = %+v", got)
	}
	repair()
	awaitResult(t, results, true)
	g.srv.waitFor("a ready frame", func() bool { return g.srv.ready == 1 })
}

func TestAProblemOfTheHostPreflightMakesTheRunnerNotReady(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	results := make(chan bool, 100)
	g := newRig(t, checked(results), func(o *runner.Options) {
		o.HostPreflight = func(context.Context, agent.Adapter, string) []string {
			if broken.Load() {
				return []string{"git cannot sign a commit"}
			}
			return nil
		}
	})
	start := newStart("mode=ok\n")
	g.start()
	g.srv.send(start)
	if got := g.refusal(start); got.Host == nil || got.Host.Cause != gen.Preflight || got.Host.RepositoryURL != "" {
		t.Errorf("refused frame = %+v, host %+v", got, got.Host)
	}
	awaitResult(t, results, false)
	broken.Store(false)
	awaitResult(t, results, true)
}

// The network of a host fails and comes back: the check passes while the runner
// has no connection, and the welcome still says not ready. The server must not
// hear "ready" and then get a refusal, which would be a second message.
func TestARunnerThatPassedItsCheckOfflineRefusesNothingAfterItSaidReady(t *testing.T) {
	var broken, hold, passed atomic.Bool
	broken.Store(true)
	release := make(chan struct{})
	// done is told when a check ended that found the host repaired.
	done := make(chan struct{}, 1)
	g := newRig(t, func(o *runner.Options) {
		o.ReadyInterval = 50 * time.Millisecond
		o.ReadyChecked = func(bool) {
			if passed.Load() {
				select {
				case done <- struct{}{}:
				default:
				}
			}
		}
		o.HostPreflight = func(ctx context.Context, _ agent.Adapter, _ string) []string {
			if hold.Load() {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
			if broken.Load() {
				return []string{"git cannot sign a commit"}
			}
			passed.Store(true)
			return nil
		}
	})
	g.start()
	first := newStart("mode=ok\n")
	g.srv.send(first)
	g.refusal(first)

	g.srv.mu.Lock()
	g.srv.offline = true
	g.srv.notReady = &wire.NotReadyCheck{}
	g.srv.mu.Unlock()
	g.srv.dropCurrent()
	g.srv.waitFor("a try to connect again", func() bool { return g.srv.rejected > 0 })
	broken.Store(false)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("no check while offline")
	}

	// The check after the connect takes its time.
	hold.Store(true)
	var beats int
	g.srv.mu.Lock()
	g.srv.offline, beats = false, g.srv.heartbeats
	g.srv.mu.Unlock()
	g.srv.waitConns(2)
	// The frames that waited go out before a heartbeat.
	g.srv.waitFor("a heartbeat", func() bool { return g.srv.heartbeats > beats })
	g.srv.mu.Lock()
	early := g.srv.ready > 0
	g.srv.mu.Unlock()
	if !early {
		hold.Store(false)
		close(release)
		g.srv.waitFor("a ready frame", func() bool { return g.srv.ready == 1 })
	}

	// A server starts runs as soon as it hears "ready".
	next := newStart("mode=ok\n")
	g.srv.send(next)
	g.srv.waitFor("the end of the run", func() bool { return len(g.srv.finished[next.RunID])+len(g.srv.refused[next.RunID]) > 0 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if got := g.srv.refused[next.RunID]; len(got) != 0 {
		t.Errorf("refused after ready: %+v", got[0])
	}
}

// An error of the repository check without a cause keeps the hold-off of the
// server: the runner stays ready.
func TestARepositoryProblemWithACauseNamesThePush(t *testing.T) {
	for _, tt := range []struct {
		name   string
		result host.RepositoryResult
		want   *wire.HostFailure
	}{
		{
			"of the host",
			host.RepositoryResult{Problems: []string{"git cannot push"}, Cause: gen.Network, Push: true},
			&wire.HostFailure{Cause: gen.Network, RepositoryURL: "https://github.com/example/shop", Push: true},
		},
		{"of the repository", host.RepositoryResult{Problems: []string{"mise install failed"}}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newRig(t, func(o *runner.Options) {
				o.RepositoryPreflight = func(context.Context, string, uuid.UUID) host.RepositoryResult { return tt.result }
			})
			start := newStart("mode=ok\n")
			g.start()
			g.srv.send(start)
			got := g.refusal(start).Host
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("host = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The check of a push reaches the repository through the clone of the runner.
func TestCheckPushSeesABrokenPush(t *testing.T) {
	testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://github.com/example/shop"
	if err := ws.CheckPush(t.Context(), url); err != nil {
		t.Fatalf("without a clone: %v", err)
	}
	if _, err := ws.Prepare(t.Context(), workspacePrepare(uuid.New())); err != nil {
		t.Fatal(err)
	}
	if err := ws.CheckPush(t.Context(), url); err != nil {
		t.Fatalf("with a working remote: %v", err)
	}
	breakRepository(t, url, http.StatusUnauthorized)
	if err := ws.CheckPush(t.Context(), url); workspace.HostCause(err) != gen.Login {
		t.Errorf("error = %v, want one of the login", err)
	}
}
