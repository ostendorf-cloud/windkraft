// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
)

func TestSignInRunsTheProgramWithTheLoginDirectoryOfTheAccount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake program is a shell script")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENAI_API_KEY", "sk-of-the-runner")
	t.Setenv(config.Prefix+"TOKEN", "token-of-the-runner")
	t.Setenv(config.Prefix+"SERVER", "https://windkraft.example")
	program := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\nif [ -n \"$FAKE_EMPTY\" ]; then echo '{}'; else echo '{\"OPENAI_API_KEY\":\"synthetic\"}'; fi > \"$CODEX_HOME/auth.json\"\necho \"args=$* key=${OPENAI_API_KEY:-none} runner=$(env | grep -c ^WINDKRAFT_RUNNER_)\"\nexit ${FAKE_EXIT:-0}\n"
	if err := os.WriteFile(program, []byte(script), 0o700); err != nil { //nolint:gosec // a test program
		t.Fatal(err)
	}
	lookup := func(name string) (string, bool) {
		if name == config.Prefix+"CODEX_BINARY" {
			return program, true
		}
		return "", false
	}
	run := func(args ...string) (int, string) {
		var out, errs bytes.Buffer
		code := execute(t.Context(), args, &out, &errs, lookup)
		return code, out.String() + errs.String()
	}

	code, out := run("sign-in", "codex", "work-2")
	dir := filepath.Join(home, ".windkraft-accounts", "codex", "work-2")
	want := "args=login --device-auth key=none runner=0"
	if code != 0 || !strings.Contains(out, want) {
		t.Fatalf("exit %d, output %q, want %q", code, out, want)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the login directory: %v %v", info, err)
	}

	if info, err := os.Stat(filepath.Join(dir, "auth.json")); err != nil || info.Size() == 0 {
		t.Error("account did not receive login")
	}
	t.Setenv("FAKE_EMPTY", "yes")
	if code, _ := run("sign-in", "codex", "work-2"); code == 0 {
		t.Error("accepted a tokenless login")
	}
	if info, err := os.Stat(filepath.Join(dir, "auth.json")); err != nil || info.Size() <= 3 {
		t.Error("lost the original login")
	}
	t.Setenv("FAKE_EXIT", "7")
	if code, out := run("sign-in", "codex", "work-2"); code != 7 {
		t.Errorf("exit %d, want the one of the program: %s", code, out)
	}
	for _, args := range [][]string{{"sign-in", "antigravity", "work-2"}, {"sign-in", "codex", "../escape"}} {
		if code, out := run(args...); code != 1 {
			t.Errorf("%v: exit %d, want 1: %s", args, code, out)
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".windkraft-accounts", "escape")); err == nil {
		t.Error("a name made a directory outside the program")
	}
}
