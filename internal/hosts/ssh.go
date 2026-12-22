// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// DialTimeout is how long the connection and the handshake may take.
const DialTimeout = 15 * time.Second

// maxOutput is how much of the output of a command the server keeps. The setup
// reads the file of a plugin marketplace, which can be some hundred KB.
const maxOutput = 1 << 20

// HostKeyError says that the host key is not the pinned one, or that none is pinned.
type HostKeyError struct {
	// Offered is the key the host showed.
	Offered ssh.PublicKey
	// Pinned is the pinned key, or nil when none is pinned.
	Pinned ssh.PublicKey
}

// Error implements error.
func (e *HostKeyError) Error() string {
	if e.Pinned == nil {
		return "the host key is not confirmed yet"
	}
	return "the host key changed"
}

// Changed reports whether a key is pinned and the host shows another one.
func (e *HostKeyError) Changed() bool { return e.Pinned != nil }

// ErrLogin means the host refused the key of windkraft.
var ErrLogin = errors.New("the host refused the key")

// Result is the outcome of one command.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Remote runs commands on a host.
type Remote interface {
	// Run runs a command as the login user.
	Run(ctx context.Context, command string, stdin []byte) (Result, error)
	// Sudo runs a command as root: directly when the login user is root, else through sudo -n.
	Sudo(ctx context.Context, command string, stdin []byte) (Result, error)
	// Root reports whether the login user is root.
	Root() bool
	// Close ends the connection.
	Close() error
}

// DialConfig says where and how to connect.
type DialConfig struct {
	Address string
	Port    int
	User    string
	Signer  ssh.Signer
	// Pinned is the pinned host key in authorized_keys form, or empty.
	Pinned string
	// Timeout overrides DialTimeout.
	Timeout time.Duration
}

// Dial connects and checks the host key. A host key that is not pinned or not the pinned one
// ends the handshake before the key of windkraft is offered, and the error is a *HostKeyError.
func Dial(ctx context.Context, cfg DialConfig) (Remote, error) {
	var pinned ssh.PublicKey
	if cfg.Pinned != "" {
		k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(cfg.Pinned))
		if err != nil {
			return nil, fmt.Errorf("read the pinned host key: %w", err)
		}
		pinned = k
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = DialTimeout
	}
	var hostKeyErr *HostKeyError
	conf := &ssh.ClientConfig{
		User: cfg.User,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(cfg.Signer)},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if pinned != nil && bytes.Equal(pinned.Marshal(), key.Marshal()) {
				return nil
			}
			hostKeyErr = &HostKeyError{Offered: key, Pinned: pinned}
			return hostKeyErr
		},
		Timeout: timeout,
	}
	addr := net.JoinHostPort(cfg.Address, strconv.Itoa(cfg.Port))
	dialer := net.Dialer{Timeout: timeout}
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", addr, err)
	}
	// The handshake has its own deadline: ssh.NewClientConn does not take a context.
	_ = raw.SetDeadline(time.Now().Add(timeout))
	type result struct {
		c     ssh.Conn
		chans <-chan ssh.NewChannel
		reqs  <-chan *ssh.Request
		err   error
	}
	done := make(chan result, 1)
	go func() {
		c, chans, reqs, err := ssh.NewClientConn(raw, addr, conf)
		done <- result{c, chans, reqs, err}
	}()
	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		_ = raw.Close()
		return nil, ctx.Err()
	}
	if res.err != nil {
		_ = raw.Close()
		if hostKeyErr != nil {
			return nil, hostKeyErr
		}
		if strings.Contains(res.err.Error(), "unable to authenticate") {
			return nil, ErrLogin
		}
		return nil, fmt.Errorf("ssh handshake with %s: %w", addr, res.err)
	}
	_ = raw.SetDeadline(time.Time{})
	return &conn{client: ssh.NewClient(res.c, res.chans, res.reqs), root: cfg.User == "root"}, nil
}

type conn struct {
	client *ssh.Client
	root   bool
}

func (c *conn) Root() bool   { return c.root }
func (c *conn) Close() error { return c.client.Close() }

func (c *conn) Run(ctx context.Context, command string, stdin []byte) (Result, error) {
	sess, err := c.client.NewSession()
	if err != nil {
		return Result{}, fmt.Errorf("open session: %w", err)
	}
	defer func() { _ = sess.Close() }()
	var out, errOut limitedBuffer
	sess.Stdout, sess.Stderr = &out, &errOut
	if len(stdin) > 0 {
		sess.Stdin = bytes.NewReader(stdin)
	}
	if err := sess.Start(command); err != nil {
		return Result{}, fmt.Errorf("start command: %w", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- sess.Wait() }()
	select {
	case err = <-waited:
	case <-ctx.Done():
		_ = sess.Close()
		return Result{}, ctx.Err()
	}
	res := Result{Stdout: out.String(), Stderr: errOut.String()}
	var exit *ssh.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		res.ExitCode = exit.ExitStatus()
	default:
		return res, fmt.Errorf("run command: %w", err)
	}
	return res, nil
}

func (c *conn) Sudo(ctx context.Context, command string, stdin []byte) (Result, error) {
	return c.Run(ctx, SudoCommand(c.root, command), stdin)
}

// SudoCommand wraps a shell command so it runs as root.
func SudoCommand(root bool, command string) string {
	if root {
		return "sh -c " + Quote(command)
	}
	return "sudo -n sh -c " + Quote(command)
}

// Quote quotes a string for a POSIX shell.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// limitedBuffer keeps the start of the output and drops the rest.
type limitedBuffer struct{ buf bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := maxOutput - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

var _ io.Writer = (*limitedBuffer)(nil)

// Fingerprint is the SHA-256 fingerprint of a public key in authorized_keys form, or "".
func Fingerprint(authorizedKey string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorizedKey))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

// AuthorizedKey formats a host key for storage.
func AuthorizedKey(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}
