// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// signInAdapter is a Codex adapter whose programs are scripts of the test.
type signInAdapter struct {
	agent.Codex
	status agent.SignInStatus
}

func (a signInAdapter) Probe() error { return nil }
func (a signInAdapter) SignInStatus(context.Context, []string, checks.Exec) agent.SignInStatus {
	return a.status
}

func (a signInAdapter) Command(agent.Spec) (agent.Command, error) {
	return agent.Command{}, nil
}

// signInScript writes a program that prints the screen of a device sign-in and then runs the tail of a shell line.
func signInScript(t *testing.T, tail string) string {
	t.Helper()
	dir := t.TempDir()
	screen, err := os.ReadFile("agent/testdata/codex/device-auth.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "screen"), screen, 0o600); err != nil { //nolint:gosec // a path in a temp dir of the test
		t.Fatal(err)
	}
	path := filepath.Join(dir, "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\ncase \"$1\" in --version | app-server) exit 0 ;; esac\ncat '"+filepath.Join(dir, "screen")+"'\n"+tail+"\n"), 0o700); err != nil { //nolint:gosec // a test script
		t.Fatal(err)
	}
	return path
}

func signInRig(t *testing.T, a signInAdapter, opts ...rigOption) *rig {
	t.Helper()
	home := t.TempDir()
	opts = append([]rigOption{func(o *runner.Options) {
		o.Adapters = []agent.Adapter{a}
		o.SignInEnv = func() []string { return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home} }
	}}, opts...)
	return newRig(t, opts...)
}

func TestRunnerReportsTheSignInStateAfterTheHello(t *testing.T) {
	t.Parallel()
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: "codex"}, status: agent.SignInStatus{State: "signed_in", Kind: "api_key"}})
	g.start()
	g.srv.waitFor("a status", func() bool { return len(g.srv.signInStatuses) > 0 })
	g.srv.mu.Lock()
	got := g.srv.signInStatuses[0]
	g.srv.mu.Unlock()
	if len(got.Statuses) != 1 || got.Statuses[0].AgentType != gen.Codex || got.Statuses[0].State != "signed_in" || got.Statuses[0].Kind != "api_key" {
		t.Fatalf("status = %+v", got)
	}
}

func TestRunnerReportsAgainOnRequest(t *testing.T) {
	t.Parallel()
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: "codex"}, status: agent.SignInStatus{State: "signed_out", Reason: "not_signed_in"}})
	g.start()
	g.srv.waitFor("the first status", func() bool { return len(g.srv.signInStatuses) >= 1 })
	g.srv.send(wire.SignInCheck{Type: wire.TypeSignInCheck})
	g.srv.waitFor("a second status", func() bool { return len(g.srv.signInStatuses) >= 2 })
}

func TestRunnerStartsASignInAndSendsThePrompt(t *testing.T) {
	t.Parallel()
	// The command prints its screen and ends: the person has entered the code.
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: signInScript(t, `echo '{"OPENAI_API_KEY":"test"}' > "$CODEX_HOME/auth.json"; sleep 1`)}})
	g.start()
	id := uuid.New()
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: id, AgentType: gen.Codex})
	g.srv.waitFor("the prompt", func() bool { return len(g.srv.signInPrompts) > 0 })
	g.srv.waitFor("the end", func() bool { return len(g.srv.signInFinished) > 0 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	p, f := g.srv.signInPrompts[0], g.srv.signInFinished[0]
	if p.SignInID != id || p.URL != "https://auth.openai.com/codex/device" || p.UserCode != "WXYZ-12345" || time.Until(p.ExpiresAt) < 14*time.Minute {
		t.Fatalf("prompt = %+v", p)
	}
	if f.SignInID != id || f.Outcome != wire.SignInOK {
		t.Fatalf("finished = %+v", f)
	}
}

func TestRunnerEndsASignInThatPrintsNothingUseful(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\ncase \"$1\" in --version | app-server) exit 0 ;; esac\necho 'device sign-in is not enabled'\nsleep 30\n"), 0o700); err != nil { //nolint:gosec // a test script
		t.Fatal(err)
	}
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: path}}, func(o *runner.Options) { o.SignInPromptWait = 500 * time.Millisecond })
	g.start()
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: uuid.New(), AgentType: gen.Codex})
	g.srv.waitFor("the end", func() bool { return len(g.srv.signInFinished) > 0 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if f := g.srv.signInFinished[0]; f.Outcome != wire.SignInFailed || f.Reason != "no_prompt" || len(g.srv.signInPrompts) != 0 {
		t.Fatalf("finished = %+v, prompts = %d", f, len(g.srv.signInPrompts))
	}
}

func TestRunnerCancelsASignIn(t *testing.T) {
	t.Parallel()
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: signInScript(t, "sleep 30")}})
	g.start()
	id := uuid.New()
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: id, AgentType: gen.Codex})
	g.srv.waitFor("the prompt", func() bool { return len(g.srv.signInPrompts) > 0 })
	g.srv.send(wire.SignInCancel{Type: wire.TypeSignInCancel, SignInID: id})
	g.srv.waitFor("the end", func() bool { return len(g.srv.signInFinished) > 0 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if f := g.srv.signInFinished[0]; f.Outcome != wire.SignInCanceled || f.SignInID != id {
		t.Fatalf("finished = %+v", f)
	}
}

func TestRunnerEndsASignInAfterTheLimit(t *testing.T) {
	t.Parallel()
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: signInScript(t, "sleep 30")}}, func(o *runner.Options) { o.SignInLimit = time.Second })
	g.start()
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: uuid.New(), AgentType: gen.Codex})
	g.srv.waitFor("the end", func() bool { return len(g.srv.signInFinished) > 0 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if f := g.srv.signInFinished[0]; f.Outcome != wire.SignInTimeout {
		t.Fatalf("finished = %+v", f)
	}
}

func TestRunnerAllowsOneSignInForEachAgentType(t *testing.T) {
	t.Parallel()
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: signInScript(t, "sleep 30")}})
	g.start()
	first, second := uuid.New(), uuid.New()
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: first, AgentType: gen.Codex})
	g.srv.waitFor("the prompt", func() bool { return len(g.srv.signInPrompts) > 0 })
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: second, AgentType: gen.Codex})
	g.srv.waitFor("the refusal", func() bool { return len(g.srv.signInFinished) > 0 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if f := g.srv.signInFinished[0]; f.SignInID != second || f.Outcome != wire.SignInFailed {
		t.Fatalf("finished = %+v", f)
	}
}

func TestRunnerRefusesASignInOfATypeWithoutOne(t *testing.T) {
	t.Parallel()
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: "codex"}})
	g.start()
	id := uuid.New()
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: id, AgentType: gen.Claude})
	g.srv.waitFor("the refusal", func() bool { return len(g.srv.signInFinished) > 0 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if f := g.srv.signInFinished[0]; f.SignInID != id || f.Outcome != wire.SignInFailed || f.Reason != "start_failed" {
		t.Fatalf("finished = %+v", f)
	}
}

func TestRunnerEndsASignInWhenTheConnectionDrops(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	// exec keeps the process ID, so the file names the process that stays. The rename makes it whole.
	tail := "echo $$ > '" + pidFile + ".tmp' && mv '" + pidFile + ".tmp' '" + pidFile + "'\nexec sleep 60"
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: signInScript(t, tail)}})
	g.start()
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: uuid.New(), AgentType: gen.Codex})
	g.srv.waitFor("the prompt", func() bool { return len(g.srv.signInPrompts) > 0 })
	var pid int
	g.srv.waitFor("the process ID", func() bool {
		raw, err := os.ReadFile(pidFile) //nolint:gosec // a path in a temp dir of the test
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil
	})
	g.srv.dropCurrent()
	g.srv.waitConns(2)
	g.srv.waitFor("the end of the sign-in command", func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) })
}

