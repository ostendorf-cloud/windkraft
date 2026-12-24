// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	loginUser = "admin"
	// bootTimeout is how long the host may take until a login over SSH works.
	bootTimeout = 2 * time.Minute
)

// container is the running host.
type container struct {
	engine string
	name   string
	// port is the port of sshd on 127.0.0.1.
	port int
}

// engineName is the container engine: the first word of COMPOSE.
func engineName() string {
	if f := strings.Fields(os.Getenv("COMPOSE")); len(f) > 0 {
		return f[0]
	}
	return "podman"
}

// startContainer builds the image of the host and runs it. stage is the stage of the Containerfile
// the host is built from: bare or with-curl. The container is removed when the test ends.
func startContainer(t *testing.T, stage string) *container {
	t.Helper()
	c := &container{engine: engineName(), name: "windkraft-host-setup-" + randomHex(t, 6)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()

	// The test runs the image by its ID: a shared tag could be moved by another run.
	idFile := filepath.Join(t.TempDir(), "image-id")
	if out, err := c.command(ctx, "build", "--target", stage, "--iidfile", idFile, "--file", "Containerfile", "."); err != nil {
		t.Fatalf("build the host image: %v\n%s", err, out)
	}
	id, err := os.ReadFile(idFile) //nolint:gosec // The test made the path.
	if err != nil {
		t.Fatalf("read the ID of the image: %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if out, err := c.command(ctx, "rm", "--force", "--volumes", c.name); err != nil {
			t.Errorf("remove the container %s: %v\n%s", c.name, err, out)
		}
	})
	if out, err := c.command(ctx, "run", "--detach", "--name", c.name, "--privileged", "--cgroupns=private",
		"--tmpfs", "/run", "--tmpfs", "/run/lock", "--publish", "127.0.0.1::22", strings.TrimSpace(string(id))); err != nil {
		t.Fatalf("run the host: %v\n%s", err, out)
	}
	out, err := c.command(ctx, "port", c.name, "22/tcp")
	if err != nil {
		t.Fatalf("read the port of sshd: %v\n%s", err, out)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	_, port, err := net.SplitHostPort(first)
	if err != nil {
		t.Fatalf("read the port of sshd from %q: %v", out, err)
	}
	if c.port, err = strconv.Atoi(port); err != nil {
		t.Fatalf("read the port of sshd from %q: %v", out, err)
	}
	return c
}

func (c *container) command(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, c.engine, args...) //nolint:gosec // The engine is the developer's own COMPOSE setting.
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// shell runs a shell command as root in the container and returns what it printed.
func (c *container) shell(t *testing.T, script string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	out, err := c.command(ctx, "exec", c.name, "sh", "-ec", script)
	if err != nil {
		t.Fatalf("%s in the container: %v\n%s", script, err, out)
	}
	return out
}

// authorize adds a public key to authorized_keys of the login user.
func (c *container) authorize(t *testing.T, publicKey string) {
	t.Helper()
	key := strings.TrimSpace(publicKey)
	if strings.ContainsAny(key, "'\n") {
		t.Fatalf("not one public key: %q", key)
	}
	c.shell(t, fmt.Sprintf(`cd /home/%[1]s
install -d -m 0700 -o %[1]s -g %[1]s .ssh
printf '%%s\n' '%[2]s' >> .ssh/authorized_keys
chown %[1]s:%[1]s .ssh/authorized_keys
chmod 0600 .ssh/authorized_keys`, loginUser, key))
}

// hostKeys reads the host keys of sshd inside the container, not over the network.
func (c *container) hostKeys(t *testing.T) []ssh.PublicKey {
	t.Helper()
	var out []ssh.PublicKey
	for line := range strings.SplitSeq(strings.TrimSpace(c.shell(t, "cat /etc/ssh/ssh_host_*_key.pub")), "\n") {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			t.Fatalf("read a host key: %v", err)
		}
		out = append(out, key)
	}
	return out
}

// dial logs in as the login user with the key of the test. It tries until the host has booted: sshd
// refuses a user that is not root before that.
func (c *container) dial(t *testing.T, signer ssh.Signer) *ssh.Client {
	t.Helper()
	deadline := time.Now().Add(bootTimeout)
	for {
		client, err := c.tryDial(t, signer)
		if err == nil {
			t.Cleanup(func() { _ = client.Close() })
			return client
		}
		if time.Now().After(deadline) {
			logs, _ := c.command(t.Context(), "logs", c.name)
			t.Fatalf("SSH did not answer within %s: %v\n%s", bootTimeout, err, logs)
		}
		time.Sleep(time.Second)
	}
}

func (c *container) tryDial(t *testing.T, signer ssh.Signer) (*ssh.Client, error) {
	t.Helper()
	// The host keys exist once the image is built.
	keys := c.hostKeys(t)
	conf := &ssh.ClientConfig{
		User: loginUser, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, Timeout: 10 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, got ssh.PublicKey) error {
			for _, k := range keys {
				if string(k.Marshal()) == string(got.Marshal()) {
					return nil
				}
			}
			return fmt.Errorf("unknown host key %s", ssh.FingerprintSHA256(got))
		},
	}
	dialer := net.Dialer{Timeout: conf.Timeout}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(c.port))
	raw, err := dialer.DialContext(t.Context(), "tcp", addr)
	if err != nil {
		return nil, err
	}
	// The port of the engine accepts before sshd listens: the handshake needs a deadline of its own.
	_ = raw.SetDeadline(time.Now().Add(conf.Timeout))
	conn, chans, reqs, err := ssh.NewClientConn(raw, addr, conf)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	_ = raw.SetDeadline(time.Time{})
	return ssh.NewClient(conn, chans, reqs), nil
}

// passwordLogin logs in over SSH as the login user with a password, and reports why it cannot.
func (c *container) passwordLogin(t *testing.T, password string) error {
	t.Helper()
	keys := c.hostKeys(t)
	conf := &ssh.ClientConfig{
		User: loginUser, Auth: []ssh.AuthMethod{ssh.Password(password)}, Timeout: 10 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, got ssh.PublicKey) error {
			for _, k := range keys {
				if string(k.Marshal()) == string(got.Marshal()) {
					return nil
				}
			}
			return fmt.Errorf("unknown host key %s", ssh.FingerprintSHA256(got))
		},
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.port)), conf)
	if err != nil {
		return err
	}
	return client.Close()
}

// forward connects every connection of the listener inside the container to target.
func forward(ctx context.Context, l net.Listener, target string) {
	for {
		in, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = in.Close() }()
			var dialer net.Dialer
			out, err := dialer.DialContext(ctx, "tcp", target)
			if err != nil {
				return
			}
			defer func() { _ = out.Close() }()
			done := make(chan struct{}, 2)
			pipe := func(dst io.Writer, src io.Reader) {
				_, _ = io.Copy(dst, src)
				done <- struct{}{}
			}
			go pipe(out, in)
			go pipe(in, out)
			<-done
		}()
	}
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random: %v", err)
	}
	return hex.EncodeToString(b)
}
