// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// These tests use the helpers that start the fake agent in a pseudo terminal, which Windows does not offer.

package runner_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestPushIsConfirmedFirstAndCarriesTheLease(t *testing.T) {
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Lease = 5 })
	if fin.Error != nil || fin.Result == nil {
		t.Fatalf("got %+v", fin)
	}
	if fin.Lease != 5 {
		t.Errorf("finished lease = %d", fin.Lease)
	}
	if fin.Pushed == nil || !*fin.Pushed {
		t.Errorf("pushed = %v", fin.Pushed)
	}
	got := g.srv.confirmsOf(start.TaskID)
	if len(got) != 1 || got[0].Lease != 5 || got[0].Effect != wire.EffectPush {
		t.Fatalf("confirm frames = %+v", got)
	}
	g.srv.waitFor("started", func() bool { return g.srv.started[start.RunID] == 1 })
}

func TestNoPushWhenTheServerDoesNotConfirm(t *testing.T) {
	g := newRig(t)
	g.srv.mu.Lock()
	g.srv.confirmAnswer = func(wire.Confirm) bool { return false }
	g.srv.mu.Unlock()
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "did not confirm") || fin.Pushed != nil && *fin.Pushed {
		t.Fatalf("got %+v", fin)
	}
	if got := remoteBranches(g); strings.Contains(got, "windkraft/7") {
		t.Fatalf("the branch was pushed: %q", got)
	}
	if len(g.srv.confirmsOf(start.TaskID)) != 1 {
		t.Error("the runner did not ask")
	}
}

func TestNoPushWhenTheServerStaysSilent(t *testing.T) {
	g := newRig(t, func(o *runner.Options) { o.ConfirmTimeout = 300 * time.Millisecond })
	g.srv.mu.Lock()
	g.srv.silence = true
	g.srv.mu.Unlock()
	_, fin := runOne(t, g, "mode=ok\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "did not confirm") {
		t.Fatalf("got %+v", fin)
	}
	if got := remoteBranches(g); strings.Contains(got, "windkraft/7") {
		t.Fatalf("the branch was pushed: %q", got)
	}
}

func TestStepWithoutPushPushesNothingAndAsksNothing(t *testing.T) {
	g := newRig(t)
	// The agent of the mode "noresult" ends without a commit.
	start, fin := runOne(t, g, "mode=noresult\n", func(s *wire.Start) { s.Push = false })
	if fin.Error != nil && strings.Contains(*fin.Error, "may not push") {
		t.Fatalf("got %+v", fin)
	}
	if len(g.srv.confirmsOf(start.TaskID)) != 0 || fin.Pushed != nil && *fin.Pushed {
		t.Errorf("asked %+v, pushed %v", g.srv.confirmsOf(start.TaskID), fin.Pushed)
	}
}

func TestStepWithoutPushThatLeftCommitsFails(t *testing.T) {
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Push = false })
	if fin.Error == nil || !strings.Contains(*fin.Error, "the step may not push, but it left commits") {
		t.Fatalf("got %+v", fin)
	}
	if got := remoteBranches(g); strings.Contains(got, "windkraft/7") {
		t.Fatalf("the branch was pushed: %q", got)
	}
	if len(g.srv.confirmsOf(start.TaskID)) != 0 {
		t.Error("the runner asked to push a step that may not push")
	}
}

func TestPushRuleStopsThePushBeforeAsking(t *testing.T) {
	tests := []struct {
		name string
		rule wire.PushRule
		want string
	}{
		{"sign-off", wire.PushRule{RequireSignoff: true, BlockedPaths: []string{}}, "Signed-off-by"},
		{"signature", wire.PushRule{RequireSignature: true, BlockedPaths: []string{}}, "not signed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newRig(t)
			start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.PushRule = tt.rule })
			if fin.Error == nil || !strings.Contains(*fin.Error, "push rule") || !strings.Contains(*fin.Error, tt.want) {
				t.Fatalf("got %+v", fin)
			}
			if got := remoteBranches(g); strings.Contains(got, "windkraft/7") {
				t.Fatalf("the branch was pushed: %q", got)
			}
			if len(g.srv.confirmsOf(start.TaskID)) != 0 {
				t.Error("the runner asked although the rule is broken")
			}
		})
	}
}

