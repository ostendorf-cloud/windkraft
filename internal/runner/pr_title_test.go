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

func titleRun(t *testing.T, result string, script ghScript) (fin titleAnswer, calls int) {
	t.Helper()
	dir := testutil.FakeGH(t, script, true)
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
	fin, _ := titleRun(t, openedResult, titleScript("feat: x (#584)"))
	if fin.result != nil || fin.err == nil || !strings.Contains(*fin.err, "the pull request title breaks the rule") || !strings.Contains(*fin.err, `never holds "#<digits>"`) {
		t.Fatalf("got result %v, error %v", fin.result, fin.err)
	}
	// The server learns that the change arrived, though it gets no result.
	if fin.movedTipPushed == nil || !*fin.movedTipPushed {
		t.Errorf("moved_tip_pushed = %v, want true", fin.movedTipPushed)
	}
}

func TestGoodPullRequestTitlePasses(t *testing.T) {
	fin, calls := titleRun(t, openedResult, titleScript("feat: x"))
	if fin.result == nil || fin.err != nil || calls != 1 {
		t.Fatalf("got result %v, error %v, calls %d", fin.result, fin.err, calls)
	}
}

func TestResultWithoutPullRequestMakesNoGhCall(t *testing.T) {
	fin, calls := titleRun(t, `{"outcome":"implemented","comment":"c"}`, titleScript("feat: x (#584)"))
	if fin.result == nil || fin.err != nil || calls != 0 {
		t.Fatalf("got result %v, error %v, calls %d", fin.result, fin.err, calls)
	}
}

const renamedResult = `{"comment":"<a>&","extra":{"id":9007199254740993},"outcome":"opened","pull_request_url":"https://github.com/example/store/pull/7"}`

func renameScript(title string) ghScript {
	s := titleScript(title)
	s.Repo = []ghStep{{Stdout: "123"}}
	return s
}

func TestResultAfterRename(t *testing.T) {
	fin, calls := titleRun(t, renamedResult, renameScript("feat: x"))
	if fin.err != nil {
		t.Fatal(*fin.err)
	}
	if fin.result == nil || *fin.result != strings.Replace(renamedResult, "example/store", "example/shop", 1) || calls != 3 {
		t.Fatalf("expected only the repository name to change, got %+v and %d calls", fin, calls)
	}
}

func TestPullRequestResultErrors(t *testing.T) {
	foreign := renameScript("feat: x")
	foreign.Repo = append(foreign.Repo, ghStep{Stdout: "456"})
	failed := renameScript("feat: x")
	failed.Repo = []ghStep{{Exit: 1, Stderr: "unavailable"}}
	unreadable := renameScript("feat: x")
	unreadable.View = []ghStep{{Exit: 1, Stderr: "unavailable"}}
	for _, tt := range []struct {
		name          string
		script        ghScript
		want, exclude string
	}{
		{"foreign", foreign, "not in the repository", "title"},
		{"lookup", failed, "could not check whether", "title"},
		{"title rule", renameScript("feat: x (#584)"), "title breaks the rule", "could not be read"},
		{"unreadable", unreadable, "title could not be read", "breaks the rule"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fin, _ := titleRun(t, renamedResult, tt.script)
			if fin.result != nil || fin.err == nil {
				t.Fatal("expected rejection")
			}
			if !strings.Contains(*fin.err, tt.want) || strings.Contains(*fin.err, tt.exclude) {
				t.Fatal(*fin.err)
			}
		})
	}
}
