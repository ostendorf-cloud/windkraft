// SPDX-License-Identifier: Elastic-2.0

// Package hoststest is an SSH server in the process of a test. It answers
// commands from a table, so the code that sets up hosts runs without a host.
package hoststest

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Answer is the canned result of a command on the fake host.
type Answer struct {
	Out string
	// Err is what the command writes to its standard error.
	Err  string
	Code int
}

// Host is an SSH server in this process. It accepts one public key and
// answers commands from a table.
type Host struct {
	t *testing.T
	// Addr is the address the server listens on and Port its port.
	Addr    string
	Port    int
	hostKey ssh.Signer
	mu      sync.Mutex
	// answers maps a command to its result. A command not in the table exits with 127.
	answers map[string]Answer
	// Ran is the list of commands the host received.
	ran []string
	// stdin holds what each command received on its standard input, by index of ran.
	stdin [][]byte
	// handler answers a command that is not in the table, when set.
	handler func(command string, stdin []byte) Answer
	// refuse makes the server refuse every new login.
	refuse bool
	// refuseNext is how many new connections the server still closes.
	refuseNext int
}

// RefuseNextConnections makes the server close the next n new connections, as sshd does while it
// reloads, and take the ones after them.
func (f *Host) RefuseNextConnections(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuseNext = n
}

// RefuseLogins makes the server refuse new logins, or accept them again. Open connections stay.
func (f *Host) RefuseLogins(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse = on
}

// Handle sets a function that answers the commands that are not in the table.
// It sees the standard input of the command too.
func (f *Host) Handle(fn func(command string, stdin []byte) Answer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handler = fn
}

// NewSigner makes a key.
func NewSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// turnedAway reports whether a new connection is one of those the server closes.
func (f *Host) turnedAway() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuseNext == 0 {
		return false
	}
	f.refuseNext--
	return true
}

// Start starts the server. authorized is the one client key it accepts.
func Start(t *testing.T, authorized ssh.PublicKey, answers map[string]Answer) *Host {
	t.Helper()
	f := &Host{t: t, hostKey: NewSigner(t), answers: answers}
	conf := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			f.mu.Lock()
			refuse := f.refuse
			f.mu.Unlock()
			if !refuse && string(key.Marshal()) == string(authorized.Marshal()) {
				return nil, nil
			}
			return nil, errUnknownKey
		},
	}
	conf.AddHostKey(f.hostKey)
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	f.Addr = "127.0.0.1"
	f.Port = l.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if f.turnedAway() {
				_ = c.Close()
				continue
			}
			go f.serve(c, conf)
		}
	}()
	return f
}

type keyError string

func (e keyError) Error() string { return string(e) }

const errUnknownKey = keyError("unknown key")

func (f *Host) serve(c net.Conn, conf *ssh.ServerConfig) {
	defer func() { _ = c.Close() }()
	sc, chans, reqs, err := ssh.NewServerConn(c, conf)
	if err != nil {
		return
	}
	defer func() { _ = sc.Close() }()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		go f.session(ch, creqs)
	}
}

func (f *Host) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer func() { _ = ch.Close() }()
	for r := range reqs {
		if r.Type != "exec" {
			_ = r.Reply(false, nil)
			continue
		}
		var p struct{ Command string }
		if err := ssh.Unmarshal(r.Payload, &p); err != nil {
			_ = r.Reply(false, nil)
			return
		}
		_ = r.Reply(true, nil)
		// The client sends its standard input and then closes the channel for writing.
		in, _ := io.ReadAll(ch)
		f.mu.Lock()
		f.ran = append(f.ran, p.Command)
		f.stdin = append(f.stdin, in)
		a, ok := f.answers[p.Command]
		h := f.handler
		f.mu.Unlock()
		switch {
		case ok:
		case h != nil:
			a = h(p.Command, in)
		default:
			a = Answer{Code: 127}
		}
		_, _ = ch.Write([]byte(a.Out))
		_, _ = ch.Stderr().Write([]byte(a.Err))
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(a.Code)})) //nolint:gosec // A small test code.
		return
	}
}

// Commands returns the commands the host received.
func (f *Host) Commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ran...)
}

// Run is a command the host received with what it read on its standard input.
type Run struct {
	Command string
	Stdin   []byte
}

// Runs returns the commands the host received with their standard input.
func (f *Host) Runs() []Run {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Run, len(f.ran))
	for i, c := range f.ran {
		out[i] = Run{Command: c, Stdin: f.stdin[i]}
	}
	return out
}

// HostKeyLine is the host key in authorized_keys form.
func (f *Host) HostKeyLine() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(f.hostKey.PublicKey())))
}

// MarshalKey formats the public key of a signer.
func MarshalKey(s ssh.Signer) []byte { return ssh.MarshalAuthorizedKey(s.PublicKey()) }
