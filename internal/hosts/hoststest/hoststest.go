// SPDX-License-Identifier: Elastic-2.0

// Package hoststest is an SSH server in the process of a test. It answers
// commands from a table, so the code that sets up hosts runs without a host.
package hoststest

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Answer is the canned result of a command on the fake host.
type Answer struct {
	Out  string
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

// Start starts the server. authorized is the one client key it accepts.
func Start(t *testing.T, authorized ssh.PublicKey, answers map[string]Answer) *Host {
	t.Helper()
	f := &Host{t: t, hostKey: NewSigner(t), answers: answers}
	conf := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if string(key.Marshal()) == string(authorized.Marshal()) {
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
		f.mu.Lock()
		f.ran = append(f.ran, p.Command)
		a, ok := f.answers[p.Command]
		f.mu.Unlock()
		if !ok {
			a = Answer{Code: 127}
		}
		_, _ = ch.Write([]byte(a.Out))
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

// HostKeyLine is the host key in authorized_keys form.
func (f *Host) HostKeyLine() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(f.hostKey.PublicKey())))
}

// MarshalKey formats the public key of a signer.
func MarshalKey(s ssh.Signer) []byte { return ssh.MarshalAuthorizedKey(s.PublicKey()) }
