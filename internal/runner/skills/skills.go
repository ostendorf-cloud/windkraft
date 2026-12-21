// SPDX-License-Identifier: Elastic-2.0

// Package skills gives a run its rules. The runner keeps a bare clone of the
// skills repository per address, fetches the pin of the run into it (a commit
// or a tag, never a branch), checks the commit out with read-only files and finds the
// skills of the step in that checkout.
package skills

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// Names of the skill files and of the core skill.
const (
	SkillFile = "SKILL.md"
	CoreSkill = "windkraft-core"
)

// MaxCoreChars is the longest body the core skill may have.
const MaxCoreChars = 4000

// KeepCheckouts is how many checkouts of a repository Prune keeps.
const KeepCheckouts = 5

// Checkout is a checkout of the skills repository at one commit.
type Checkout struct {
	// Dir is the absolute directory of the checkout.
	Dir string
	// Commit is the resolved commit, 40 hexadecimal characters.
	Commit string
	// Warning is set when the tag could not be fetched and the cached tag was used.
	Warning string
}

func baseDir(ws *workspace.Workspace, url string) (string, error) {
	sum := sha256.Sum256([]byte(url))
	return workspace.SafeJoin(ws.Root(), "skills", hex.EncodeToString(sum[:]))
}

// Fetch checks the skills repository out at the pin and returns the checkout.
//
// The clone lies in `<root>/skills/<sha256 of the url>/repo`, the checkout of a
// commit in `<root>/skills/<sha256 of the url>/<commit>/`. A checkout of a
// commit that exists is used again without the network. A tag is fetched
// every time, since it may have moved, and a failed fetch falls back to the
// tag the clone has, with a warning. Any other failure names the address and
// the ref.
func Fetch(ctx context.Context, ws *workspace.Workspace, url, ref string) (Checkout, error) {
	co, err := fetch(ctx, ws, url, ref)
	if err != nil {
		return Checkout{}, fmt.Errorf("skills repository %s at %s: %w", url, ref, err)
	}
	return co, nil
}

func fetch(ctx context.Context, ws *workspace.Workspace, url, ref string) (Checkout, error) {
	if !wire.ValidSkillsRef(ref) {
		return Checkout{}, errors.New("the ref is neither a commit nor a tag")
	}
	base, err := baseDir(ws, url)
	if err != nil {
		return Checkout{}, err
	}
	defer ws.Lock("skills-" + filepath.Base(base))()

	if wire.IsCommit(ref) {
		if co, ok := existing(base, ref); ok {
			return co, nil
		}
	}
	repo := filepath.Join(base, "repo")
	if err := ensureRepo(ctx, ws, repo, url); err != nil {
		return Checkout{}, err
	}

	warning := ""
	var target string
	if wire.IsCommit(ref) {
		if err := ws.Git(ctx, workspace.FetchTimeout, repo, "fetch", "--quiet", "--no-tags", "--", "origin", ref); err != nil {
			return Checkout{}, fmt.Errorf("fetch the commit: %w", err)
		}
		target = ref
	} else {
		tag := "refs/tags/" + ref
		if err := ws.Git(ctx, workspace.FetchTimeout, repo, "fetch", "--quiet", "--no-tags", "--", "origin", "+"+tag+":"+tag); err != nil {
			if _, cacheErr := ws.GitOutput(ctx, workspace.QuickTimeout, repo, "rev-parse", "--verify", "--quiet", tag+"^{commit}"); cacheErr != nil {
				return Checkout{}, fmt.Errorf("fetch the tag: %w", err)
			}
			warning = "the tag could not be fetched, the cached tag is used: " + firstLine(err.Error())
		}
		target = tag
	}
	out, err := ws.GitOutput(ctx, workspace.QuickTimeout, repo, "rev-parse", "--verify", "--quiet", target+"^{commit}")
	if err != nil {
		return Checkout{}, fmt.Errorf("resolve the ref: %w", err)
	}
	commit := strings.TrimSpace(out)
	if !wire.IsCommit(commit) {
		return Checkout{}, errors.New("the ref does not resolve to a commit")
	}
	if wire.IsCommit(ref) && commit != ref {
		return Checkout{}, errors.New("the commit resolves to another commit")
	}
	if co, ok := existing(base, commit); ok {
		co.Warning = warning
		return co, nil
	}
	co, err := checkout(ctx, ws, base, repo, commit)
	if err != nil {
		return Checkout{}, err
	}
	co.Warning = warning
	return co, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// existing returns the finished checkout of a commit and marks it as used now.
func existing(base, commit string) (Checkout, bool) {
	marker := filepath.Join(base, commit+".ok")
	if _, err := os.Stat(marker); err != nil {
		return Checkout{}, false
	}
	dir := filepath.Join(base, commit)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return Checkout{}, false
	}
	now := time.Now()
	_ = os.Chtimes(marker, now, now)
	return Checkout{Dir: dir, Commit: commit}, true
}

func ensureRepo(ctx context.Context, ws *workspace.Workspace, repo, url string) error {
	if _, err := os.Stat(filepath.Join(repo, "HEAD")); err != nil {
		if err := os.MkdirAll(repo, 0o700); err != nil {
			return fmt.Errorf("create the clone directory: %w", err)
		}
		if err := ws.Git(ctx, workspace.QuickTimeout, repo, "init", "--bare", "--quiet"); err != nil {
			return err
		}
		return ws.Git(ctx, workspace.QuickTimeout, repo, "remote", "add", "--", "origin", url)
	}
	return ws.Git(ctx, workspace.QuickTimeout, repo, "remote", "set-url", "--", "origin", url)
}

