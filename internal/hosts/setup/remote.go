// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

// The user of the runner and the places of the setup on the host.
const (
	runnerUser = "windkraft"
	homeDir    = "/var/lib/windkraft"
	workDir    = homeDir + "/work"
	configDir  = "/etc/windkraft-runner"
	optDir     = "/opt/windkraft-runner"
	agentsDir  = optDir + "/agents"
)

// maxMessage is how much of a command output goes into a message for the person.
const maxMessage = 1500

// host runs commands on the host of one operation. It never puts a login into
// a command line: a secret travels as the standard input of writeFile.
type host struct {
	r hosts.Remote
	// secrets are the values of the logins. An output that holds one is hidden before it reaches a message.
	secrets []string
}

// sudo runs a shell command as root.
func (h host) sudo(ctx context.Context, cmd string, stdin []byte) (hosts.Result, error) {
	return h.r.Sudo(ctx, cmd, stdin)
}

// asUser wraps a shell command so that it runs as the runner user with its home.
func asUser(cmd string) string {
	return "runuser -u " + runnerUser + " -- env HOME=" + homeDir + " sh -c " + hosts.Quote(cmd)
}

// user runs a shell command as the runner user.
func (h host) user(ctx context.Context, cmd string) (hosts.Result, error) {
	return h.sudo(ctx, asUser(cmd), nil)
}

// run runs a command as root and turns a failure into an error that names what failed.
func (h host) run(ctx context.Context, what, cmd string) (hosts.Result, error) {
	res, err := h.sudo(ctx, cmd, nil)
	if err != nil {
		return res, err
	}
	if res.ExitCode != 0 {
		return res, fmt.Errorf("%s failed (exit %d): %s", what, res.ExitCode, h.output(res))
	}
	return res, nil
}

// output is the tail of what a command printed, without logins.
func (h host) output(res hosts.Result) string {
	s := strings.TrimSpace(res.Stderr + "\n" + res.Stdout)
	for _, secret := range h.secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[hidden]")
		}
	}
	if len(s) > maxMessage {
		s = "…" + s[len(s)-maxMessage:]
	}
	return s
}

// writeFile writes a file that only root can replace, with the content on the
// standard input of install. Every secret goes through here.
func (h host) writeFile(ctx context.Context, path, mode, owner, group string, content []byte) error {
	cmd := fmt.Sprintf("install -m %s -o %s -g %s /dev/stdin %s", mode, owner, group, hosts.Quote(path))
	res, err := h.sudo(ctx, cmd, content)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("write %s failed (exit %d): %s", path, res.ExitCode, h.output(res))
	}
	return nil
}

// ensureDir makes a directory with a mode and an owner.
func (h host) ensureDir(ctx context.Context, path, mode, owner, group string) error {
	_, err := h.run(ctx, "make "+path, fmt.Sprintf("install -d -m %s -o %s -g %s %s", mode, owner, group, hosts.Quote(path)))
	return err
}

// sum is the SHA-256 of content in hex.
func sum(content []byte) string {
	s := sha256.Sum256(content)
	return hex.EncodeToString(s[:])
}

// fileStates reads mode, owner and group of files without reading their content.
// A missing file has no entry.
func (h host) fileStates(ctx context.Context, paths ...string) (map[string]string, error) {
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = hosts.Quote(p)
	}
	res, err := h.sudo(ctx, "stat -c '%n|%a|%U|%G' "+strings.Join(quoted, " ")+" 2>/dev/null; true", nil)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		parts := strings.Split(strings.TrimSpace(line), "|")
		if len(parts) == 4 {
			out[parts[0]] = parts[1] + " " + parts[2] + ":" + parts[3]
		}
	}
	return out, nil
}

// fileSums reads the SHA-256 of files. A missing file has no entry.
func (h host) fileSums(ctx context.Context, paths ...string) (map[string]string, error) {
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = hosts.Quote(p)
	}
	res, err := h.sudo(ctx, "sha256sum "+strings.Join(quoted, " ")+" 2>/dev/null; true", nil)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		if f := strings.Fields(line); len(f) == 2 {
			out[f[1]] = f[0]
		}
	}
	return out, nil
}
