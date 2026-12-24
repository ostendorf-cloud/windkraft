// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// echoes tells whether the terminal shows what is typed.
func echoes(t *testing.T, f *os.File) bool {
	t.Helper()
	state, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS) //nolint:gosec // A file descriptor fits an int.
	if err != nil {
		t.Fatal(err)
	}
	return state.Lflag&unix.ECHO != 0
}

func waitForNoEcho(t *testing.T, f *os.File) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for echoes(t, f) {
		if time.Now().After(deadline) {
			t.Fatal("the terminal still shows what is typed")
		}
		<-time.After(10 * time.Millisecond)
	}
}

func TestContextCreateOnATerminal(t *testing.T) {
	t.Parallel()
	for _, cancelIt := range []bool{false, true} {
		name := map[bool]string{false: "the token is typed", true: "Ctrl-C"}[cancelIt]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env, dir := configHome(t)
			ptmx, tty, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ptmx.Close(); _ = tty.Close() })
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var out, errOut bytes.Buffer
			done := make(chan int, 1)
			go func() {
				lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
				done <- execute(ctx, []string{"context", "create", "prod", "--server", "https://api.example.com"}, tty, &out, &errOut, lookup)
			}()
			waitForNoEcho(t, tty)
			want := 0
			if cancelIt {
				cancel()
				want = exitFailed
			} else if _, err := ptmx.WriteString(secret + "\n"); err != nil {
				t.Fatal(err)
			}
			var code int
			select {
			case code = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the command still waits")
			}
			if code != want || !strings.HasPrefix(errOut.String(), "Token: \n") {
				t.Fatalf("exit %d, stderr %q, want %d and the prompt", code, errOut.String(), want)
			}
			if !echoes(t, tty) {
				t.Error("the terminal shows nothing after the command")
			}
			if strings.Contains(out.String()+errOut.String(), secret) {
				t.Error("the output shows the token")
			}
			_, err = os.Stat(filepath.Join(dir, "tokens", "prod"))
			if (err == nil) == cancelIt {
				t.Errorf("token file: %v", err)
			}
		})
	}
}
