// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"os/exec"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

// Only Windows refuses to replace an open file, so only there can this test
// fail on a script that is opened or replaced without os.Root.
func TestGHScriptIsReplacedWhileOpen(t *testing.T) {
	views := func(out ...string) any {
		steps := make([]map[string]string, len(out))
		for i, s := range out {
			steps[i] = map[string]string{"stdout": s}
		}
		return map[string]any{"view": steps}
	}
	dir := FakeGH(t, views("old"), false)
	// hold keeps the script open, as a running fake gh does. The file closes
	// before the directory is removed, which Windows needs.
	hold := func() {
		t.Helper()
		f, err := OpenGHScript(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
	}

	hold()
	WriteGHScript(t, dir, views("first", "second"))

	// The first call drops a step, so the fake gh replaces the script too.
	hold()
	for i, want := range []string{"first", "second", "second"} {
		out, err := exec.CommandContext(t.Context(), "gh", "pr", "view").CombinedOutput()
		if err != nil {
			t.Fatalf("call %d: %v\n%s", i+1, err, out)
		}
		if string(out) != want {
			t.Errorf("call %d answered %q, want %q", i+1, out, want)
		}
	}
}
