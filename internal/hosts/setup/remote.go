// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// The user of the runner and the places of the setup on the host.
const (
	runnerUser = "windkraft"
	homeDir    = "/var/lib/windkraft"
	workDir    = homeDir + "/work"
	// miseTrusted is what mise trusts: the worktrees of the tasks, not the whole work directory.
	// Agents put foreign code into the temporary folders below it, and a trusted mise.toml runs commands.
	miseTrusted = workDir + "/tasks"
	configDir   = "/etc/windkraft-runner"
	optDir      = "/opt/windkraft-runner"
	agentsDir   = optDir + "/agents"
)

// maxMessage is how much of a command output goes into a message for the person.
const maxMessage = 1500

// host runs commands on the host of one operation. It never puts a login into
// a command line: a secret travels as the standard input of writeFile, whose
// script keeps it in a temporary file of the host until it is moved to its place.
type host struct {
	r ops.Remote
	// secrets are the values of the logins. An output that holds one is hidden before it reaches a message.
	secrets []string
}

// sudo runs a shell command as root.
func (h host) sudo(ctx context.Context, cmd string, stdin []byte) (ops.Result, error) {
	return h.r.Sudo(ctx, cmd, stdin)
}

// asUser wraps a shell command so that it runs as the runner user with its home.
func asUser(cmd string) string { return asUserIn(runnerUser, homeDir, cmd) }

// asUserIn wraps a shell command so that it runs as a user, with a home and in it. Without the
// change of the folder it would start in the one of the service, which the user may not read.
func asUserIn(user, home, cmd string) string {
	return "runuser -u " + user + " -- env -C " + home + " HOME=" + home + " sh -c " + ops.Quote(cmd)
}

// user runs a shell command as the runner user.
func (h host) user(ctx context.Context, cmd string) (ops.Result, error) {
	return h.sudo(ctx, asUser(cmd), nil)
}

// run runs a command as root and turns a failure into an error that names what failed.
func (h host) run(ctx context.Context, what, cmd string) (ops.Result, error) {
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
func (h host) output(res ops.Result) string { return tail(h.hide(res.Stderr + "\n" + res.Stdout)) }

// hide takes the logins out of a text.
func (h host) hide(s string) string {
	s = strings.TrimSpace(s)
	for _, secret := range h.secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[hidden]")
		}
	}
	return s
}

// tail is the end of a text that fits into a message.
func tail(s string) string {
	if len(s) > maxMessage {
		s = "…" + s[len(s)-maxMessage:]
	}
	return s
}

// inHome reports whether a path is inside the home of the runner user. The agents run as that
// user and may change anything in there between two setups, a link included. The setup therefore
// changes these paths as that user and never as root: a link it meets cannot lead it to a file
// that the user does not own.
func inHome(path string) bool { return strings.HasPrefix(path, homeDir+"/") }

// writeScript is the shell command that writes its standard input to a file. It reads the input
// that is already open: the pipe belongs to root, which the service runs as, so another user
// cannot open it again by a name such as /dev/stdin. The content goes into a new file next to
// the destination, which only its owner can read, and is moved there when all size bytes
// arrived: an input that was cut off can look like its normal end. The move replaces a link at
// the destination and never follows it. The owner and the group are set when owner is not
// empty, which needs root.
func writeScript(dst, mode, owner, group string, size int) string {
	chown := ""
	if owner != "" {
		chown = fmt.Sprintf("chown %s:%s \"$t\"\n", owner, group)
	}
	return fmt.Sprintf(`set -e
t=$(mktemp %s)
trap 'rm -f "$t"' EXIT
trap 'exit 1' HUP INT TERM
cat > "$t"
[ "$(wc -c < "$t")" -eq %d ] || { echo 'the content did not arrive completely' >&2; exit 1; }
%schmod %s "$t"
mv -fT "$t" %s`, ops.Quote(path.Dir(dst)+"/.windkraft.XXXXXX"), size, chown, mode, ops.Quote(dst))
}

// writeFile writes a file, with the content on the standard input of writeScript. Every secret
// goes through here. A file inside the home is written as the runner user, anywhere else the file
// is written as root.
func (h host) writeFile(ctx context.Context, path, mode, owner, group string, content []byte) error {
	var cmd string
	if inHome(path) {
		cmd = asUser(writeScript(path, mode, "", "", len(content)))
	} else {
		cmd = writeScript(path, mode, owner, group, len(content))
	}
	res, err := h.sudo(ctx, cmd, content)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("write %s failed (exit %d): %s", path, res.ExitCode, h.output(res))
	}
	return nil
}

// ensureDir makes a directory with a mode and an owner. Inside the home it runs as the runner
// user and replaces a link in its place.
func (h host) ensureDir(ctx context.Context, path, mode, owner, group string) error {
	if inHome(path) {
		q := ops.Quote(path)
		_, err := h.run(ctx, "make "+path, asUser(fmt.Sprintf("if [ -L %[1]s ]; then rm -f %[1]s; fi; install -d -m %[2]s %[1]s", q, mode)))
		return err
	}
	_, err := h.run(ctx, "make "+path, fmt.Sprintf("install -d -m %s -o %s -g %s %s", mode, owner, group, ops.Quote(path)))
	return err
}

// fixMode sets the mode of a file inside the home as the runner user. A link is replaced by the
// caller, never changed.
func (h host) fixMode(ctx context.Context, path, mode string) error {
	_, err := h.run(ctx, "fix "+path, asUser(fmt.Sprintf("chmod %s %s", mode, ops.Quote(path))))
	return err
}

// sum is the SHA-256 of content in hex.
func sum(content []byte) string {
	s := sha256.Sum256(content)
	return hex.EncodeToString(s[:])
}

// holds reports whether a file has exactly this content. The content goes over the standard input
// and the host compares it, so it is not hashed. A missing file holds nothing.
func (h host) holds(ctx context.Context, path string, content []byte) (bool, error) {
	res, err := h.sudo(ctx, "cmp -s - "+ops.Quote(path), content)
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0, nil
}

// fileStates reads mode, owner and group of files without reading their content.
// A missing file has no entry.
func (h host) fileStates(ctx context.Context, paths ...string) (map[string]string, error) {
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = ops.Quote(p)
	}
	res, err := h.sudo(ctx, "stat -c '%n|%a|%U|%G|%F' "+strings.Join(quoted, " ")+" 2>/dev/null; true", nil)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		parts := strings.Split(strings.TrimSpace(line), "|")
		if len(parts) == 5 {
			out[parts[0]] = parts[1] + " " + parts[2] + ":" + parts[3]
			// A link is never as wanted: the setup replaces it.
			if parts[4] == "symbolic link" {
				out[parts[0]] = "link " + out[parts[0]]
			}
		}
	}
	return out, nil
}

// fileSums reads the SHA-256 of files. A missing file has no entry.
func (h host) fileSums(ctx context.Context, paths ...string) (map[string]string, error) {
	quoted := make([]string, len(paths))
	for i, p := range paths {
		quoted[i] = ops.Quote(p)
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
