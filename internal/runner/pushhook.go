// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type proposal struct {
	Destination, Updates string
	GitPID               int
	PreviousActive       bool
}

// Git keeps running after pre-push exits. Check its PID here, in the same
// PID namespace as the previous Git process, while the listener serializes hooks.
func gitActive(pid int) bool {
	if pid <= 0 {
		return false
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return true
	}
	defer func() { _ = process.Release() }()
	err = process.Signal(syscall.Signal(0))
	return !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH)
}

// RunGitHook handles the private invocation of this executable inside the agent environment.
func RunGitHook() {
	if len(os.Args) < 3 || os.Args[1] != "--windkraft-git-hook" {
		return
	}
	if err := forwardPush(os.Args[2], os.Args[3:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// shortSocketPath lets bind and connect reach the run directory even when
// its absolute path exceeds sockaddr_un. Only the temporary alias lives
// outside the run. The socket itself stays where crash cleanup can find it.
func shortSocketPath(socket string) (string, func(), error) {
	if len(socket) < len(syscall.RawSockaddrUnix{}.Path) {
		return socket, func() {}, nil
	}
	// TMPDIR in the hook points to the same long directory.
	dir, err := os.MkdirTemp("/tmp", "wk-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	link := filepath.Join(dir, "r")
	if err := os.Symlink(filepath.Dir(socket), link); err != nil {
		cleanup()
		return "", nil, err
	}
	return filepath.Join(link, filepath.Base(socket)), cleanup, nil
}

func forwardPush(socket string, args []string) error {
	cmd := exec.CommandContext(context.Background(), "git", "rev-parse", "--git-path", "hooks/pre-push")
	cmd.Env = without(os.Environ(), []string{"GIT_CONFIG_COUNT"})
	path, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("find original pre-push hook: %w", err)
	}
	hook := strings.TrimSuffix(string(path), "\n")
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil || len(data) == 1<<20 || len(args) != 2 {
		return errors.New("invalid pre-push input")
	}
	if info, err := os.Stat(hook); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 { //nolint:gosec // The agent reads its own repository hook.
		cmd := exec.CommandContext(context.Background(), hook, args...) //nolint:gosec // Git hook in the agent process
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(data), os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	pathToSocket, release, err := shortSocketPath(socket)
	if err != nil {
		return err
	}
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(context.Background(), "unix", pathToSocket) //nolint:gosec // Private Unix socket passed by the runner.
	release()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		return err
	}
	decoder := json.NewDecoder(conn)
	var previous int
	if err := decoder.Decode(&previous); err != nil {
		return err
	}
	p := proposal{Destination: args[1], Updates: string(data), GitPID: os.Getppid(), PreviousActive: gitActive(previous)}
	if err := json.NewEncoder(conn).Encode(p); err != nil {
		return err
	}
	var reason string
	if err := decoder.Decode(&reason); err != nil {
		return errors.New("runner did not confirm the push")
	}
	if reason != "" {
		return errors.New(reason)
	}
	return nil
}

func (r *Runner) servePushes(ctx context.Context, u *run, f *wire.Start, box *runBox, tmp, visible string) (string, func(), error) {
	dir := filepath.Join(tmp, "hooks")
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", nil, err
	}
	socket := filepath.Join(tmp, "push")
	cleanup := func() { _ = os.Remove(socket); _ = os.RemoveAll(dir) }
	config := "[core]\n\thooksPath = " + quoteGitConfig(filepath.Join(visible, "hooks")) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "config"), []byte(config), 0o600); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("write Git hook configuration: %w", err)
	}
	path, release, err := shortSocketPath(socket)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "unix", path)
	if unix, ok := listener.(*net.UnixListener); ok {
		unix.SetUnlinkOnClose(false) // cleanup removes the socket at its real path.
	}
	release()
	if err != nil {
		cleanup()
		return "", nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		_ = listener.Close()
		cleanup()
		return "", nil, err
	}
	if box != nil && box.runnerAt != "" {
		exe = box.runnerAt
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	for _, name := range strings.Fields("applypatch-msg pre-applypatch post-applypatch pre-commit pre-merge-commit prepare-commit-msg commit-msg post-commit pre-rebase post-checkout post-merge pre-push pre-receive update proc-receive post-receive post-update push-to-checkout pre-auto-gc post-rewrite sendemail-validate fsmonitor-watchman p4-changelist p4-prepare-changelist p4-post-changelist p4-pre-submit post-index-change reference-transaction") {
		script := `#!/bin/sh
hook=$(GIT_CONFIG_COUNT=0 git rev-parse --git-path "hooks/${0##*/}") || exit 1
if test -f "$hook" && test -x "$hook"; then exec "$hook" "$@"; fi
`
		if name == "pre-push" {
			script = "#!/bin/sh\nexec " + quote(exe) + " --windkraft-git-hook " + quote(filepath.Join(visible, "push")) + " \"$@\"\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil { //nolint:gosec // Git requires executable hooks.
			_ = listener.Close()
			cleanup()
			return "", nil, err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var previous int
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			var p proposal
			if json.NewEncoder(c).Encode(previous) == nil && json.NewDecoder(io.LimitReader(c, 2<<20)).Decode(&p) == nil {
				_ = c.SetDeadline(time.Now().Add(time.Minute))
				var reason string
				taskPush, err := r.allowPush(ctx, u, f, p)
				if err != nil {
					reason = u.redact(wire.PlaceError, err.Error())
					u.log.WarnContext(ctx, "refused Git push", "reason", reason)
				} else if taskPush {
					previous = p.GitPID
				}
				_ = json.NewEncoder(c).Encode(reason)
			}
			_ = c.Close()
		}
	}()
	return filepath.Join(visible, "hooks"), func() { cancel(); _ = listener.Close(); <-done; cleanup() }, nil
}

func (r *Runner) allowPush(ctx context.Context, u *run, f *wire.Start, p proposal) (bool, error) {
	if f.PublicationHelper || p.Destination == "" {
		return false, errors.New("invalid or forbidden Git push")
	}
	if p.Destination != f.RepositoryURL && p.Destination != u.pushURL {
		return false, nil
	}
	var tip, old string
	for line := range strings.Lines(p.Updates) {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			return false, errors.New("invalid or forbidden Git push")
		}
		if fields[2] != "refs/heads/"+f.Branch {
			continue
		}
		if tip != "" || !f.Push || !wire.ValidCommit(fields[1]) || len(fields[1]) != len(fields[3]) || fields[1] == fields[3] {
			return false, errors.New("invalid or forbidden Git push")
		}
		tip, old = fields[1], fields[3]
		if strings.Trim(old, "0") == "" {
			old = ""
		} else if !wire.ValidCommit(old) {
			return false, errors.New("invalid or forbidden Git push")
		}
	}
	if tip == "" {
		return false, nil
	}
	if p.PreviousActive {
		return false, errors.New("the previous Git push is still running")
	}
	return true, r.authorizePush(ctx, u, f.Branch, tip, old)
}
