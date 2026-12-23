// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// titleRun reports a result that was left in the workspace and returns the
// answer of the runner and the number of gh calls.
type titleAnswer struct {
	result, err    *string
	movedTipPushed *bool
}

func titleRun(t *testing.T, result, title string) (fin titleAnswer, calls int) {
	t.Helper()
	dir := testutil.FakeGH(t, ghScript{View: []ghStep{{Stdout: mustJSON(map[string]string{"title": title})}}}, true)
	agentDir := t.TempDir()
	queue := mustJSON([]map[string]string{{"mode": "ok", "result": result}})
	if err := os.WriteFile(filepath.Join(agentDir, "queue.json"), []byte(queue), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_AGENT_DIR", agentDir)
	g := newRig(t)
	_, f := runOne(t, g, "mode=ok\n")
	fin.result, fin.err, fin.movedTipPushed = f.Result, f.Error, f.MovedTipPushed
	return fin, callCount(dir)
}

const openedResult = `{"outcome":"opened","comment":"c","pull_request_url":"https://github.com/example/shop/pull/7"}`

func TestPullRequestTitleWithATaskNumberDropsTheResult(t *testing.T) {
	fin, _ := titleRun(t, openedResult, "feat: x (#584)")
	if fin.result != nil || fin.err == nil || !strings.Contains(*fin.err, "the pull request title breaks the rule") || !strings.Contains(*fin.err, `never holds "#<digits>"`) {
		t.Fatalf("got result %v, error %v", fin.result, fin.err)
	}
	// The server learns that the change arrived, though it gets no result.
	if fin.movedTipPushed == nil || !*fin.movedTipPushed {
		t.Errorf("moved_tip_pushed = %v, want true", fin.movedTipPushed)
	}
}

func TestGoodPullRequestTitlePasses(t *testing.T) {
	fin, calls := titleRun(t, openedResult, "feat: x")
	if fin.result == nil || fin.err != nil || calls != 1 {
		t.Fatalf("got result %v, error %v, calls %d", fin.result, fin.err, calls)
	}
}

func TestResultWithoutPullRequestMakesNoGhCall(t *testing.T) {
	fin, calls := titleRun(t, `{"outcome":"implemented","comment":"c"}`, "feat: x (#584)")
	if fin.result == nil || fin.err != nil || calls != 0 {
		t.Fatalf("got result %v, error %v, calls %d", fin.result, fin.err, calls)
	}
}
