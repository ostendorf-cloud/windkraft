// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	// rentalLabel marks everything of a rental in the Hetzner project. The server deletes by it.
	rentalLabel = "windkraft-rental"
	rentalImage = "ubuntu-24.04"
	// maxProgramOutput is the most that is kept of the output of a program.
	maxProgramOutput = 1 << 20
)

// FindProgram returns the path of a program in the PATH of the lookup.
func FindProgram(lookup Lookup, name string) (string, error) {
	path, _ := lookup("PATH")
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if found, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return found, nil
		}
	}
	return "", fmt.Errorf("the program %s is not installed", name)
}

// output keeps the first bytes of what a program writes and drops the rest.
type output struct{ bytes.Buffer }

func (o *output) Write(p []byte) (int, error) {
	if room := maxProgramOutput - o.Len(); room > 0 {
		o.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// runProgram runs a program without the settings of windkraft in its environment, because one of them
// is the API token.
func runProgram(ctx context.Context, path, stdin string, args ...string) (stdout, stderr string, err error) {
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // The programs are hcloud and ssh from the PATH.
	for _, e := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(e), "WINDKRAFT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	var out, errOut output
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &out, &errOut
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out.String(), errOut.String(), err
}

// Hcloud buys with the program hcloud and a context of the person.
type Hcloud struct {
	Path    string
	Context string
}

// hcloudCode is the code in an error of hcloud, such as "(uniqueness_error, 1a2b3c)".
var hcloudCode = regexp.MustCompile(`\(([a-z][a-z_]{2,60})[,)]`)

// run calls hcloud and reads its JSON. Its output can hold a root password and the cloud-init data, so
// an error names only the command and the code of Hetzner.
func (h Hcloud) run(ctx context.Context, stdin string, out any, args ...string) error {
	what := "hcloud " + strings.Join(args[:2], " ")
	if h.Context != "" {
		args = append([]string{"--context", h.Context}, args...)
	}
	stdout, stderr, err := runProgram(ctx, h.Path, stdin, args...)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		reason := "run it yourself to see why"
		if m := hcloudCode.FindStringSubmatch(stderr); m != nil {
			reason = m[1]
		}
		return fmt.Errorf("%s failed: %s", what, reason)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal([]byte(stdout), out); err != nil {
		return fmt.Errorf("%s gave an answer that this version cannot read", what)
	}
	return nil
}

func labelOf(rental string) string { return rentalLabel + "=" + rental }

// CreateFirewall makes a firewall that lets in SSH and nothing else.
func (h Hcloud) CreateFirewall(ctx context.Context, rental string) (int64, error) {
	const rules = `[{"direction":"in","protocol":"tcp","port":"22","source_ips":["0.0.0.0/0","::/0"]}]`
	var out struct {
		Firewall struct {
			ID int64 `json:"id"`
		} `json:"firewall"`
	}
	err := h.run(ctx, rules, &out, "firewall", "create", "--name", "windkraft-"+rental, "--label", labelOf(rental), "--rules-file", "-", "-o", "json")
	if err == nil && out.Firewall.ID == 0 {
		err = errors.New("hcloud named no firewall")
	}
	return out.Firewall.ID, err
}

// DeleteFirewall deletes a firewall.
func (h Hcloud) DeleteFirewall(ctx context.Context, id int64) error {
	return h.run(ctx, "", nil, "firewall", "delete", strconv.FormatInt(id, 10))
}

// EnsureSSHKey returns the key of the project with the same fingerprint, or uploads this one with the
// label of the rental. A server without a key would get a root password.
func (h Hcloud) EnsureSSHKey(ctx context.Context, rental string, key SSHIdentity) (int64, error) {
	var list []struct {
		ID          int64  `json:"id"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := h.run(ctx, "", &list, "ssh-key", "list", "-o", "json"); err != nil {
		return 0, err
	}
	fingerprint := ssh.FingerprintLegacyMD5(key.key)
	for _, k := range list {
		if k.Fingerprint == fingerprint {
			return k.ID, nil
		}
	}
	var out struct {
		SSHKey struct {
			ID int64 `json:"id"`
		} `json:"ssh_key"`
	}
	err := h.run(ctx, "", &out, "ssh-key", "create", "--name", "windkraft-"+rental, "--public-key-from-file", key.public, "--label", labelOf(rental), "-o", "json")
	if err == nil && out.SSHKey.ID == 0 {
		err = errors.New("hcloud named no SSH key")
	}
	return out.SSHKey.ID, err
}

// ServerOrder is what CreateServer buys.
type ServerOrder struct {
	Rental, Name, Type, Location string
	Firewall, SSHKey             int64
	// UserData is the cloud-init data. It holds a private host key.
	UserData string
}

// CreateServer buys the server and returns its IPv4 address.
func (h Hcloud) CreateServer(ctx context.Context, o ServerOrder) (string, error) {
	var out struct {
		Server struct {
			ID        int64 `json:"id"`
			PublicNet struct {
				IPv4 struct {
					IP string `json:"ip"`
				} `json:"ipv4"`
			} `json:"public_net"`
		} `json:"server"`
	}
	err := h.run(ctx, o.UserData, &out, "server", "create", "--name", o.Name, "--type", o.Type, "--image", rentalImage, "--location", o.Location,
		"--label", labelOf(o.Rental), "--firewall", strconv.FormatInt(o.Firewall, 10), "--ssh-key", strconv.FormatInt(o.SSHKey, 10), "--user-data-from-file", "-", "-o", "json")
	if err == nil && (out.Server.ID == 0 || out.Server.PublicNet.IPv4.IP == "") {
		err = errors.New("hcloud named no server with an IPv4 address")
	}
	return out.Server.PublicNet.IPv4.IP, err
}

// NewHostKey makes the first host key of a machine: the cloud-init data that gives it to the machine,
// and its public line. The key is only in memory.
func NewHostKey() (userData, public string, err error) {
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("make a host key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "windkraft-rental")
	if err != nil {
		return "", "", fmt.Errorf("encode a host key: %w", err)
	}
	line, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", fmt.Errorf("encode a host key: %w", err)
	}
	public = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(line)))
	var b strings.Builder
	b.WriteString("#cloud-config\nssh_pwauth: false\nssh_deletekeys: true\nssh_keys:\n  ed25519_private: |\n")
	for l := range strings.Lines(string(pem.EncodeToMemory(block))) {
		b.WriteString("    " + l)
	}
	b.WriteString("  ed25519_public: " + public + "\n")
	return b.String(), public, nil
}

// SSHIdentity is the SSH key of the person.
type SSHIdentity struct {
	// public is the file with the public key, identity the one ssh gets.
	public, identity string
	key              ssh.PublicKey
}

// ReadSSHIdentity reads a public key. Without a path it takes the first one of the usual names.
func ReadSSHIdentity(path string, lookup Lookup) (SSHIdentity, error) {
	if path == "" {
		home, _ := lookup("HOME")
		if home == "" {
			home, _ = lookup("USERPROFILE")
		}
		for _, name := range []string{"id_ed25519.pub", "id_ecdsa.pub", "id_rsa.pub"} {
			if p := filepath.Join(home, ".ssh", name); home != "" && isFile(p) {
				path = p
				break
			}
		}
		if path == "" {
			return SSHIdentity{}, errors.New("there is no public SSH key in ~/.ssh: name one with --ssh-key, or make one with ssh-keygen -t ed25519")
		}
	}
	data, err := readLimited(path, 1<<16)
	if err != nil {
		return SSHIdentity{}, fmt.Errorf("the SSH key %s %w", path, err)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey(data) //nolint:dogsled // Only the key counts.
	if err != nil {
		// The file may be the private key, so nothing of it is shown.
		return SSHIdentity{}, fmt.Errorf("the SSH key %s is not a public key: name the file that ends in .pub", path)
	}
	out := SSHIdentity{public: path, identity: path, key: key}
	// Without the private key beside it, ssh asks the agent for the key of the public file.
	if private, ok := strings.CutSuffix(path, ".pub"); ok && isFile(private) {
		out.identity = private
	}
	return out, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// Machine is a rented machine, reached with the program ssh as root.
type Machine struct {
	SSH        string
	Address    string
	KnownHosts string
	Identity   SSHIdentity
	// Wait is how long the machine may take to answer, Every how often it is asked.
	Wait, Every time.Duration
}

// Errors of a machine that no second try repairs.
var (
	ErrWrongHostKey = errors.New("the machine shows another host key than the one of this rental, so nothing was sent to it")
	errNoAnswer     = errors.New("the machine does not answer on SSH")
	errKeyRefused   = errors.New("the machine refuses your SSH key: name the key the rental was started with, with --ssh-key")
)

func (m Machine) options() []string {
	// In the value of an option ssh expands % and splits at blanks.
	file := `"` + strings.ReplaceAll(m.KnownHosts, "%", "%%") + `"`
	var identity []string
	if m.Identity.identity != "" {
		identity = []string{"-i", m.Identity.identity, "-o", "IdentitiesOnly=yes"}
	}
	return append(
		identity,
		"-o", "UserKnownHostsFile=" + file, "-o", "GlobalKnownHostsFile=" + os.DevNull,
		"-o", "StrictHostKeyChecking=yes", "-o", "UpdateHostKeys=no",
	)
}

// Command is the line a person runs to start a program on the machine in a terminal.
func (m Machine) Command(remote string) string {
	parts := []string{"ssh", "-t"}
	for _, o := range m.options() {
		parts = append(parts, quote(o))
	}
	parts = append(parts, "root@"+m.Address)
	if remote != "" {
		parts = append(parts, quote(remote))
	}
	return strings.Join(parts, " ")
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func quote(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// run runs a script on the machine once.
func (m Machine) run(ctx context.Context, script, stdin string) (string, error) {
	args := append([]string{"-T"}, m.options()...)
	args = append(args, "-o", "PreferredAuthentications=publickey", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=8",
		"-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes", "-o", "ControlMaster=no", "-o", "ControlPath=none", "-o", "PermitLocalCommand=no", "-o", "LogLevel=ERROR",
		"root@"+m.Address, script)
	stdout, stderr, err := runProgram(ctx, m.SSH, stdin, args...)
	if err == nil {
		return stdout, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return "", fmt.Errorf("start ssh: %w", err)
	}
	if exit.ExitCode() != 255 {
		return "", fmt.Errorf("the machine ended with code %d: %s", exit.ExitCode(), lastLines(stderr, stdin))
	}
	switch {
	case strings.Contains(stderr, "Host key verification failed"), strings.Contains(stderr, "REMOTE HOST IDENTIFICATION HAS CHANGED"):
		return "", ErrWrongHostKey
	case strings.Contains(stderr, "Permission denied"):
		return "", errKeyRefused
	}
	return "", fmt.Errorf("%w: %s", errNoAnswer, lastLines(stderr, stdin))
}

// lastLines is the end of an error output, without what was sent on the standard input.
func lastLines(text, sent string) string {
	if sent = strings.TrimSpace(sent); sent != "" {
		text = strings.ReplaceAll(text, sent, "[redacted]")
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(lines[max(len(lines)-5, 0):], "\n")
}

// patient repeats a script until the machine answers. The script may run more than once.
func (m Machine) patient(ctx context.Context, script string) (string, error) {
	deadline := time.Now().Add(m.Wait)
	for {
		out, err := m.run(ctx, script, "")
		if !errors.Is(err, errNoAnswer) || time.Now().After(deadline) {
			return out, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(m.Every):
		}
	}
}

// Every process on the machine can read the cloud-init data, so the host key in it does not stay. The
// new key is made on the machine and its private part never leaves it. Both scripts can run again after
// a break at any point.
const (
	makeHostKey = `set -eu
if command -v cloud-init >/dev/null 2>&1; then cloud-init status --wait >/dev/null 2>&1 || true; fi
key=/etc/ssh/windkraft_new_host_key
if ! { [ -s "$key" ] && [ -s "$key.pub" ]; }; then
	rm -f "$key" "$key.pub"
	ssh-keygen -q -t ed25519 -N '' -C windkraft-rental -f "$key"
fi
cat "$key.pub"`
	useHostKey = `set -eu
key=/etc/ssh/windkraft_new_host_key
mv -f "$key" /etc/ssh/ssh_host_ed25519_key
mv -f "$key.pub" /etc/ssh/ssh_host_ed25519_key.pub
systemctl restart ssh`
)

// ReplaceHostKey gives the machine a host key that was never outside of it. store writes the keys this
// computer trusts, first with the old ones beside the new one and then the new one alone.
func (m Machine) ReplaceHostKey(ctx context.Context, trusted []string, store func(keys ...string) error) error {
	out, err := m.patient(ctx, makeHostKey)
	if err != nil {
		return err
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(out)) //nolint:dogsled // Only the key counts.
	if err != nil || key.Type() != ssh.KeyAlgoED25519 {
		return errors.New("the machine gave no new host key")
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	if err := store(append(append([]string{}, trusted...), line)...); err != nil {
		return err
	}
	if _, err := m.run(ctx, useHostKey, ""); err != nil {
		return err
	}
	if err := store(line); err != nil {
		return err
	}
	// Proves that the machine uses the new key before anything is sent to it.
	_, err = m.patient(ctx, "true")
	return err
}

// Enroll runs the install script on the machine. The token goes over the standard input, so it is in no
// list of processes here or there.
func (m Machine) Enroll(ctx context.Context, address, token string) error {
	script := `set -eu
file=$(mktemp)
trap 'rm -f "$file"' EXIT
curl -fsSL --retry 3 -o "$file" '` + address + `'
sh "$file" --yes --token-stdin`
	_, err := m.run(ctx, script, token+"\n")
	return err
}
