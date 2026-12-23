// SPDX-License-Identifier: Elastic-2.0

package runner_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// A turn of an initiative works in a folder that is not a repository. With the temporary folder
// inside a checkout, git would take that checkout: the fake agent must leave it alone.
func TestFakeAgentLeavesASurroundingRepositoryAlone(t *testing.T) {
	t.Parallel()
	bin := testutil.BuildTool(t, "fakeagent")
	for _, mode := range []string{"ok", "leak_commit"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			_, env := testutil.GitRemoteEnv(t, "acme", "widgets")
			repo := t.TempDir()
			testutil.GitEnv(t, env, repo, "init", "--quiet")
			testutil.GitEnv(t, env, repo, "commit", "--quiet", "--allow-empty", "-m", "chore: seed")
			head := testutil.GitEnv(t, env, repo, "rev-parse", "HEAD")
			work := filepath.Join(repo, "work")
			if err := os.Mkdir(work, 0o700); err != nil {
				t.Fatal(err)
			}
			run := t.TempDir()
			brief, result := filepath.Join(run, "brief.md"), filepath.Join(run, "out", "result.json")
			if err := os.Mkdir(filepath.Dir(result), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(brief, []byte("mode="+mode+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			cmd := exec.CommandContext(t.Context(), bin) //nolint:gosec // the fake agent of the test
			cmd.Dir = work
			cmd.Env = append(append(os.Environ(), env...), "WINDKRAFT_BRIEF_FILE="+brief, "WINDKRAFT_RESULT_FILE="+result)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fake agent: %v\n%s", err, out)
			}

			if _, err := os.Stat(result); err != nil {
				t.Errorf("no result: %v", err)
			}
			if got := testutil.GitEnv(t, env, repo, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved from %s to %s", head, got)
			}
			if staged := testutil.GitEnv(t, env, repo, "diff", "--cached", "--name-only"); staged != "" {
				t.Errorf("staged in the surrounding repository: %s", staged)
			}
		})
	}
}
