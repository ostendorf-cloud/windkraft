// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// FakeGH puts the fake gh of internal/runner/testdata/fakegh first on PATH. The
// script is JSON with the lists view, required, checks, merge, auth, runs,
// statuses, repo, graphql, compare and update: gh api graphql answers from
// graphql, gh api with a path that contains /compare/ from compare, a path with
// /actions/runs from runs, a path that ends in /status from statuses and any
// other path from repo. gh pr update-branch answers from update. Each
// call of that kind answers with the first step and drops it, except the last step of a
// list. FAKE_GH_DIR points at the returned directory, whose calls.log holds one
// JSON array of arguments per call. identity sets a git user in the global git
// configuration. The test must not run in parallel, because it sets the environment.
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
		key := filepath.Join(dir, "signing-key")
		if out, err := exec.CommandContext(t.Context(), "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil { //nolint:gosec // fixed arguments, a path of the test
			t.Fatalf("make a signing key: %v\n%s", err, out)
		}
		content = "[user]\n\tname = Test Owner\n\temail = owner@example.com\n\tsigningkey = " + filepath.ToSlash(key) + "\n[gpg]\n\tformat = ssh\n"
	}
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return dir
}

// WriteGHScript replaces the script of a fake gh while it runs.
func WriteGHScript(t *testing.T, dir string, script any) {
	t.Helper()
	data, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(dir, "state.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, "state.json")); err != nil {
		t.Fatal(err)
	}
}