// checkout makes the checkout of a commit read-only. A directory left by an
// earlier start that did not finish is removed first.
func checkout(ctx context.Context, ws *workspace.Workspace, base, repo, commit string) (Checkout, error) {
	dir := filepath.Join(base, commit)
	remove(ctx, ws, repo, dir)
	if err := ws.Git(ctx, workspace.QuickTimeout, repo, "worktree", "add", "--detach", "--quiet", "--", dir, commit); err != nil {
		remove(ctx, ws, repo, dir)
		return Checkout{}, fmt.Errorf("check the commit out: %w", err)
	}
	if err := readOnly(dir); err != nil {
		remove(ctx, ws, repo, dir)
		return Checkout{}, fmt.Errorf("make the checkout read-only: %w", err)
	}
	marker := filepath.Join(base, commit+".ok")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		remove(ctx, ws, repo, dir)
		return Checkout{}, fmt.Errorf("mark the checkout as finished: %w", err)
	}
	return Checkout{Dir: dir, Commit: commit}, nil
}

// remove deletes a checkout, also one that git lost track of.
func remove(ctx context.Context, ws *workspace.Workspace, repo, dir string) {
	_ = ws.Git(ctx, workspace.QuickTimeout, repo, "worktree", "remove", "--force", "--", dir)
	_ = os.RemoveAll(dir)
	_ = ws.Git(ctx, workspace.QuickTimeout, repo, "worktree", "prune")
}

// readOnly takes the write permission from every file below dir, so an agent
// that edits a skill by mistake fails. A directory stays writable: the owner
// can remove the checkout with any tool, and the runner removes it when it is
// old.
func readOnly(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			return os.Chmod(path, 0o444) //nolint:gosec // Read-only on purpose: the checkout is a cache that no run changes.
		}
		return nil
	})
}

// Rules are the skills a run found in a checkout.
type Rules struct {
	// Core is the body of the core skill, without its front matter.
	Core string
	// Files are the absolute paths of the skill files of the step, in the order of the names.
	Files []string
}

// Resolve finds the core skill and the named skills in a checkout. A skill is
// the directory of that name that holds a SKILL.md, anywhere below dir except
// in `.git`. Each name must match exactly once. The body of the core skill
// has at most MaxCoreChars characters.
func Resolve(dir string, names []string) (Rules, error) {
	want := slices.Clone(names)
	if !slices.Contains(want, CoreSkill) {
		want = append(want, CoreSkill)
	}
	found := map[string][]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && slices.Contains(want, d.Name()) {
			file := filepath.Join(path, SkillFile)
			if st, err := os.Lstat(file); err == nil && st.Mode().IsRegular() {
				found[d.Name()] = append(found[d.Name()], file)
			}
		}
		return nil
	})
	if err != nil {
		return Rules{}, fmt.Errorf("read the skills: %w", err)
	}
	pick := func(name string) (string, error) {
		switch files := found[name]; len(files) {
		case 0:
			return "", fmt.Errorf("the skill %q is not in the repository", name)
		case 1:
			return files[0], nil
		default:
			return "", fmt.Errorf("the skill %q exists %d times in the repository", name, len(files))
		}
	}
	var rules Rules
	coreFile, err := pick(CoreSkill)
	if err != nil {
		return Rules{}, err
	}
	raw, err := os.ReadFile(coreFile) //nolint:gosec // The path is a regular file found in the checkout.
	if err != nil {
		return Rules{}, fmt.Errorf("read the skill %q: %w", CoreSkill, err)
	}
	rules.Core = Body(string(raw))
	if n := utf8.RuneCountInString(rules.Core); n > MaxCoreChars {
		return Rules{}, fmt.Errorf("the skill %q has %d characters, at most %d are allowed", CoreSkill, n, MaxCoreChars)
	}
	for _, name := range names {
		file, err := pick(name)
		if err != nil {
			return Rules{}, err
		}
		if !slices.Contains(rules.Files, file) {
			rules.Files = append(rules.Files, file)
		}
	}
	return rules, nil
}

// Body returns the text of a skill file below its front matter, trimmed.
func Body(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		if _, after, found := strings.Cut(rest, "\n---\n"); found {
			text = after
		} else if strings.HasSuffix(rest, "\n---") {
			text = ""
		}
	}
	return strings.TrimSpace(text)
}

// Prune removes the checkouts of every skills repository but the newest
// KeepCheckouts, by the time they were last used. It is called while the runner
// cleans up, and a failure of one removal is not an error.
func Prune(ctx context.Context, ws *workspace.Workspace) {
	root := filepath.Join(ws.Root(), "skills")
	bases, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, b := range bases {
		if !b.IsDir() {
			continue
		}
		pruneOne(ctx, ws, filepath.Join(root, b.Name()))
	}
}

func pruneOne(ctx context.Context, ws *workspace.Workspace, base string) {
	defer ws.Lock("skills-" + filepath.Base(base))()
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	type used struct {
		commit string
		at     time.Time
	}
	var all []used
	for _, e := range entries {
		commit, ok := strings.CutSuffix(e.Name(), ".ok")
		if !ok || !wire.IsCommit(commit) {
			continue
		}
		if info, err := e.Info(); err == nil {
			all = append(all, used{commit, info.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b used) int { return b.at.Compare(a.at) })
	if len(all) <= KeepCheckouts {
		return
	}
	repo := filepath.Join(base, "repo")
	for _, old := range all[KeepCheckouts:] {
		_ = os.Remove(filepath.Join(base, old.commit+".ok"))
		remove(ctx, ws, repo, filepath.Join(base, old.commit))
	}
}
