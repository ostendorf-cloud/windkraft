// SPDX-License-Identifier: Elastic-2.0

package boundary_test

import (
	"strings"
	"syscall"
	"testing"

	"github.com/creack/pty"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
)

// A runner started by hand has a terminal. Only a command with a pseudo terminal
// of its own has a controlling terminal in its box.
func TestOnlyABoxWithItsOwnTerminalHasATerminal(t *testing.T) {
	t.Parallel()
	sandbox := realBox(t)
	for terminal, want := range map[bool]string{false: "none", true: "terminal"} {
		ptmx, tty, err := pty.Open()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = ptmx.Close(), tty.Close() })
		cmd, err := sandbox.Command(t.Context(), boundary.Box{Terminal: terminal, Dir: "/", Env: []string{"PATH=/usr/bin:/bin"}},
			"/bin/sh", "-c", "if (: </dev/tty) 2>/dev/null; then echo terminal; else echo none; fi")
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		cmd.Stdin, cmd.Stdout = tty, &out
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmd.Started()
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		cmd.Close()
		if got := strings.TrimSpace(out.String()); got != want {
			t.Errorf("Terminal %v: %q, want %q", terminal, got, want)
		}
	}
}
