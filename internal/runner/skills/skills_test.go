// SPDX-License-Identifier: Elastic-2.0

package skills_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/skills"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestMain(m *testing.M) { testutil.Main(m) }

// remote is a bare repository on disk that stands in for the skills repository.
type remote struct {
	t    *testing.T
	seed string
	bare string
}

func skill(name, body string) string {
	return "---\nname: " + name + "\ndescription: A skill of the test.\n---\n\n" + body + "\n"
}

// newRemote creates a repository with the core skill and the skill of the
// implement step. It sets a git configuration for the test, so the test must
// not run in parallel.
func newRemote(t *testing.T) *remote {
	t.Helper()
	base := t.TempDir()
	config := filepath.Join(base, "gitconfig")
	content := "[user]\n\tname = Test\n\temail = test@example.com\n[commit]\n\tgpgsign = false\n[tag]\n\tgpgsign = false\n" +
		"[init]\n\tdefaultBranch = main\n[protocol \"file\"]\n\tallow = always\n"
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	r := &remote{t: t, seed: filepath.Join(base, "seed"), bare: filepath.Join(base, "remote.git")}
	for _, dir := range []string{r.seed, r.bare} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	testutil.Git(t, r.bare, "init", "--bare", "--quiet")
	testutil.Git(t, r.seed, "init", "--quiet", "-b", "main")
	r.write("skills/windkraft-core/SKILL.md", skill("windkraft-core", "The core rules."))
	r.write("skills/windkraft-implement/SKILL.md", skill("windkraft-implement", "Implement the plan."))
	return r
}

