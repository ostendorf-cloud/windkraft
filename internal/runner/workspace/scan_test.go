// SPDX-License-Identifier: Elastic-2.0

package workspace_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// Every fixture is built from two parts, so this file never holds what the
// push check refuses.
var fakeToken = "ghp_" + strings.Repeat("a1B2c3", 6)

const knownValue = "value-of-the-gh-login-of-the-test"

type branch struct {
	t        *testing.T
	ws       *workspace.Workspace
	id       uuid.UUID
	worktree string
	remote   string
}

func newBranch(t *testing.T) *branch {
	t.Helper()
	remote := testutil.GitRemote(t, "example", "shop")
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	p, err := ws.Prepare(context.Background(), input(id, 8))
	if err != nil {
		t.Fatal(err)
	}
	return &branch{t: t, ws: ws, id: id, worktree: p.Worktree, remote: remote}
}

func (b *branch) commit(message string, files map[string]string) {
	b.t.Helper()
	for name, content := range files {
		path := filepath.Join(b.worktree, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			b.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			b.t.Fatal(err)
		}
	}
	testutil.Git(b.t, b.worktree, "add", "--all")
	testutil.Git(b.t, b.worktree, "commit", "--quiet", "--allow-empty", "-m", message)
}

// push pushes and returns the findings of a refusal.
func (b *branch) push() []workspace.Finding {
	b.t.Helper()
	set := secrets.NewSet([]secrets.Known{{Value: knownValue, Source: secrets.GitHubLogin}})
	pushed, err := b.ws.Push(context.Background(), b.id, branchOf(8), "main", set)
	var refused *workspace.SecretError
	if errors.As(err, &refused) {
		if pushed {
			b.t.Error("a refused push counts as pushed")
		}
		for _, secret := range []string{fakeToken, knownValue} {
			if strings.Contains(err.Error(), secret) {
				b.t.Errorf("the error holds the value: %v", err)
			}
		}
		for _, say := range []string{"Rewrite the commit", "two parts"} {
			if !strings.Contains(err.Error(), say) {
				b.t.Errorf("the error does not say %q: %v", say, err)
			}
		}
		return refused.Findings
	}
	if err != nil {
		b.t.Fatal(err)
	}
	return nil
}

func one(t *testing.T, got []workspace.Finding, file string, source secrets.Source) workspace.Finding {
	t.Helper()
	if len(got) != 1 || got[0].File != file || got[0].Match.Source != source || len(got[0].Commit) != 40 {
		t.Fatalf("findings = %+v, want one in %q from %s", got, file, source)
	}
	return got[0]
}

func TestPushRefusesASecretInACommit(t *testing.T) {
	for name, c := range map[string]struct {
		message string
		files   map[string]string
		file    string
		source  secrets.Source
	}{
		"added line":     {"feat: x", map[string]string{"a/config file.txt": "token: " + fakeToken + "\n"}, "a/config file.txt", secrets.Pattern},
		"known value":    {"feat: x", map[string]string{"x.env": "T=" + knownValue}, "x.env", secrets.GitHubLogin},
		"message":        {"feat: use " + knownValue, nil, "", secrets.GitHubLogin},
		"empty file":     {"feat: x", map[string]string{fakeToken: ""}, "[secret removed: GitHub token]", secrets.Pattern},
		"binary":         {"feat: x", map[string]string{"blob.bin": "\x00\x01" + fakeToken + "\x00"}, "blob.bin", secrets.Pattern},
		"long line":      {"feat: x", map[string]string{"min.js": strings.Repeat("x ", 100_000) + fakeToken + "\n"}, "min.js", secrets.Pattern},
		"private key":    {"feat: x", map[string]string{"key": "-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat("abcd", 16) + "\n-----END " + "PRIVATE KEY-----\n"}, "key", secrets.Pattern},
		"looks like git": {"feat: x", map[string]string{"notes": "@@ -1 +1 @@\n+++ b/other\ndiff --git a/x b/x\n" + fakeToken + "\n"}, "notes", secrets.Pattern},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBranch(t)
			b.commit(c.message, c.files)
			one(t, b.push(), c.file, c.source)
		})
	}
}

func TestPushFindsASecretThatALaterCommitRemovedAndWorksAfterARewrite(t *testing.T) {
	b := newBranch(t)
	b.commit("feat: add", map[string]string{"a.txt": fakeToken + "\n"})
	b.commit("fix: remove", map[string]string{"a.txt": "clean\n"})
	f := one(t, b.push(), "a.txt", secrets.Pattern)
	if f.Published {
		t.Error("the commit is not on the remote")
	}

	testutil.Git(t, b.worktree, "reset", "--soft", "HEAD~2")
	b.commit("feat: add", nil)
	if got := b.push(); got != nil {
		t.Fatalf("after the rewrite: %+v", got)
	}
	if out := testutil.Git(t, b.remote, "log", "--format=%s", "-1", branchOf(8)); strings.TrimSpace(out) != "feat: add" {
		t.Fatalf("remote has %q", out)
	}
}

