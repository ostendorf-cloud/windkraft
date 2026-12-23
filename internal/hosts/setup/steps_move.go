// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

// MoveSteps are the steps on the machine of a move from SSH to the command: the proof that it is
// the machine of the host, and the removal of the SSH key of windkraft, given as the line the
// server shows. The server deletes the SSH data afterwards.
func (s *Setup) MoveSteps(t ops.Target, hostID uuid.UUID, publicKey string) ([]ops.Step, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKey))
	if err != nil {
		return nil, fmt.Errorf("read the public key of the host: %w", err)
	}
	st := &state{s: s, hostID: hostID, target: t}
	m := &move{state: st, key: key}
	steps := slices.Clone(t.Connect)
	return append(steps,
		st.step("guard", m.guardCheck, nil),
		m.sshKeyStep(),
	), nil
}

type move struct {
	*state
	key ssh.PublicKey
}

func (m *move) guardCheck(ctx context.Context) (bool, string, error) {
	has, err := m.s.opt.Registrar.HasRunner(ctx, m.hostID)
	if err != nil {
		return false, "", err
	}
	if !has {
		return true, "The host has no runner, so there is nothing to compare.", nil
	}
	ok, err := m.tokenIsOurs(ctx)
	if err != nil {
		return false, "", err
	}
	if !ok {
		return false, "This machine does not hold the runner of this host, so nothing was changed. The host stays on SSH. Run the command on the machine of this host.", nil
	}
	return true, "The machine holds the runner of this host.", nil
}

// keyFile is one authorized_keys file and the account that reads it.
type keyFile struct{ user, home, path string }

// run runs a command on a file as the account that reads it, or as root for a file outside its
// home: an account could put a link in its home that leads elsewhere.
func (f keyFile) run(ctx context.Context, h host, cmd string, stdin []byte) (ops.Result, error) {
	if f.user != "root" && strings.HasPrefix(f.path, strings.TrimRight(f.home, "/")+"/") {
		cmd = asUserIn(f.user, f.home, cmd)
	}
	return h.sudo(ctx, cmd, stdin)
}

func (m *move) keyFiles(ctx context.Context) ([]keyFile, error) {
	patterns := []string{".ssh/authorized_keys .ssh/authorized_keys2"}
	installed, err := m.hasSSHD(ctx)
	if err != nil {
		return nil, err
	}
	if installed {
		settings, err := m.sshdSettings(ctx)
		if err != nil {
			return nil, err
		}
		if set := settings["authorizedkeysfile"]; len(set) > 0 {
			patterns = set
		}
	}
	res, err := m.h.run(ctx, "read the accounts", "getent passwd")
	if err != nil {
		return nil, err
	}
	var out []keyFile
	seen := map[string]bool{}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		f := strings.Split(strings.TrimSpace(line), ":")
		if len(f) != 7 || f[0] == runnerUser {
			continue
		}
		for _, p := range keyFiles(patterns, f[0], f[5]) {
			if !seen[p] {
				seen[p] = true
				out = append(out, keyFile{user: f[0], home: f[5], path: p})
			}
		}
	}
	return out, nil
}

// withoutKey returns the content of a file without the lines of the key that windkraft wrote: the
// ones with its comment. A line with the same key and another comment can be the pasted key of a
// person, so it stays and other reports it.
func withoutKey(content string, key ssh.PublicKey) (rest string, removed int, other bool) {
	var b strings.Builder
	want := string(key.Marshal())
	for line := range strings.SplitAfterSeq(content, "\n") {
		got, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err == nil && string(got.Marshal()) == want {
			if comment == seal.KeyComment {
				removed++
				continue
			}
			other = true
		}
		b.WriteString(line)
	}
	return b.String(), removed, other
}

// each calls fn for every file that exists, with its content.
func (m *move) each(ctx context.Context, fn func(keyFile, string) error) error {
	files, err := m.keyFiles(ctx)
	if err != nil {
		return err
	}
	for _, f := range files {
		q := ops.Quote(f.path)
		res, err := f.run(ctx, m.h, "if [ -f "+q+" ]; then cat "+q+"; fi", nil)
		if err != nil {
			return err
		}
		if res.ExitCode != 0 {
			// A file that does not exist holds no key. This is the case for an account whose home
			// does not exist, such as nobody, where the command cannot even start.
			there, err := m.h.sudo(ctx, "test -e "+q, nil)
			if err != nil {
				return err
			}
			if there.ExitCode != 0 {
				continue
			}
			return fmt.Errorf("read %s failed (exit %d): %s", f.path, res.ExitCode, m.h.output(res))
		}
		if res.Stdout != "" {
			if err := fn(f, res.Stdout); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *move) sshKeyStep() ops.Step {
	return m.step("ssh-key", func(ctx context.Context) (bool, string, error) {
		var holds, kept []string
		err := m.each(ctx, func(f keyFile, content string) error {
			_, removed, other := withoutKey(content, m.key)
			if removed > 0 {
				holds = append(holds, f.path)
			}
			if other {
				kept = append(kept, f.path)
			}
			return nil
		})
		if err != nil {
			return false, "", err
		}
		if len(holds) > 0 {
			return false, "The SSH key of windkraft is in " + strings.Join(holds, ", ") + ".", nil
		}
		msg := "No authorized_keys file holds the SSH key of windkraft (already done)."
		if len(kept) > 0 {
			msg += " The same key with another comment stays in " + strings.Join(kept, ", ") + ", because it can be your own: remove the line if it is not."
		}
		return true, msg, nil
	}, func(ctx context.Context) error {
		return m.each(ctx, func(f keyFile, content string) error {
			rest, removed, _ := withoutKey(content, m.key)
			if removed == 0 {
				return nil
			}
			// The file is written in place, so it keeps its owner and mode.
			res, err := f.run(ctx, m.h, "cat > "+ops.Quote(f.path), []byte(rest))
			if err != nil {
				return err
			}
			if res.ExitCode != 0 {
				return fmt.Errorf("write %s failed (exit %d): %s", f.path, res.ExitCode, m.h.output(res))
			}
			return nil
		})
	})
}