func TestPushRuleThatIsMetPushes(t *testing.T) {
	g := newRig(t)
	// The commit of the fake agent is empty, so a rule about paths has nothing to block.
	_, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) {
		s.PushRule = wire.PushRule{BlockedPaths: []string{"secrets/", "*.pem"}}
	})
	if fin.Error != nil {
		t.Fatalf("got %+v", fin)
	}
	if got := remoteBranches(g); !strings.Contains(got, "windkraft/7") {
		t.Fatalf("the branch was not pushed: %q", got)
	}
}

func TestRunOfATaskBoundBeforeTheLeaseExistedWorks(t *testing.T) {
	g := newRig(t)
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.Lease = 0 })
	if fin.Error != nil || fin.Result == nil || fin.Lease != 0 || fin.Pushed == nil || !*fin.Pushed {
		t.Fatalf("got %+v", fin)
	}
	if got := g.srv.confirmsOf(start.TaskID); len(got) != 1 || got[0].Lease != 0 {
		t.Fatalf("confirm frames = %+v", got)
	}
}

func TestDirectPushesConfirmEachCommit(t *testing.T) {
	g := newRig(t)
	start, fin := runOne(t, g, "mode=direct_twice\n")
	got := g.srv.confirmsOf(start.TaskID)
	if fin.Error != nil || len(got) != 2 || got[0].Commit == got[1].Commit || fin.VerifiedPush != got[1].Commit || len(fin.FailedPushes) != 0 {
		t.Fatalf("confirmed %+v, verified %q, error %v", got, fin.VerifiedPush, fin.Error)
	}
	for _, c := range got {
		if c.RunID == nil || *c.RunID != start.RunID || c.Branch != start.Branch || !wire.ValidCommit(c.Commit) {
			t.Fatalf("confirm %+v", c)
		}
	}
}

func TestDirectPushRefused(t *testing.T) {
	g := newRig(t)
	g.srv.mu.Lock()
	g.srv.confirmAnswer = func(wire.Confirm) bool { return false }
	g.srv.mu.Unlock()
	start, fin := runOne(t, g, "mode=direct_push\n")
	if fin.Result != nil || len(g.srv.confirmsOf(start.TaskID)) != 1 || strings.Contains(remoteBranches(g), start.Branch) {
		t.Fatalf("expected refusal, got error %v, result %v, confirms %v, branches %s", fin.Error, fin.Result, len(g.srv.confirmsOf(start.TaskID)), remoteBranches(g))
	}
}

func TestAgentHookScope(t *testing.T) {
	for _, mode := range []string{"hook_scope", "second_clone", "local_clone", "parent_clone", "file_clone", "resolved_clone", "boxed"} {
		t.Run(mode, func(t *testing.T) {
			var g *rig
			if mode == "boxed" {
				g, _ = boxedRig(t)
				mode = "hook_scope"
			} else {
				root := shortDir(t)
				// On macOS the temporary directory commonly starts with /var, a symlink to /private/var.
				link := filepath.Join(root, "r")
				if err := os.Symlink(".", link); err != nil {
					t.Fatal(err)
				}
				g = newRigAt(t, filepath.Join(link, "[a] *?"))
			}
			g.srv.mu.Lock()
			g.srv.confirmAnswer = func(wire.Confirm) bool { return false }
			g.srv.mu.Unlock()
			start, fin := runOne(t, g, "mode="+mode+"\n")
			out := g.srv.output(start.RunID)
			got := g.srv.confirmsOf(start.TaskID)
			if fin.Result != nil || !strings.Contains(out, "server did not confirm") ||
				len(got) != 1 || got[0].RunID == nil || *got[0].RunID != start.RunID || got[0].Lease != start.Lease ||
				got[0].Effect != wire.EffectPush || got[0].Branch != start.Branch || !wire.ValidCommit(got[0].Commit) ||
				!strings.Contains(out, "proposed "+got[0].Commit) || strings.Contains(remoteBranches(g), start.Branch) {
				t.Fatalf("expected refused push, confirms %+v, output %s", got, out)
			}
		})
	}
}