func (r *remote) write(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.seed, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// commit commits every change and pushes it. It returns the commit.
func (r *remote) commit(message string) string {
	r.t.Helper()
	testutil.Git(r.t, r.seed, "add", "--all")
	testutil.Git(r.t, r.seed, "commit", "--quiet", "-m", message)
	testutil.Git(r.t, r.seed, "push", "--quiet", r.bare, "main:main")
	return strings.TrimSpace(testutil.Git(r.t, r.seed, "rev-parse", "HEAD"))
}

func (r *remote) tag(name string) {
	r.t.Helper()
	testutil.Git(r.t, r.seed, "tag", name)
	testutil.Git(r.t, r.seed, "push", "--quiet", r.bare, "refs/tags/"+name)
}

func newWorkspace(t *testing.T) *workspace.Workspace {
	t.Helper()
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestFetchByCommit(t *testing.T) {
	r := newRemote(t)
	sha := r.commit("feat: skills")
	ws := newWorkspace(t)

	co, err := skills.Fetch(context.Background(), ws, r.bare, sha)
	if err != nil {
		t.Fatal(err)
	}
	if co.Commit != sha {
		t.Fatalf("commit %q, want %q", co.Commit, sha)
	}
	if !strings.HasPrefix(co.Dir, ws.Root()+string(os.PathSeparator)+"skills"+string(os.PathSeparator)) || filepath.Base(co.Dir) != sha {
		t.Fatalf("checkout at %q", co.Dir)
	}
	rules, err := skills.Resolve(co.Dir, []string{"windkraft-implement"})
	if err != nil {
		t.Fatal(err)
	}
	if rules.Core != "The core rules." {
		t.Fatalf("core %q", rules.Core)
	}
	if len(rules.Files) != 1 || !strings.HasSuffix(filepath.ToSlash(rules.Files[0]), "windkraft-implement/SKILL.md") || !filepath.IsAbs(rules.Files[0]) {
		t.Fatalf("files %v", rules.Files)
	}
	if os.Geteuid() != 0 {
		if err := os.WriteFile(rules.Files[0], []byte("changed"), 0o600); err == nil {
			t.Fatal("the checkout can be written")
		}
	}
}

func TestFetchByTag(t *testing.T) {
	r := newRemote(t)
	sha := r.commit("feat: skills")
	r.tag("v1.0.0")
	co, err := skills.Fetch(context.Background(), newWorkspace(t), r.bare, "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if co.Commit != sha || co.Warning != "" {
		t.Fatalf("commit %q warning %q, want %q", co.Commit, co.Warning, sha)
	}
}

func TestFetchUsesTheCheckoutWhenTheRemoteIsGone(t *testing.T) {
	r := newRemote(t)
	sha := r.commit("feat: skills")
	r.tag("v1.0.0")
	ws := newWorkspace(t)
	if _, err := skills.Fetch(context.Background(), ws, r.bare, sha); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Fetch(context.Background(), ws, r.bare, "v1.0.0"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(r.bare); err != nil {
		t.Fatal(err)
	}

	co, err := skills.Fetch(context.Background(), ws, r.bare, sha)
	if err != nil {
		t.Fatalf("a commit that was fetched needs no network: %v", err)
	}
	if co.Commit != sha || co.Warning != "" {
		t.Fatalf("checkout %+v", co)
	}
	co, err = skills.Fetch(context.Background(), ws, r.bare, "v1.0.0")
	if err != nil {
		t.Fatalf("a tag that was fetched falls back to the cache: %v", err)
	}
	if co.Commit != sha || co.Warning == "" {
		t.Fatalf("the fallback gave no warning: %+v", co)
	}
	// A tag that was never fetched has no cache.
	if _, err := skills.Fetch(context.Background(), ws, r.bare, "v9.9.9"); err == nil {
		t.Fatal("an unknown tag was accepted")
	}
}

func TestFetchRefusesWhatIsNeitherACommitNorATag(t *testing.T) {
	r := newRemote(t)
	r.commit("feat: skills")
	ws := newWorkspace(t)
	unknown := strings.Repeat("a", 40)
	for _, ref := range []string{"main", unknown, "", "-x", "a..b"} {
		_, err := skills.Fetch(context.Background(), ws, r.bare, ref)
		if err == nil {
			t.Errorf("ref %q was accepted", ref)
			continue
		}
		if !strings.Contains(err.Error(), r.bare) || !strings.Contains(err.Error(), ref) {
			t.Errorf("the error does not name the repository and the ref %q: %v", ref, err)
		}
	}
}

func TestFetchMovedTagFollowsTheRemote(t *testing.T) {
	r := newRemote(t)
	first := r.commit("feat: skills")
	r.tag("v1")
	ws := newWorkspace(t)
	if co, err := skills.Fetch(context.Background(), ws, r.bare, "v1"); err != nil || co.Commit != first {
		t.Fatalf("%+v %v", co, err)
	}
	r.write("skills/windkraft-implement/SKILL.md", skill("windkraft-implement", "Implement better."))
	second := r.commit("fix: skill")
	testutil.Git(t, r.seed, "tag", "-f", "v1")
	testutil.Git(t, r.seed, "push", "--quiet", "--force", r.bare, "refs/tags/v1")
	co, err := skills.Fetch(context.Background(), ws, r.bare, "v1")
	if err != nil || co.Commit != second {
		t.Fatalf("a moved tag: %+v %v", co, err)
	}
}

func TestResolveFailures(t *testing.T) {
	r := newRemote(t)
	sha := r.commit("feat: skills")
	ws := newWorkspace(t)
	co, err := skills.Fetch(context.Background(), ws, r.bare, sha)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Resolve(co.Dir, []string{"windkraft-missing"}); err == nil || !strings.Contains(err.Error(), "windkraft-missing") {
		t.Fatalf("a missing skill: %v", err)
	}

	// A second directory of the same name is no match.
	r.write("more/windkraft-implement/SKILL.md", skill("windkraft-implement", "Another."))
	dup := r.commit("feat: a duplicate")
	co, err = skills.Fetch(context.Background(), ws, r.bare, dup)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Resolve(co.Dir, []string{"windkraft-implement"}); err == nil || !strings.Contains(err.Error(), "2 times") {
		t.Fatalf("a duplicate skill: %v", err)
	}
}

func TestResolveRefusesALongCore(t *testing.T) {
	r := newRemote(t)
	r.write("skills/windkraft-core/SKILL.md", skill("windkraft-core", strings.Repeat("é", skills.MaxCoreChars)))
	ok := r.commit("feat: a core at the limit")
	ws := newWorkspace(t)
	co, err := skills.Fetch(context.Background(), ws, r.bare, ok)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Resolve(co.Dir, nil); err != nil {
		t.Fatalf("a core of %d characters: %v", skills.MaxCoreChars, err)
	}
	r.write("skills/windkraft-core/SKILL.md", skill("windkraft-core", strings.Repeat("é", skills.MaxCoreChars+1)))
	long := r.commit("feat: a core above the limit")
	co, err = skills.Fetch(context.Background(), ws, r.bare, long)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Resolve(co.Dir, nil); err == nil || !strings.Contains(err.Error(), "4000") {
		t.Fatalf("a long core: %v", err)
	}
}

func TestResolveWithoutACore(t *testing.T) {
	dir := t.TempDir()
	if _, err := skills.Resolve(dir, nil); err == nil || !strings.Contains(err.Error(), skills.CoreSkill) {
		t.Fatalf("no core: %v", err)
	}
}

func TestResolveSkipsGitAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a/windkraft-core/SKILL.md", skill("windkraft-core", "Core."))
	write(".git/windkraft-x/SKILL.md", "not a skill")
	write("outside/SKILL.md", "outside")
	if err := os.MkdirAll(filepath.Join(dir, "b", "windkraft-x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "outside", "SKILL.md"), filepath.Join(dir, "b", "windkraft-x", "SKILL.md")); err != nil {
		t.Skip("symlinks are not available")
	}
	if _, err := skills.Resolve(dir, []string{"windkraft-x"}); err == nil {
		t.Fatal("a skill in .git or behind a symlink was found")
	}
}

func TestBody(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"---\nname: x\n---\n\nText.\n":   "Text.",
		"No front matter.\n":             "No front matter.",
		"---\r\nname: x\r\n---\r\nA\r\n": "A",
		"---\nname: x\n---":              "",
	} {
		if got := skills.Body(in); got != want {
			t.Errorf("Body(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPruneKeepsTheNewestCheckouts(t *testing.T) {
	r := newRemote(t)
	ws := newWorkspace(t)
	var shas []string
	for i := range skills.KeepCheckouts + 2 {
		r.write("skills/windkraft-implement/SKILL.md", skill("windkraft-implement", strings.Repeat("x", i+1)))
		sha := r.commit("feat: version")
		co, err := skills.Fetch(context.Background(), ws, r.bare, sha)
		if err != nil {
			t.Fatal(err)
		}
		// The time of use decides, so make it differ.
		when := time.Now().Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(co.Dir+".ok", when, when); err != nil {
			t.Fatal(err)
		}
		shas = append(shas, sha)
	}
	skills.Prune(context.Background(), ws)
	base := filepath.Join(ws.Root(), "skills")
	entries, err := filepath.Glob(filepath.Join(base, "*", "*.ok"))
	if err != nil || len(entries) != skills.KeepCheckouts {
		t.Fatalf("%d checkouts left, want %d (%v)", len(entries), skills.KeepCheckouts, err)
	}
	for i, sha := range shas {
		dirs, _ := filepath.Glob(filepath.Join(base, "*", sha))
		if kept := len(dirs) == 1; kept != (i >= 2) {
			t.Errorf("checkout %d kept = %v", i, kept)
		}
	}
}
