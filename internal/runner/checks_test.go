// SPDX-License-Identifier: Elastic-2.0

package runner_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type ghStep struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr,omitempty"`
	Exit   int    `json:"exit,omitempty"`
}

type ghScript struct {
	View     []ghStep `json:"view"`
	Required []ghStep `json:"required"`
	Checks   []ghStep `json:"checks"`
	Merge    []ghStep `json:"merge"`
}

func prState(state string) ghScript {
	b, _ := json.Marshal(map[string]string{"state": state, "headRefOid": "abc", "body": ""})
	return ghScript{View: []ghStep{{Stdout: string(b)}}}
}

func newCheck(action gen.CheckAction, pr string) wire.Check {
	return wire.Check{
		Type: wire.TypeCheck, CheckID: uuid.New(), TaskID: uuid.New(), Action: action,
		RepositoryURL: "https://github.com/example/shop", PullRequestURL: pr, TimeoutSecs: 30,
	}
}

func readFile(p string) ([]byte, error) { return os.ReadFile(p) } //nolint:gosec // a path of the test

func callCount(dir string) int {
	data, err := os.ReadFile(dir + "/calls.log") //nolint:gosec // a path of the test
	if err != nil {
		return 0
	}
	return strings.Count(string(data), "\n")
}

// waitIdle returns when gh has not been called for a while: the check ended.
func waitIdle(t *testing.T, dir string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	last, stable := -1, 0
	for time.Now().Before(deadline) {
		n := callCount(dir)
		if n == last {
			stable++
		} else {
			last, stable = n, 0
		}
		if stable >= 5 {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("gh is still called")
}

func (s *server) waitCheck(id uuid.UUID) wire.CheckFinished {
	s.t.Helper()
	var got wire.CheckFinished
	s.waitFor("check_finished", func() bool {
		for _, f := range s.checkFinished {
			if f.CheckID == id {
				got = f
				return true
			}
		}
		return false
	})
	return got
}

func TestCheckRunsAndAnswers(t *testing.T) {
	g := newRig(t)
	testutil.FakeGH(t, prState("MERGED"), true)
	g.start()
	check := newCheck(gen.WaitForMerge, "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	if got := g.srv.waitCheck(check.CheckID); got.Outcome != wire.OutcomeOK {
		t.Fatalf("got %+v", got)
	}
}

func TestCheckRefusesForeignPullRequest(t *testing.T) {
	g := newRig(t)
	dir := testutil.FakeGH(t, prState("OPEN"), true)
	g.start()
	check := newCheck(gen.MergePullRequest, "https://github.com/evil/other/pull/5")
	g.srv.send(check)
	got := g.srv.waitCheck(check.CheckID)
	if got.Outcome != wire.OutcomeError || got.Detail == "" {
		t.Fatalf("got %+v", got)
	}
	if _, err := readFile(dir + "/calls.log"); err == nil {
		t.Fatal("gh ran for a refused pull request")
	}
}

func TestCheckSurvivesReconnectAndIsListedInTheHello(t *testing.T) {
	g := newRig(t)
	dir := testutil.FakeGH(t, prState("OPEN"), true)
	g.start()
	check := newCheck(gen.WaitForMerge, "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	g.srv.waitFor("gh to be called", func() bool { _, err := readFile(dir + "/calls.log"); return err == nil })

	// The connection ends and the server refuses new ones while the pull request is merged.
	g.srv.mu.Lock()
	g.srv.closeCode = 1011
	n := len(g.srv.conns)
	g.srv.mu.Unlock()
	g.srv.dropCurrent()
	g.srv.waitConns(n + 1)
	testutil.WriteGHScript(t, dir, prState("MERGED"))
	waitIdle(t, dir)
	g.srv.mu.Lock()
	g.srv.closeCode = 0
	g.srv.mu.Unlock()

	got := g.srv.waitCheck(check.CheckID)
	if got.Outcome != wire.OutcomeOK {
		t.Fatalf("got %+v", got)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	var listed bool
	for _, c := range g.srv.conns[n+1:] {
		if slices.Contains(c.hello.Checks, check.CheckID) {
			listed = true
		}
	}
	if !listed {
		t.Fatal("no hello after the reconnect listed the check")
	}
}

func TestCheckCancelEndsTheCheckWithoutAnAnswer(t *testing.T) {
	g := newRig(t)
	dir := testutil.FakeGH(t, prState("OPEN"), true)
	g.start()
	check := newCheck(gen.WaitForMerge, "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	g.srv.waitFor("gh to be called", func() bool { _, err := readFile(dir + "/calls.log"); return err == nil })
	g.srv.send(wire.CheckCancel{Type: wire.TypeCheckCancel, CheckID: check.CheckID})
	time.Sleep(200 * time.Millisecond)
	testutil.WriteGHScript(t, dir, prState("MERGED"))
	time.Sleep(300 * time.Millisecond)
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if len(g.srv.checkFinished) != 0 {
		t.Fatalf("a canceled check answered: %+v", g.srv.checkFinished)
	}
}

func TestCheckTimeout(t *testing.T) {
	g := newRig(t)
	testutil.FakeGH(t, prState("OPEN"), true)
	g.start()
	check := newCheck(gen.WaitForMerge, "https://github.com/example/shop/pull/5")
	check.TimeoutSecs = 1
	g.srv.send(check)
	if got := g.srv.waitCheck(check.CheckID); got.Outcome != wire.OutcomeTimeout {
		t.Fatalf("got %+v", got)
	}
}

func TestDuplicateCheckRunsOnce(t *testing.T) {
	g := newRig(t)
	dir := testutil.FakeGH(t, prState("OPEN"), true)
	g.start()
	check := newCheck(gen.WaitForMerge, "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	g.srv.send(check)
	time.Sleep(300 * time.Millisecond)
	testutil.WriteGHScript(t, dir, prState("MERGED"))
	g.srv.waitCheck(check.CheckID)
	time.Sleep(200 * time.Millisecond)
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if len(g.srv.checkFinished) != 1 {
		t.Fatalf("answered %d times", len(g.srv.checkFinished))
	}
}

func TestCheckRefusedByPolicyOrTaskRepository(t *testing.T) {
	dir := testutil.FakeGH(t, prState("MERGED"), true) // before the rig: the rig sets the git configuration
	g := newRig(t, func(o *runner.Options) { o.Policy = wire.Policy{Repositories: []string{"example"}} })
	g.start()

	other := newCheck(gen.WaitForMerge, "https://github.com/elsewhere/shop/pull/5")
	other.RepositoryURL = "https://github.com/elsewhere/shop"
	g.srv.send(other)
	if got := g.srv.waitCheck(other.CheckID); got.Outcome != wire.OutcomeError || !strings.Contains(got.Detail, "list of repositories") {
		t.Fatalf("got %+v", got)
	}

	// The task ran on example/shop: a check for example/other is refused.
	start := newStart("mode=noresult\n")
	g.srv.send(start)
	if f := g.srv.waitFinished(start.RunID, 1); f.Error != nil {
		t.Fatalf("run failed: %s", *f.Error)
	}
	mismatch := newCheck(gen.WaitForMerge, "https://github.com/example/other/pull/5")
	mismatch.RepositoryURL = "https://github.com/example/other"
	mismatch.TaskID = start.TaskID
	g.srv.send(mismatch)
	if got := g.srv.waitCheck(mismatch.CheckID); got.Outcome != wire.OutcomeError || !strings.Contains(got.Detail, "its task") {
		t.Fatalf("got %+v", got)
	}
	if callCount(dir) != 0 {
		t.Fatal("gh ran for a refused check")
	}
}
