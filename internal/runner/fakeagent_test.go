// SPDX-License-Identifier: Elastic-2.0

package runner_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
			cmd.Env = append(append(os.Environ(), env...), "WINDKRAFT_BRIEF_FILE="+brief, "WINDKRAFT_RESULT_FILE="+result, "FAKE_AGENT_ROOT="+work)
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

// Without FAKE_AGENT_ROOT, or in a folder outside it, the fake agent was started by hand: it must
// not commit to the repository it stands in.
func TestFakeAgentRefusesAFolderNoTestMadeForIt(t *testing.T) {
	t.Parallel()
	bin := testutil.BuildTool(t, "fakeagent")
	for name, root := range map[string]string{"no folder named": "", "another folder named": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, env := testutil.GitRemoteEnv(t, "acme", "widgets")
			repo, run := t.TempDir(), t.TempDir()
			testutil.GitEnv(t, env, repo, "init", "--quiet")
			testutil.GitEnv(t, env, repo, "commit", "--quiet", "--allow-empty", "-m", "chore: seed")
			head := testutil.GitEnv(t, env, repo, "rev-parse", "HEAD")
			brief, result := filepath.Join(run, "brief.md"), filepath.Join(run, "result.json")
			if err := os.WriteFile(brief, []byte("mode=ok\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			cmd := exec.CommandContext(t.Context(), bin) //nolint:gosec // the fake agent of the test
			cmd.Dir = repo
			cmd.Env = append(append(os.Environ(), env...), "WINDKRAFT_BRIEF_FILE="+brief, "WINDKRAFT_RESULT_FILE="+result, "FAKE_AGENT_ROOT="+root)
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "FAKE_AGENT_ROOT") {
				t.Errorf("the fake agent did not refuse: %v\n%s", err, out)
			}

			if got := testutil.GitEnv(t, env, repo, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved from %s to %s", head, got)
			}
			if _, err := os.Stat(result); !os.IsNotExist(err) {
				t.Errorf("a result was written: %v", err)
			}
		})
	}
}

// Two slots start two agents at the same time: each takes an entry of its own and keeps its brief.
func TestFakeAgentsThatStartTogetherTakeEntriesOfTheirOwn(t *testing.T) {
	t.Parallel()
	const agents = 40
	bin := testutil.BuildTool(t, "fakeagent")
	dir, root := t.TempDir(), t.TempDir()
	var queue []map[string]string
	for i := range agents {
		queue = append(queue, map[string]string{"mode": "ok_no_commit", "result": fmt.Sprintf("entry %d", i)})
	}
	if err := os.WriteFile(filepath.Join(dir, "queue.json"), []byte(mustJSON(queue)), 0o600); err != nil {
		t.Fatal(err)
	}
	var cmds []*exec.Cmd
	for i := range agents {
		brief := filepath.Join(root, fmt.Sprintf("brief-%d.md", i))
		if err := os.WriteFile(brief, fmt.Appendf(nil, "agent %d\n", i), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), bin) //nolint:gosec // the fake agent of the test
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "FAKE_AGENT_DIR="+dir, "FAKE_AGENT_ROOT="+root, "WINDKRAFT_BRIEF_FILE="+brief,
			"WINDKRAFT_RESULT_FILE="+filepath.Join(root, fmt.Sprintf("result-%d", i)))
		cmd.Stdout = &bytes.Buffer{}
		cmds = append(cmds, cmd)
	}
	for _, cmd := range cmds {
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
	}
	for i, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Errorf("agent %d: %v\n%s", i, err, cmd.Stdout)
		}
	}

	distinct := func(pattern string) int {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		contents := map[string]bool{}
		for _, file := range files {
			data, err := os.ReadFile(file) //nolint:gosec // a file of this test
			if err != nil {
				t.Fatal(err)
			}
			contents[string(data)] = true
		}
		return len(contents)
	}
	if got := distinct(filepath.Join(root, "result-*")); got != agents {
		t.Errorf("%d agents took %d different entries", agents, got)
	}
	if got := distinct(filepath.Join(dir, "brief-*.txt")); got != agents {
		t.Errorf("%d agents kept %d briefs", agents, got)
	}
}
