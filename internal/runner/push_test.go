// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// These tests use the helpers that start the fake agent in a pseudo terminal, which Windows does not offer.

package runner_test

import (
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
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