func TestRunnerLogsNeitherLinkNorCode(t *testing.T) {
	t.Parallel()
	logs := &testutil.LogBuffer{}
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: signInScript(t, `echo '{"OPENAI_API_KEY":"test"}' > "$CODEX_HOME/auth.json"; sleep 1`)}}, func(o *runner.Options) {
		o.Logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	g.start()
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: uuid.New(), AgentType: gen.Codex})
	g.srv.waitFor("the end", func() bool { return len(g.srv.signInFinished) > 0 })
	time.Sleep(200 * time.Millisecond)
	if out := logs.String(); strings.Contains(out, "WXYZ-12345") || strings.Contains(out, "auth.openai.com") {
		t.Fatalf("the log holds the link or the code:\n%s", out)
	}
}

func TestDeviceSignInDiscardsUnusableWrites(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ body, want string }{
		"incomplete":          {`echo '{}' > "$CODEX_HOME/auth.json";sleep 1`, wire.SignInFailed},
		"canceled":            {`echo '{"OPENAI_API_KEY":"test"}' > "$CODEX_HOME/auth.json";touch "$HOME/written";sleep 30`, wire.SignInCanceled},
		"failed installation": {`echo '{"OPENAI_API_KEY":"test"}' > "$CODEX_HOME/auth.json";mkdir "$HOME/.codex/auth.lock";sleep 1`, wire.SignInFailed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: signInScript(t, tc.body)}}, func(o *runner.Options) {
				o.SignInEnv = func() []string { return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home} }
			})
			g.start()
			id := uuid.New()
			g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: id, AgentType: gen.Codex})
			if tc.want == wire.SignInCanceled {
				g.srv.waitFor("private login", func() bool { _, err := os.Stat(filepath.Join(home, "written")); return err == nil })
				g.srv.send(wire.SignInCancel{Type: wire.TypeSignInCancel, SignInID: id})
			}
			g.srv.waitFor("end", func() bool { return len(g.srv.signInFinished) > 0 })
			g.srv.mu.Lock()
			defer g.srv.mu.Unlock()
			if f := g.srv.signInFinished[0]; f.Outcome != tc.want || f.Reason == "" {
				t.Error("wrong sign-in result")
			}
			if _, err := os.Stat(filepath.Join(home, ".codex", "auth.json")); !os.IsNotExist(err) {
				t.Error("published a failed sign-in")
			}
		})
	}
}

func TestProgramRemovedAfterHello(t *testing.T) {
	t.Parallel()
	binary := signInScript(t, "exit 0")
	g := signInRig(t, signInAdapter{Codex: agent.Codex{Binary: binary}})
	g.start()
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	g.srv.send(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: uuid.New(), AgentType: gen.Codex})
	g.srv.waitFor("missing executable", func() bool { return len(g.srv.signInFinished) > 0 })
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if f := g.srv.signInFinished[0]; f.Outcome != wire.SignInFailed || f.Reason != "program_missing" {
		t.Errorf("unexpected failure: %v", f)
	}
}
