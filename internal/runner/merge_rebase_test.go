// SPDX-License-Identifier: Elastic-2.0

package runner_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// The merge check rebases a branch that is behind on the runner and merges the
// commit it pushed.
func TestCheckMergeRebasesAndSigns(t *testing.T) {
	g := newRig(t)
	// The fake gh brings a git configuration of its own: the one of the remote
	// goes back in place for the whole process, with a signing key, because gh
	// and the helpers of this test run git too.
	dir := testutil.FakeGH(t, map[string]any{}, false)
	g.setGitEnv()
	testutil.SignWith(t, testutil.SigningKey(t, t.TempDir()))

	taskID := uuid.New()
	p, err := g.ws.Prepare(t.Context(), workspace.PrepareInput{
		TaskID: taskID, RunID: uuid.New(), TaskNumber: 7, Branch: "windkraft/7",
		RepositoryURL: "https://github.com/example/shop", DefaultBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "commit", "--quiet", "--allow-empty", "-m", "feat: work")
	if err := os.WriteFile(filepath.Join(p.Worktree, "feature.txt"), []byte("feature\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, p.Worktree, "add", "feature.txt")
	testutil.Git(t, p.Worktree, "commit", "--quiet", "-m", "feat: feature")
	if _, err := g.ws.Push(t.Context(), taskID, "windkraft/7", "main", nil, nil); err != nil {
		t.Fatal(err)
	}
	old := strings.TrimSpace(testutil.Git(t, g.remote, "rev-parse", "windkraft/7"))
	other := filepath.Join(t.TempDir(), "other")
	testutil.Git(t, filepath.Dir(other), "clone", "--quiet", g.remote, other)
	testutil.Git(t, other, "commit", "--quiet", "--allow-empty", "-m", "feat: base moves")
	testutil.Git(t, other, "push", "--quiet", "origin", "main")

	view := func(state, head string) ghStep {
		b, _ := json.Marshal(map[string]string{"state": state, "headRefOid": head, "baseRefName": "main", "headRefName": "windkraft/7", "title": "feat: x"})
		return ghStep{Stdout: string(b)}
	}
	testutil.WriteGHScript(t, dir, map[string]any{
		"view":      []ghStep{view("OPEN", old), view("OPEN", "@HEAD@"), view("OPEN", "@HEAD@"), view("OPEN", "@HEAD@"), view("MERGED", "@HEAD@")},
		"checks":    []ghStep{{Stdout: `[{"name":"c","bucket":"pass"}]`}},
		"merge":     []ghStep{{}},
		"compare":   []ghStep{{Stdout: "1\n"}},
		"graphql":   []ghStep{{Stdout: `{"data":{"repository":{"mergeQueue":null,"pullRequest":{"state":"OPEN"}}}}`}},
		"head_repo": g.remote,
		"head_ref":  "refs/heads/windkraft/7",
	})
	g.start()
	g.srv.waitConns(1)
	check := newCheck(gen.MergePullRequest, "https://github.com/example/shop/pull/5")
	check.TaskID = taskID
	g.srv.send(check)
	if res := g.srv.waitCheck(check.CheckID); res.Outcome != wire.OutcomeOK {
		t.Fatalf("got %+v", res)
	}

	head := strings.TrimSpace(testutil.Git(t, g.remote, "rev-parse", "windkraft/7"))
	if head == old {
		t.Fatal("the branch was not rebased")
	}
	calls, err := readFile(filepath.Join(dir, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), `"--match-head-commit","`+head+`"`) {
		t.Fatalf("the merge does not name %s:\n%s", head, calls)
	}
	shas := strings.Fields(testutil.Git(t, g.remote, "rev-list", "main..windkraft/7"))
	if len(shas) != 2 {
		t.Fatalf("commits of the branch: %v", shas)
	}
	for _, sha := range shas {
		if !strings.Contains(testutil.Git(t, g.remote, "cat-file", "commit", sha), "\ngpgsig ") {
			t.Errorf("commit %s is not signed", sha)
		}
	}
}
