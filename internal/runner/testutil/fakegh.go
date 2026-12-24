// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// FakeGH puts the fake gh of internal/runner/testdata/fakegh first on PATH. The
// script is JSON with the lists view, required, checks, merge, auth, runs,
// statuses, repo, edit, graphql, compare, rules, branch, run_list, run_jobs and run_log,
// and the strings head_repo and
// head_ref whose commit replaces @HEAD@ in an answer: gh api with PATCH answers
// from edit, gh api graphql from graphql, gh api with a path that contains
// /compare/ from compare, a path that contains /rules/branches/ from rules (no
// rule without one), a path that ends in /code-scanning/alerts from alerts (no
// alert without one), another with /branches/ from branch (no protection without
// one), a path with /actions/runs from runs (no run without
// one), one workflow run from run, a path that ends in /jobs from jobs or in
// /rerun-failed-jobs from rerun, a path that ends in /status from statuses and
// any other path from repo. gh run list answers from run_list, gh run view with
// --log-failed from run_log and any other gh run view from run_jobs. Each
// call of that kind answers with the first step and drops it, except the last step of a
// list. FAKE_GH_DIR points at the returned directory, whose calls.log holds one
// JSON array of arguments per call. identity sets a git user in the global git
// configuration. Git looks for a repository in no folder above the temporary
// one, so a command that runs there reads no identity of a repository around it.
// The test must not run in parallel, because it sets the environment.
func FakeGH(t *testing.T, script any, identity bool) string {
	t.Helper()
	dir := t.TempDir()
	WriteGHScript(t, dir, script)
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	InstallTool(t, BuildTool(t, "fakegh"), bin, "gh")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_GH_DIR", dir)
	config := filepath.Join(dir, "gitconfig")
	content := ""
	if identity {
		// The host preflight signs a commit, so the identity comes with a key.
		key := SigningKey(t, dir)
		content = "[user]\n\tname = Test Owner\n\temail = owner@example.com\n\tsigningkey = " + filepath.ToSlash(key) + "\n[gpg]\n\tformat = ssh\n"
	}
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// The parent, because git ignores a ceiling that equals the folder it starts in. Clean first:
	// TMPDIR of macOS ends in a separator, and Dir would return the folder itself.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.ToSlash(filepath.Dir(filepath.Clean(os.TempDir()))))
	return dir
}

// WriteGHScript replaces the script of a fake gh while it runs.
func WriteGHScript(t *testing.T, dir string, script any) {
	t.Helper()
	data, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	if err := ReplaceGHScript(dir, "state.json.tmp", data); err != nil {
		t.Fatal(err)
	}
}