func TestDirectPushPreservesRepositoryHooksAndRemovesSocket(t *testing.T) {
	g := newRig(t)
	hooks := t.TempDir()
	g.git(g.remote, "config", "--global", "core.hooksPath", hooks)
	for name, script := range map[string]string{
		"commit-msg": "echo commit >> commits",
		"pre-push": `echo "$1" > destination
cat > updates
git config --get core.hooksPath > hook-dir
exit 1`,
	} {
		if err := os.WriteFile(filepath.Join(hooks, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // Git only runs executable hooks.
			t.Fatal(err)
		}
	}
	start, fin := runOne(t, g, "mode=direct_push\n")
	if fin.Result != nil || len(g.srv.confirmsOf(start.TaskID)) != 0 || strings.Contains(remoteBranches(g), start.Branch) {
		t.Fatal("the repository veto must precede confirmation")
	}
	dir, err := g.ws.WorktreeDir(start.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // Fixed names in the temporary clone.
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	if read("commits") != "commit\ncommit" || read("destination") != "origin" || !strings.Contains(read("updates"), "refs/heads/"+start.Branch+" ") {
		t.Fatal("repository hooks lost arguments or input")
	}
	tmp, err := g.ws.TempDir(start.RunID)
	if err != nil || filepath.Dir(read("hook-dir")) != tmp {
		t.Fatalf("hook directory outside run temporary folder: %s (%v)", read("hook-dir"), err)
	}
	if _, err := os.Stat(read("hook-dir")); !os.IsNotExist(err) {
		t.Fatalf("temporary hook directory remains: %v", err)
	}
	if got := strings.TrimSpace(g.git(dir, "config", "--get", "core.hooksPath")); got != hooks {
		t.Fatalf("hooks path changed to %q", got)
	}
}

func TestDirectPushTimeout(t *testing.T) {
	g := newRig(t, func(o *runner.Options) { o.ConfirmTimeout = 200 * time.Millisecond })
	g.srv.mu.Lock()
	g.srv.silence = true
	g.srv.mu.Unlock()
	g.git(g.remote, "branch", "windkraft/7", "main")
	start, fin := runOne(t, g, "mode=direct_push\n", func(s *wire.Start) { s.BranchPushed = true })
	got := g.srv.confirmsOf(start.TaskID)
	if fin.Result != nil || len(got) != 1 || !slices.Equal(fin.FailedPushes, []string{got[0].Commit}) || fin.VerifiedPush != "" {
		t.Fatalf("confirmation %+v, failed %q, verified %q", got, fin.FailedPushes, fin.VerifiedPush)
	}
	if out := g.srv.output(start.RunID); !strings.Contains(out, "server did not confirm") {
		t.Fatalf("missing refusal reason: %s", out)
	}
	if g.git(g.remote, "rev-parse", start.Branch) != g.git(g.remote, "rev-parse", "main") {
		t.Fatal("push without a confirmation")
	}
}

func TestConcurrentPushCannotReplaceAnActiveAttempt(t *testing.T) {
	g := newRig(t)
	gate := filepath.Join(g.remote, "receiving")
	writeReceiveHook(t, g, `touch receiving
i=0
while test -e receiving; do
  i=$((i+1))
  test "$i" -lt 300 || exit 1
  sleep 0.05
done`)
	start, fin := runOne(t, g, "mode=overlap_push\ngate="+gate+"\n")
	out := g.srv.output(start.RunID)
	if fin.Result == nil || !strings.Contains(out, "previous Git push is still running") || len(g.srv.confirmsOf(start.TaskID)) != 1 {
		t.Fatalf("concurrent push: %s", out)
	}
}

func writeReceiveHook(t *testing.T, g *rig, script string) {
	t.Helper()
	hook := filepath.Join(g.remote, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // Git only runs executable hooks.
		t.Fatal(err)
	}
}

func TestRejectedPushCanBeRetried(t *testing.T) {
	for _, mode := range []string{"retry_push", "correct_push", "runner_retry"} {
		t.Run(mode, func(t *testing.T) {
			g := newRig(t)
			writeReceiveHook(t, g, "rm \"$0\"\nexit 1")
			start, fin := runOne(t, g, "mode="+mode+"\n")
			got := g.srv.confirmsOf(start.TaskID)
			if fin.Error != nil || len(got) != 2 || fin.VerifiedPush != got[1].Commit || (got[0].Commit != got[1].Commit) != (mode == "correct_push") {
				t.Fatalf("confirmations %+v, verified %q, output %s", got, fin.VerifiedPush, g.srv.output(start.RunID))
			}
		})
	}
}

func TestRejectedPushThenRefusedCorrectionReportsBothAttempts(t *testing.T) {
	g := newRig(t)
	g.git(g.remote, "branch", "windkraft/7", "main")
	writeReceiveHook(t, g, "exit 1")
	g.srv.mu.Lock()
	first := true
	g.srv.confirmAnswer = func(wire.Confirm) bool {
		ok := first
		first = false
		return ok
	}
	g.srv.mu.Unlock()
	start, fin := runOne(t, g, "mode=correct_push\n", func(s *wire.Start) { s.BranchPushed = true })
	got := g.srv.confirmsOf(start.TaskID)
	if len(got) != 2 || got[0].Commit == got[1].Commit || !slices.Equal(fin.FailedPushes, []string{got[0].Commit, got[1].Commit}) || fin.VerifiedPush != "" {
		t.Fatalf("confirmations %+v, failed %q, output %s", got, fin.FailedPushes, g.srv.output(start.RunID))
	}
}

func TestRefusedSecondPushKeepsFirstTip(t *testing.T) {
	g := newRig(t)
	g.srv.mu.Lock()
	first := true
	g.srv.confirmAnswer = func(wire.Confirm) bool {
		ok := first
		first = false
		return ok
	}
	g.srv.mu.Unlock()
	start, fin := runOne(t, g, "mode=direct_twice\n")
	got := g.srv.confirmsOf(start.TaskID)
	if len(got) != 2 || fin.VerifiedPush != got[0].Commit || !slices.Equal(fin.FailedPushes, []string{got[1].Commit}) {
		t.Fatalf("confirmed %+v, verified %q, failed %q", got, fin.VerifiedPush, fin.FailedPushes)
	}
}

func TestFailedSecondDirectPushKeepsFirstTip(t *testing.T) {
	g := newRig(t)
	writeReceiveHook(t, g, "read -r old new ref\ntest \"$old\" = "+strings.Repeat("0", 40))
	start, fin := runOne(t, g, "mode=direct_twice\n")
	got := g.srv.confirmsOf(start.TaskID)
	if len(got) != 2 || fin.VerifiedPush != got[0].Commit || !slices.Equal(fin.FailedPushes, []string{got[1].Commit}) || fin.Pushed == nil || !*fin.Pushed || fin.PushedCommit == nil || *fin.PushedCommit != got[0].Commit {
		t.Fatalf("confirmed %+v, verified %q, failed %q", got, fin.VerifiedPush, fin.FailedPushes)
	}
	if actual := strings.TrimSpace(g.git(g.remote, "rev-parse", "refs/heads/"+start.Branch)); actual != got[0].Commit {
		t.Fatalf("remote tip = %s", actual)
	}
}

func TestDirectPushWithoutHookLeavesNoConfirmation(t *testing.T) {
	g := newRig(t)
	start, fin := runOne(t, g, "mode=push_without_hook\n")
	if fin.Result == nil || fin.VerifiedPush != "" || len(g.srv.confirmsOf(start.TaskID)) != 0 || !strings.Contains(remoteBranches(g), start.Branch) {
		t.Fatal("expected a direct push with no recovery evidence")
	}
}

func TestPublishReviewedBranch(t *testing.T) {
	for _, draft := range []bool{false, true} {
		t.Run(fmt.Sprintf("existingDraft=%t", draft), func(t *testing.T) {
			var lookup, created, ready int
			title := "feat: a change"
			var head string
			const address = "https://github.com/example/shop/pull/7"
			const body = "## Summary\n\nA change\n\nRequested\n\n## Tests\n\nPassed\n\nhttps://app.test/tasks/7"
			g := newRig(t, func(o *runner.Options) {
				o.Checker.Exec = func(_ context.Context, name string, args ...string) (checks.Output, error) {
					switch {
					case name != "gh":
						return checks.Output{}, fmt.Errorf("unexpected command")
					case slices.Equal(args, []string{"api", "repos/example/shop/pulls?state=open&head=example%3Awindkraft%2F7"}):
						lookup++
						if !draft && created == 0 {
							return checks.Output{Stdout: "[]"}, nil
						}
						return checks.Output{Stdout: fmt.Sprintf(`[{"html_url":%q,"number":7,"state":"open","title":%q,"body":%q,"draft":%t,"head":{"ref":"windkraft/7","sha":%q,"repo":{"full_name":"example/shop"}},"base":{"ref":"main","repo":{"full_name":"example/shop"}}}]`, address, title, body, draft && ready == 0, head)}, nil
					case slices.Equal(args, []string{"pr", "view", address, "--json", "title"}):
						return checks.Output{Stdout: fmt.Sprintf(`{"title":%q}`, title)}, nil
					case slices.Equal(args, []string{"pr", "ready", address}):
						ready++
					case len(args) == 12 && args[1] == "create" && args[11] == body:
						title = args[9]
						created++
					default:
						return checks.Output{}, fmt.Errorf("unexpected arguments %v", args)
					}
					return checks.Output{}, nil
				}
			})
			start, fin := runOne(t, g, "mode=ok\n")
			if fin.PushedCommit == nil || fin.DiffIdentity == nil {
				t.Fatalf("missing evidence %+v", fin)
			}
			head = *fin.PushedCommit
			input := wire.PublicationInput{Head: head, Diff: *fin.DiffIdentity, Summary: "A change", Why: "Requested", Tests: "Passed", URL: "https://app.test/tasks/7"}
			next := newStart(mustJSON(input))
			next.TaskID, next.BranchPushed, next.AgentType, next.StepKey = start.TaskID, true, wire.Publication, "open_pr"
			g.srv.send(next)
			got := g.srv.waitFinished(next.RunID, 1)
			if got.Result == nil || !strings.Contains(*got.Result, address) || lookup < 2 || created+ready != 1 || draft != (ready == 1) {
				t.Fatalf("result %v, error %v, calls %d %d %d", got.Result, got.Error, lookup, created, ready)
			}
			confirms := g.srv.confirmsOf(start.TaskID)
			if len(confirms) != 2 || confirms[1].Effect != wire.EffectPublish || confirms[1].Commit != head {
				t.Fatalf("confirmations %+v", confirms)
			}
		})
	}
}

func TestPublicationRetriesMovementBeforeCreate(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"automatic", "prepared", "twice"} {
		t.Run(mode, func(t *testing.T) { publicationMovement(t, mode) })
	}
}

func publicationMovement(t *testing.T, mode string) {
	t.Helper()
	var g *rig
	var head, created string
	var moved bool
	advance := func() {
		t.Helper()
		dir := t.TempDir()
		g.git(dir, "clone", g.remote, "other")
		other := filepath.Join(dir, "other")
		g.git(other, "commit", "--allow-empty", "-m", "fix: advance main")
		g.git(other, "push", "origin", "main")
	}
	const slug = "example/shop"
	const address = "https://github.com/example/shop/pull/7"
	configure := func(o *runner.Options) {
		o.Checker.Exec = func(_ context.Context, name string, args ...string) (checks.Output, error) {
			if name != "gh" {
				t.Fatal(name)
			}
			switch {
			case slices.Equal(args, []string{"api", "repos/example/shop/pulls?state=open&head=example%3Awindkraft%2F7"}):
				if created != "" {
					return checks.Output{Stdout: created}, nil
				}
				if !moved {
					moved = true
					advance()
				}
				return checks.Output{Stdout: "[]"}, nil
			case len(args) == 12 && args[1] == "create":
				if created != "" || head == "" {
					t.Fatal("duplicate or premature creation")
				}
				created = fmt.Sprintf(`[{"html_url":%q,"number":7,"state":"open","title":%q,"body":%q,"head":{"ref":"windkraft/7","sha":%q,"repo":{"full_name":%q}},"base":{"ref":"main","repo":{"full_name":%q}}}]`, address, args[9], args[11], head, slug, slug)
				return checks.Output{Stdout: address}, nil
			case slices.Equal(args, []string{"pr", "view", address, "--json", "title"}):
				return checks.Output{Stdout: `{"title":"feat: work of the fake agent"}`}, nil
			default:
				t.Fatalf("unexpected command %q", args)
			}
			return checks.Output{}, nil
		}
	}
	if mode == "automatic" {
		g = newRig(t, configure)
		testutil.SignWithEnv(t, g.env, testutil.SigningKey(t, t.TempDir()))
	} else {
		g, _ = boxedRig(t, configure)
	}
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.PushedCommit == nil || fin.DiffIdentity == nil {
		t.Fatalf("no reviewed work: %+v", fin)
	}
	in := wire.PublicationInput{Head: *fin.PushedCommit, Diff: *fin.DiffIdentity, GitOnly: true, Summary: "A change", Why: "Requested", Tests: "Passed", URL: "https://app.test/tasks/7"}
	publish := func() wire.Finished {
		next := newStart(mustJSON(in))
		next.TaskID, next.BranchPushed, next.AgentType, next.StepKey = start.TaskID, true, wire.Publication, "open_pr"
		g.srv.send(next)
		return g.srv.waitFinished(next.RunID, 1)
	}
	in.GitOnly = mode == "automatic"
	retry := publish()
	if !in.GitOnly {
		prepare := func() {
			t.Helper()
			f := newStart("mode=prepare_publication\n")
			f.TaskID, f.StepKey, f.Push, f.BranchPushed = start.TaskID, "open_pr", false, true
			f.PrepareRebase, f.PublicationHelper = true, true
			g.srv.send(f)
			got := g.srv.waitFinished(f.RunID, 1)
			if got.Result == nil || !strings.Contains(*got.Result, "Checks:") || got.CheckedHead == "" || got.CheckedHead == in.PreparedHead {
				t.Fatalf("no fresh checks: %s %s %s", deref(got.Error), deref(got.Result), g.srv.output(f.RunID))
			}
			in.PreparedHead = got.CheckedHead
		}
		if !strings.Contains(deref(retry.Result), "agent_required") {
			t.Fatal(deref(retry.Result))
		}
		prepare()
		advance()
		if got := publish(); !strings.Contains(deref(got.Result), "prepare again") {
			t.Fatal(deref(got.Result))
		}
		in.Retried = true
		prepare()
		if mode == "twice" {
			advance()
			if got := publish(); !strings.Contains(deref(got.Result), "blocked") || created != "" || strings.TrimSpace(g.git(g.remote, "rev-parse", start.Branch)) != in.Head {
				t.Fatal("second movement was not stopped")
			}
			return
		}
		retry = publish()
		in.PreparedHead = ""
	}
	if retry.Result == nil || !strings.Contains(*retry.Result, "rebased") || retry.VerifiedPush == "" || retry.VerifiedPush == in.Head || created != "" {
		t.Fatalf("failed retry: %+v", retry)
	}
	head = retry.VerifiedPush
	in.Head, in.Retried = head, true
	for range 2 {
		got := publish()
		if got.Result == nil || !strings.Contains(*got.Result, address) {
			t.Fatalf("failed publication: %+v", got)
		}
	}
}

func TestPublicationHelperCannotPushAnAccidentalCommit(t *testing.T) {
	dir := t.TempDir()
	g, _ := boxedRig(t, func(o *runner.Options) {
		extra := o.BoxExtra
		o.BoxExtra = func(b *boundary.Box) {
			extra(b)
			b.Write = append(b.Write, dir)
		}
	})
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.PushedCommit == nil {
		t.Fatal("missing initial push")
	}
	t.Setenv("FAKE_AGENT_DIR", dir)
	for _, outcome := range []string{"needs_work", "prepared"} {
		entry := map[string]string{"mode": "ok", "result": mustJSON(map[string]string{"outcome": outcome, "comment": "Compile failed."})}
		if err := os.WriteFile(filepath.Join(dir, "queue.json"), []byte(mustJSON([]map[string]string{entry})), 0o600); err != nil {
			t.Fatal(err)
		}
		helper := newStart("mode=ok\n")
		helper.TaskID, helper.StepKey, helper.Push, helper.BranchPushed = start.TaskID, "open_pr", false, true
		helper.PublicationHelper = true
		helper.PrepareRebase = outcome == "needs_work"
		g.srv.send(helper)
		got := g.srv.waitFinished(helper.RunID, 1)
		if helper.PrepareRebase && (got.Result == nil || !strings.Contains(*got.Result, "needs_work")) {
			t.Fatalf("did not return the compile failure: %+v", got)
		}
		if !helper.PrepareRebase && (got.Error == nil || !strings.Contains(*got.Error, "may not push")) {
			t.Fatalf("read-only helper left a commit: %+v", got)
		}
		if strings.TrimSpace(g.git(g.remote, "rev-parse", start.Branch)) != *fin.PushedCommit {
			t.Fatalf("unexpected helper result %+v", got)
		}
	}
}

func TestPublicationRejectsUnsafeInputBeforeAnyWrite(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) {
		o.Checker.Exec = func(_ context.Context, name string, args ...string) (checks.Output, error) {
			if name != "gh" || !slices.Equal(args, []string{"api", "repos/example/shop/pulls?state=open&head=example%3Awindkraft%2F7"}) {
				t.Fatalf("unexpected operation %q", args)
			}
			return checks.Output{Stdout: "[]"}, nil
		}
	})
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.PushedCommit == nil || fin.DiffIdentity == nil {
		t.Fatal("missing initial push")
	}
	for _, tc := range []struct{ name, title, why string }{
		{"bad helper title", "Update", "Requested"},
		{"secret", "", "Login " + ghLogin},
		{"private attribution", "", "Generated by Codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := wire.PublicationInput{Head: *fin.PushedCommit, Diff: *fin.DiffIdentity, Summary: "A change", Why: tc.why, Tests: "Passed", URL: "https://app.test/tasks/7", Title: tc.title}
			next := newStart(mustJSON(in))
			next.TaskID, next.BranchPushed, next.AgentType, next.StepKey = start.TaskID, true, wire.Publication, "open_pr"
			g.srv.send(next)
			got := g.srv.waitFinished(next.RunID, 1)
			if got.Result == nil || !strings.Contains(*got.Result, "blocked") || strings.Contains(*got.Result, ghLogin) || len(g.srv.confirmsOf(start.TaskID)) != 1 {
				t.Fatalf("unsafe publication %+v", got)
			}
		})
	}
}

// The protocol 5 start sent by v0.17.0 has no publication fields. The
// runner must still launch the configured agent and honor the push flag.
func TestPublicationFromPreviousServer(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	start := newStart("mode=ok\n")
	g.start()
	g.srv.send(map[string]any{
		"type": "start", "run_id": start.RunID, "session_id": start.SessionID, "task_id": start.TaskID,
		"lease": 1, "task_number": 7, "branch": "windkraft/7", "step_key": "open_pr", "push": true,
		"push_rule":      map[string]any{"require_signature": false, "require_signoff": false, "blocked_paths": []string{}},
		"repository_url": "https://github.com/example/shop", "default_branch": "main",
		"agent_type": "claude", "model": "sonnet", "brief": start.Brief, "timeout_seconds": 60, "cols": 200, "rows": 50,
	})
	got := g.srv.waitFinished(start.RunID, 1)
	if !strings.Contains(deref(got.Result), "all good") || got.VerifiedPush == "" || strings.TrimSpace(g.git(g.remote, "rev-parse", start.Branch)) != got.VerifiedPush {
		t.Fatalf("legacy job failed: %s %s", deref(got.Error), deref(got.Result))
	}
}
