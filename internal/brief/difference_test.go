// SPDX-License-Identifier: Elastic-2.0

package brief_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// The commands of the section on the difference, run by a shell on a repository,
// show what git range-diff alone calls equal or loses.
func TestBriefCommandsShowWhatChangedSinceTheReview(t *testing.T) {
	// Two jobs with the same lines, so the guard moves without a change around it.
	const steps = "    a: 1\n    b: 2\n    c: 3\n    d: 4\n    e: 5\n    f: 6\n"
	jobs := func(guarded string) string {
		file := "jobs:\n"
		for _, name := range []string{"test", "deploy"} {
			job := steps
			if name == guarded {
				job = strings.Replace(job, "    c: 3\n", "    c: 3\n    guard: on\n", 1)
			}
			file += "  " + name + ":\n" + job
		}
		return file
	}

	tests := []struct {
		name string
		// main changes the default branch after the review, repair the branch
		// after its rebase.
		main, repair map[string]string
		want         []string
		unwanted     []string
	}{
		{
			name:     "a clean rebase",
			main:     map[string]string{"other": "new\n"},
			unwanted: []string{"diff --git"},
		},
		{
			name:   "a moved line and other content of binary files",
			main:   map[string]string{"other": "new\n"},
			repair: map[string]string{"jobs.yaml": jobs("test"), "image": "\x00other", "deps.lock": "other\n"},
			want: []string{
				" = 1:", "+    guard: on", "-    guard: on",
				"Binary files a/image and b/image differ", "Binary files a/deps.lock and b/deps.lock differ",
			},
		},
		{
			// The replay keeps the file of the default branch, and so does the
			// branch: only the list of conflicts names it.
			name:   "a binary conflict resolved for the default branch",
			main:   map[string]string{"image": "\x00main"},
			repair: map[string]string{"image": "\x00main"},
			want:   []string{"CONFLICT", "\nimage\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.GitRemote(t, "example", "shop")
			work := filepath.Join(t.TempDir(), "shop")
			testutil.Git(t, ".", "clone", "--quiet", "https://github.com/example/shop", work)
			commit := func(files map[string]string) {
				for name, content := range files {
					if err := os.WriteFile(filepath.Join(work, name), []byte(content), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				testutil.Git(t, work, "add", "--all")
				testutil.Git(t, work, "commit", "--quiet", "--allow-empty", "--message", "change")
			}
			commit(map[string]string{"jobs.yaml": jobs(""), "image": "\x00base", "deps.lock": "base\n", ".gitattributes": "*.lock -diff\n"})
			testutil.Git(t, work, "push", "--quiet", "origin", "HEAD:main")
			testutil.Git(t, work, "switch", "--quiet", "--create", "task")
			commit(map[string]string{"jobs.yaml": jobs("deploy"), "image": "\x00task", "deps.lock": "task\n"})
			reviewed := strings.TrimSpace(testutil.Git(t, work, "rev-parse", "HEAD"))
			testutil.Git(t, work, "push", "--quiet", "origin", "task")

			testutil.Git(t, work, "switch", "--quiet", "--detach", "origin/main")
			commit(tt.main)
			testutil.Git(t, work, "push", "--quiet", "origin", "HEAD:main")
			testutil.Git(t, work, "switch", "--quiet", "task")
			// On a conflict "theirs" is the commit of the task.
			testutil.Git(t, work, "rebase", "--quiet", "--strategy-option=theirs", "origin/main")
			if tt.repair != nil {
				commit(tt.repair)
				testutil.Git(t, work, "reset", "--quiet", "--soft", "HEAD~2")
				testutil.Git(t, work, "commit", "--quiet", "--message", "change")
			}

			in := input()
			in.DefaultBranch = "main"
			in.Reviewed = &brief.ReviewedChange{From: reviewed, To: strings.TrimSpace(testutil.Git(t, work, "rev-parse", "HEAD"))}
			block := regexp.MustCompile("(?s)# Review the difference only\n.*?```sh\n(.*?)```").FindStringSubmatch(build(t, in))
			if block == nil {
				t.Fatal("the brief has no commands on the difference")
			}
			cmd := exec.CommandContext(t.Context(), "sh", "-c", block[1]) //nolint:gosec // the commands of the brief under test
			cmd.Dir = work
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("the commands of the brief: %v\n%s", err, out)
			}
			for _, want := range tt.want {
				if !strings.Contains(string(out), want) {
					t.Errorf("the output lacks %q:\n%s", want, out)
				}
			}
			for _, unwanted := range tt.unwanted {
				if strings.Contains(string(out), unwanted) {
					t.Errorf("the output holds %q:\n%s", unwanted, out)
				}
			}
		})
	}
}
