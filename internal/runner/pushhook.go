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
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type proposal struct{ Destination, Updates string }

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
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(context.Background(), "unix", socket) //nolint:gosec // Private Unix socket passed by the runner.
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		return err
	}
	if err := json.NewEncoder(conn).Encode(proposal{args[1], string(data)}); err != nil {
		return err
	}
	var ok bool
	if err := json.NewDecoder(conn).Decode(&ok); err != nil || !ok {
		return errors.New("runner did not confirm the push")
	}
	return nil
}

func (r *Runner) servePushes(ctx context.Context, u *run, f *wire.Start, box *runBox) (string, func(), error) {
	dir, err := os.MkdirTemp("", "wk-hook-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	socket := filepath.Join(dir, "push")
	listener, err := (&net.ListenConfig{}).Listen(ctx, "unix", socket)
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
	if box != nil {
		exe = box.mountHooks(dir, exe)
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	for _, name := range strings.Fields("applypatch-msg pre-applypatch post-applypatch pre-commit pre-merge-commit prepare-commit-msg commit-msg post-commit pre-rebase post-checkout post-merge pre-push pre-receive update proc-receive post-receive post-update push-to-checkout pre-auto-gc post-rewrite sendemail-validate fsmonitor-watchman p4-changelist p4-prepare-changelist p4-post-changelist p4-pre-submit post-index-change reference-transaction") {
		script := `#!/bin/sh
hook=$(GIT_CONFIG_COUNT=0 git rev-parse --git-path "hooks/${0##*/}") || exit 1
if test -f "$hook" && test -x "$hook"; then exec "$hook" "$@"; fi
`
		if name == "pre-push" {
			script = "#!/bin/sh\nexec " + quote(exe) + " --windkraft-git-hook " + quote(socket) + " \"$@\"\n"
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
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			var p proposal
			if json.NewDecoder(io.LimitReader(c, 2<<20)).Decode(&p) == nil {
				_ = c.SetDeadline(time.Now().Add(time.Minute))
				_ = json.NewEncoder(c).Encode(r.allowPush(ctx, u, f, p))
			}
			_ = c.Close()
		}
	}()
	return dir, func() { cancel(); _ = listener.Close(); <-done; cleanup() }, nil
}

func (r *Runner) allowPush(ctx context.Context, u *run, f *wire.Start, p proposal) bool {
	if p.Destination == "" {
		return false
	}
	if p.Destination != f.RepositoryURL && p.Destination != u.pushURL {
		return true
	}
	var tip, old string
	for line := range strings.Lines(p.Updates) {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			return false
		}
		if fields[2] != "refs/heads/"+f.Branch {
			continue
		}
		if tip != "" || !f.Push || !wire.ValidCommit(fields[1]) || len(fields[1]) != len(fields[3]) || fields[1] == fields[3] {
			return false
		}
		tip, old = fields[1], fields[3]
		if strings.Trim(old, "0") == "" {
			old = ""
		} else if !wire.ValidCommit(old) {
			return false
		}
	}
	if tip == "" {
		return true
	}
	return r.authorizePush(ctx, u, f.Branch, tip, old) == nil
}
