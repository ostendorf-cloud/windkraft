// SPDX-License-Identifier: Elastic-2.0

package runner_test

import (
	"encoding/json"
	"os"
	"runtime"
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

type (
	ghStep   = testutil.GHStep
	ghScript = testutil.GHScript
)

func prState(state string) ghScript {
	b, _ := json.Marshal(map[string]string{"state": state, "headRefOid": "abc", "body": ""})
	return testutil.WithGHDefaults(ghScript{View: []ghStep{{Stdout: string(b)}}, Checks: []ghStep{{Stdout: "[]"}}})
}

func newCheck(action gen.CheckAction, pr string) wire.Check {
	return wire.Check{
		Type: wire.TypeCheck, CheckID: uuid.New(), TaskID: uuid.New(), Lease: 1, Action: action,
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

// checkEnds collects the ends of check jobs, to wait for them without a pause.
type checkEnds struct{ ch chan checkEnd }

type checkEnd struct {
	id       uuid.UUID
	answered bool
}

func newCheckEnds() *checkEnds { return &checkEnds{ch: make(chan checkEnd, 16)} }

func (c *checkEnds) hook(id uuid.UUID, answered bool) { c.ch <- checkEnd{id, answered} }

func (c *checkEnds) wait(t *testing.T, id uuid.UUID) checkEnd {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case e := <-c.ch:
			if e.id == id {
				return e
			}
		case <-timeout:
			t.Fatal("the check job did not end")
		}
	}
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

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCheckSendsTheNamesOfRepeatedChecks(t *testing.T) {
	g := newRig(t)
	const sha = "0123456789abcdef0123456789abcdef01234567"
	list := func(bucket string) ghStep {
		return ghStep{Stdout: mustJSON([]map[string]string{{"name": strings.Repeat("n", 300), "bucket": bucket, "link": "https://github.com/example/shop/actions/runs/11/job/1"}})}
	}
	runs := func(attempt int, conclusion string) ghStep {
		return ghStep{Stdout: mustJSON(map[string]any{"workflow_runs": []map[string]any{{"id": 11, "run_attempt": attempt, "status": "completed", "conclusion": conclusion}}})}
	}
	testutil.FakeGH(t, testutil.WithGHDefaults(ghScript{
		View:   []ghStep{{Stdout: mustJSON(map[string]string{"state": "OPEN", "headRefOid": sha})}},
		Checks: []ghStep{list("fail"), list("pass")},
		Runs:   []ghStep{runs(1, "failure"), runs(2, "success")},
		Rerun:  []ghStep{{}},
	}), true)
	g.start()
	check := newCheck(gen.WaitForCi, "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	if got := g.srv.waitCheck(check.CheckID); got.Outcome != wire.OutcomeOK || !strings.HasPrefix(got.Detail, "Failed first and passed on the repeat: nnn") {
		t.Fatalf("got %+v", got)
	}
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	if len(g.srv.checkRepeats) != 1 {
		t.Fatalf("frames = %+v", g.srv.checkRepeats)
	}
	if f := g.srv.checkRepeats[0]; f.CheckID != check.CheckID || len(f.Checks) != 1 || len(f.Checks[0]) != wire.MaxRepeatCheckName {
		t.Fatalf("frame = %+v", f)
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
	ends := newCheckEnds()
	g := newRig(t, func(o *runner.Options) { o.CheckEnded = ends.hook })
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
	ends.wait(t, check.CheckID) // the check ended while nobody listened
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
	ends := newCheckEnds()
	g := newRig(t, func(o *runner.Options) { o.CheckEnded = ends.hook })
	dir := testutil.FakeGH(t, prState("OPEN"), true)
	g.start()
	check := newCheck(gen.WaitForMerge, "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	g.srv.waitFor("gh to be called", func() bool { _, err := readFile(dir + "/calls.log"); return err == nil })
	g.srv.send(wire.CheckCancel{Type: wire.TypeCheckCancel, CheckID: check.CheckID})
	if end := ends.wait(t, check.CheckID); end.answered {
		t.Fatal("a canceled check answered")
	}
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
	ends := newCheckEnds()
	g := newRig(t, func(o *runner.Options) { o.CheckEnded = ends.hook })
	dir := testutil.FakeGH(t, prState("OPEN"), true)
	g.start()
	check := newCheck(gen.WaitForMerge, "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	g.srv.send(check)
	// The runner handles frames in order: the answer to a later check shows that
	// it has handled the duplicate, while the first check still waits for the merge.
	barrier := newCheck(gen.WaitForMerge, "https://github.com/evil/other/pull/5")
	g.srv.send(barrier)
	g.srv.waitCheck(barrier.CheckID)
	testutil.WriteGHScript(t, dir, prState("MERGED"))
	g.srv.waitCheck(check.CheckID)
	// The shutdown waits for every check job, so a second job counts even when it did not answer.
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	jobs := 0
	for len(ends.ch) > 0 {
		if end := <-ends.ch; end.id == check.CheckID {
			jobs++
		}
	}
	if jobs != 1 {
		t.Fatalf("%d jobs ran for the check, want 1", jobs)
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

	if runtime.GOOS == "windows" {
		t.Skip("the rest starts an agent, which needs a pseudo terminal")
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

func TestCheckMarksAConflictingPullRequest(t *testing.T) {
	g := newRig(t)
	testutil.FakeGH(t, testutil.WithGHDefaults(ghScript{
		View:   []ghStep{{Stdout: mustJSON(map[string]string{"state": "OPEN", "headRefOid": "abc", "mergeable": "CONFLICTING"})}},
		Checks: []ghStep{{Stdout: "[]"}},
	}), true)
	g.start()
	check := newCheck(gen.WaitForCi, "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	if got := g.srv.waitCheck(check.CheckID); got.Outcome != wire.OutcomeFailed || !got.Conflict {
		t.Fatalf("got %+v", got)
	}
}

func TestCheckSendsTheChangedLines(t *testing.T) {
	g := newRig(t)
	testutil.FakeGH(t, prState("MERGED"), true)
	g.start()
	check := newCheck(gen.WaitForMerge, "https://github.com/example/shop/pull/7")
	g.srv.send(check)
	got := g.srv.waitCheck(check.CheckID)
	if got.Outcome != wire.OutcomeOK || got.ChangedLines == nil || *got.ChangedLines != (wire.ChangedLines{Added: 12, Removed: 3}) {
		t.Errorf("check_finished = %+v, lines %+v", got, got.ChangedLines)
	}
}

func TestCheckCutsAtCharacters(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	g.start()
	const start = "refused: unknown action \""
	prefix := strings.Repeat("x", 19999-len(start))
	check := newCheck(gen.CheckAction(prefix+"界"), "https://github.com/example/shop/pull/5")
	g.srv.send(check)
	if got := g.srv.waitCheck(check.CheckID); got.Outcome != wire.OutcomeError || got.Detail != start+prefix {
		t.Fatalf("outcome %s, detail length %d", got.Outcome, len(got.Detail))
	}
}
