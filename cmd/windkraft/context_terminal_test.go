// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

type promptWriter struct {
	output         bytes.Buffer
	ready, release chan struct{}
	once           sync.Once
}

func (w *promptWriter) Write(p []byte) (int, error) {
	n, err := w.output.Write(p)
	if strings.Contains(w.output.String(), "Token: ") {
		w.once.Do(func() { close(w.ready); <-w.release })
	}
	return n, err
}

func terminalMode(t *testing.T, tty *os.File) unix.Termios {
	t.Helper()
	state, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS) //nolint:gosec // A file descriptor fits an int.
	if err != nil {
		t.Fatal(err)
	}
	return *state
}

func checkEcho(t *testing.T, master, slave *os.File) {
	t.Helper()
	const marker = "end-of-output!"
	if _, err := slave.WriteString(marker); err != nil {
		t.Fatal(err)
	}
	result := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(master).ReadString('!')
		result <- s
	}()
	select {
	case s := <-result:
		if !strings.HasSuffix(s, marker) {
			t.Fatal("missing terminal output marker")
		}
		if strings.Contains(s, secret) {
			t.Error("the terminal echoed the token")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("waiting for terminal output marker")
	}
}

// Ctrl-D makes a partial line readable without completing ReadString.
// Observe it in the queue before releasing the prompt, then wait for the
// reader to consume it so cancellation cannot hit the pre-read check.
func waitForInputQueue(t *testing.T, tty *os.File, empty bool) {
	t.Helper()
	fd := int(tty.Fd()) //nolint:gosec // A file descriptor fits an int.
	deadline := time.Now().Add(10 * time.Second)
	for {
		n, err := unix.IoctlGetInt(fd, unix.TIOCINQ)
		if err != nil {
			t.Fatal(err)
		}
		if (n == 0) == empty {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("terminal input queue has %d bytes, want empty=%t", n, empty)
		}
		runtime.Gosched()
	}
}

func TestContextCreateOnATerminal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                        string
		cancel, reading, quiet, eof bool
	}{
		{name: "the token is typed"},
		{name: "Ctrl-C", cancel: true},
		{name: "Ctrl-C during read", cancel: true, reading: true},
		{name: "empty end of file", eof: true},
		{name: "echo already disabled", quiet: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env, dir := configHome(t)
			ptmx, tty, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ptmx.Close(); _ = tty.Close() })
			initial := terminalMode(t, tty)
			if initial.Lflag&unix.ECHO == 0 {
				t.Fatal("expected echo on a fresh terminal")
			}
			if tc.quiet {
				initial.Lflag &^= unix.ECHO
				fd := int(tty.Fd()) //nolint:gosec // A file descriptor fits an int.
				if err := unix.IoctlSetTermios(fd, unix.TCSETS, &initial); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var out bytes.Buffer
			w := &promptWriter{ready: make(chan struct{}), release: make(chan struct{})}
			release := sync.OnceFunc(func() { close(w.release) })
			defer release()
			done := make(chan int, 1)
			go func() {
				lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
				done <- execute(ctx, []string{"context", "create", "prod", "--server", "https://api.example.com"}, tty, &out, w, lookup)
			}()
			select {
			case <-w.ready:
			case code := <-done:
				msg := w.output.String()
				if strings.Contains(msg, secret) {
					msg = "redacted"
				}
				t.Fatalf("exit %d before the prompt: %s", code, msg)
			case <-time.After(10 * time.Second):
				t.Fatal("waiting for the token prompt")
			}
			if terminalMode(t, tty).Lflag&unix.ECHO != 0 {
				t.Fatal("echo is still enabled at the token prompt")
			}
			want := 0
			input := secret + "\n"
			if tc.eof {
				input = "\x04"
				want = exitFailed
			}
			if tc.cancel {
				if tc.reading {
					if _, err := ptmx.WriteString("x\x04"); err != nil {
						t.Fatal(err)
					}
					waitForInputQueue(t, tty, false)
					release()
					waitForInputQueue(t, tty, true)
				}
				cancel()
				want = exitFailed
			} else if _, err := ptmx.WriteString(input); err != nil {
				t.Fatal(err)
			}
			release()
			select {
			case code := <-done:
				if code != want {
					t.Fatalf("exit %d, want %d", code, want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the command still waits")
			}
			if terminalMode(t, tty) != initial {
				t.Error("terminal mode was not restored")
			}
			msg := w.output.String()
			if !strings.HasPrefix(msg, "Token: \n") {
				t.Error("missing prompt or newline")
			}
			if strings.Contains(out.String()+msg, secret) {
				t.Error("the output shows the token")
			}
			path := filepath.Join(dir, "tokens", "prod")
			if tc.cancel || tc.eof {
				reason := "canceled"
				if tc.eof {
					reason = "read the token: EOF"
				}
				if !strings.Contains(msg, reason) || exists(t, path) {
					t.Errorf("expected %q without a token file", reason)
				}
				return
			}
			checkEcho(t, ptmx, tty)
			if read(t, path) != secret+"\n" {
				t.Error("incorrect saved token")
			}
		})
	}
}

func TestTokenPromptFailure(t *testing.T) {
	t.Parallel()
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close(); _ = slave.Close() })
	initial := terminalMode(t, slave)
	a := app{stdin: slave, stderr: failedPromptWriter{}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := a.readToken(ctx); !errors.Is(err, io.ErrClosedPipe) {
		t.Error("expected prompt write failure")
	}
	if terminalMode(t, slave) != initial {
		t.Error("terminal mode was not restored")
	}
}

type failedPromptWriter struct{}

func (failedPromptWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestTokenPromptClosedPipe(t *testing.T) {
	t.Parallel()
	if os.Getenv("TEST_CLOSED_PIPE") == "1" {
		a := app{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, lookup: os.LookupEnv}
		root := a.command()
		root.SilenceUsage, root.SilenceErrors = true, true
		root.SetArgs([]string{"context", "create", "prod", "--server", "https://api.example.com"})
		if err := root.ExecuteContext(t.Context()); !errors.Is(err, unix.EPIPE) {
			t.Fatal("expected a broken pipe writing the prompt")
		}
		return
	}

	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close(); _ = slave.Close() })
	initial := terminalMode(t, slave)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}

	env, dir := configHome(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/proc/self/exe", "-test.run=^TestTokenPromptClosedPipe$")
	cmd.Env = []string{"TEST_CLOSED_PIPE=1", "XDG_CONFIG_HOME=" + env["XDG_CONFIG_HOME"]}
	cmd.Stdin, cmd.Stderr = slave, writer
	if err := cmd.Run(); err != nil {
		t.Errorf("prompt subprocess: %v", err)
	}
	if terminalMode(t, slave) != initial {
		t.Error("terminal mode was not restored")
	}
	if exists(t, filepath.Join(dir, "tokens", "prod")) {
		t.Error("unexpected token file")
	}
}