func TestPushLetsAnOldFixtureOfTheDefaultBranchPass(t *testing.T) {
	b := newBranch(t)
	// The default branch got a fixture, and the task branch stands on it.
	b.commit("test: fixture", map[string]string{"fixture.txt": fakeToken + "\nsecond\n"})
	testutil.Git(t, b.worktree, "push", "--quiet", "origin", "HEAD:main")
	testutil.Git(t, b.worktree, "fetch", "--quiet", "origin")
	testutil.Git(t, b.worktree, "mv", "fixture.txt", "moved.txt")
	b.commit("refactor: move", map[string]string{"moved.txt": fakeToken + "\nsecond\nthird\n"})
	if got := b.push(); got != nil {
		t.Fatalf("findings = %+v", got)
	}
}

func TestPushSaysThatACommitTheAgentPushedIsOnGitHub(t *testing.T) {
	b := newBranch(t)
	b.commit("feat: add", map[string]string{"a.txt": fakeToken + "\n"})
	testutil.Git(t, b.worktree, "push", "--quiet", "origin", branchOf(8))
	if f := one(t, b.push(), "a.txt", secrets.Pattern); !f.Published {
		t.Error("the commit is on the remote")
	}
}

func TestPushCheckDoesNotDependOnTheSettingsOfGit(t *testing.T) {
	b := newBranch(t)
	for _, setting := range [][2]string{
		{"diff.external", "true"},
		{"diff.noprefix", "true"},
		{"diff.mnemonicPrefix", "true"},
		{"color.ui", "always"},
		{"color.diff", "always"},
		{"log.showSignature", "true"},
		{"log.decorate", "full"},
		{"diff.submodule", "log"},
		{"diff.hide.textconv", "true"},
		{"diff.context", "5"},
		{"log.diffMerges", "off"},
	} {
		testutil.Git(t, b.worktree, "config", setting[0], setting[1])
	}
	b.commit("feat: add", map[string]string{".gitattributes": "*.txt diff=hide\n*.dat -diff\n", "a.txt": fakeToken + "\n", "b.dat": knownValue + "\n"})
	got := b.push()
	if len(got) != 2 {
		t.Fatalf("findings = %+v", got)
	}
}

func TestPushReadsWhatAMergeAdded(t *testing.T) {
	b := newBranch(t)
	testutil.Git(t, b.worktree, "branch", "side")
	b.commit("feat: ours", map[string]string{"a.txt": "a\n"})
	testutil.Git(t, b.worktree, "switch", "--quiet", "side")
	b.commit("feat: theirs", map[string]string{"b.txt": "b\n"})
	testutil.Git(t, b.worktree, "switch", "--quiet", branchOf(8))
	testutil.Git(t, b.worktree, "merge", "--quiet", "--no-commit", "side")
	b.commit("chore: merge", map[string]string{"a.txt": "a\n" + fakeToken + "\n"})
	one(t, b.push(), "a.txt", secrets.Pattern)
}

func TestPushFailsWhenTheCheckFails(t *testing.T) {
	b := newBranch(t)
	b.commit("feat: add", map[string]string{"a.txt": "a\n"})
	testutil.Git(t, filepath.Join(b.ws.Root(), "mirrors", "example__shop"), "config", "diff.orderFile", "/does/not/exist")
	if _, err := b.ws.Push(context.Background(), b.id, branchOf(8), "main", nil); err == nil {
		t.Fatal("the push went through without the check")
	}
}

func TestPushReadsARootCommitWithAnySettingOfGit(t *testing.T) {
	b := newBranch(t)
	testutil.Git(t, b.worktree, "config", "log.showRoot", "false")
	// A task branch with a history of its own: its first commit has no parent.
	testutil.Git(t, b.worktree, "switch", "--quiet", "--orphan", "fresh")
	b.commit("feat: start over", map[string]string{"a.txt": fakeToken + "\n"})
	testutil.Git(t, b.worktree, "branch", "--quiet", "-M", branchOf(8))
	one(t, b.push(), "a.txt", secrets.Pattern)
}

func TestPushWithoutAKnownDefaultBranchReadsWhatIsOnNoRemoteBranch(t *testing.T) {
	b := newBranch(t)
	// A fixture that a remote branch holds already is not read again.
	b.commit("test: old fixture", map[string]string{"old.txt": fakeToken + "\n"})
	testutil.Git(t, b.worktree, "push", "--quiet", "origin", "HEAD:refs/heads/elsewhere")
	b.commit("feat: add", map[string]string{"new.txt": knownValue + "\n"})

	set := secrets.NewSet([]secrets.Known{{Value: knownValue, Source: secrets.GitHubLogin}})
	_, err := b.ws.Push(context.Background(), b.id, branchOf(8), "", set)
	var refused *workspace.SecretError
	if !errors.As(err, &refused) {
		t.Fatalf("push = %v, want a refusal", err)
	}
	one(t, refused.Findings, "new.txt", secrets.GitHubLogin)
}
