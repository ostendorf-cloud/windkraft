// SPDX-License-Identifier: Elastic-2.0

// Package signing lets a box sign git commits without the key: the runner serves
// an SSH agent that holds only the signing key and signs only git signatures, so
// the key cannot be used to log in anywhere.
package signing

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Key is the signing key of the host user.
type Key struct {
	public ssh.PublicKey
	sign   func(data []byte, flags agent.SignatureFlags) (*ssh.Signature, error)
}

// Literal is the value of user.signingkey that names the key to git in a box.
func (k *Key) Literal() string {
	return "key::" + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k.public)))
}

// Load finds the key user.signingkey names: a public key written out, or the
// path of a key. A private key file without a passphrase is read. Any other key
// is signed with through the SSH agent of the host user at authSock.
func Load(ctx context.Context, value, home, authSock string) (*Key, error) {
	if value == "" {
		return nil, errors.New("git names no signing key: set user.signingkey")
	}
	literal, isLiteral := strings.CutPrefix(value, "key::")
	if isLiteral || strings.HasPrefix(value, "ssh-") {
		public, _, _, _, err := ssh.ParseAuthorizedKey([]byte(literal))
		if err != nil {
			return nil, fmt.Errorf("user.signingkey is no SSH public key: %w", err)
		}
		return fromAgent(ctx, public, authSock)
	}
	path := value
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		path = filepath.Join(home, rest)
	}
	data, err := os.ReadFile(path) //nolint:gosec // the key the git configuration of the runner user names
	if err != nil {
		return nil, fmt.Errorf("read the signing key: %w", err)
	}
	if public, _, _, _, err := ssh.ParseAuthorizedKey(data); err == nil {
		if private, err := os.ReadFile(strings.TrimSuffix(path, ".pub")); err == nil && strings.HasSuffix(path, ".pub") { //nolint:gosec // beside the public key
			if signer, err := ssh.ParsePrivateKey(private); err == nil {
				return fromSigner(signer), nil
			}
		}
		return fromAgent(ctx, public, authSock)
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err == nil {
		return fromSigner(signer), nil
	}
	var locked *ssh.PassphraseMissingError
	if !errors.As(err, &locked) {
		return nil, fmt.Errorf("read the signing key %s: %w", path, err)
	}
	public, perr := os.ReadFile(path + ".pub") //nolint:gosec // beside the private key
	if perr != nil {
		return nil, fmt.Errorf("the signing key %s has a passphrase and no public key beside it", path)
	}
	key, _, _, _, perr := ssh.ParseAuthorizedKey(public)
	if perr != nil {
		return nil, fmt.Errorf("read %s.pub: %w", path, perr)
	}
	return fromAgent(ctx, key, authSock)
}

func fromSigner(signer ssh.Signer) *Key {
	return &Key{public: signer.PublicKey(), sign: func(data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
		algorithm := ""
		switch {
		case flags&agent.SignatureFlagRsaSha512 != 0:
			algorithm = ssh.KeyAlgoRSASHA512
		case flags&agent.SignatureFlagRsaSha256 != 0:
			algorithm = ssh.KeyAlgoRSASHA256
		}
		if a, ok := signer.(ssh.AlgorithmSigner); ok && algorithm != "" {
			return a.SignWithAlgorithm(rand.Reader, data, algorithm)
		}
		return signer.Sign(rand.Reader, data)
	}}
}

// fromAgent signs through the SSH agent of the host user.
func fromAgent(ctx context.Context, public ssh.PublicKey, authSock string) (*Key, error) {
	if authSock == "" {
		return nil, errors.New("the signing key is not a file without a passphrase, and no SSH agent runs (SSH_AUTH_SOCK)")
	}
	// Signing happens while a run lives, after the context of Load ended.
	lasting := context.WithoutCancel(ctx)
	call := func(use func(agent.ExtendedAgent) error) error {
		conn, err := (&net.Dialer{}).DialContext(lasting, "unix", authSock)
		if err != nil {
			return fmt.Errorf("reach the SSH agent of the host: %w", err)
		}
		defer func() { _ = conn.Close() }()
		return use(agent.NewClient(conn))
	}
	err := call(func(a agent.ExtendedAgent) error {
		keys, err := a.List()
		if err != nil {
			return fmt.Errorf("list the keys of the SSH agent: %w", err)
		}
		for _, k := range keys {
			if bytes.Equal(k.Marshal(), public.Marshal()) {
				return nil
			}
		}
		return errors.New("the SSH agent of the host does not hold the signing key")
	})
	if err != nil {
		return nil, err
	}
	return &Key{public: public, sign: func(data []byte, flags agent.SignatureFlags) (signature *ssh.Signature, err error) {
		err = call(func(a agent.ExtendedAgent) error {
			signature, err = a.SignWithFlags(public, data, flags)
			return err
		})
		return signature, err
	}}, nil
}

// magic starts the data of an SSH signature (PROTOCOL.sshsig).
const magic = "SSHSIG"

// gitSignature tells whether data is what a git signature signs.
func gitSignature(data []byte) bool {
	rest, ok := bytes.CutPrefix(data, []byte(magic))
	if !ok {
		return false
	}
	var signed struct {
		Namespace, Reserved, Algorithm string
		Hash                           []byte
	}
	if ssh.Unmarshal(rest, &signed) != nil || signed.Namespace != "git" || signed.Reserved != "" {
		return false
	}
	return signed.Algorithm == "sha256" && len(signed.Hash) == 32 || signed.Algorithm == "sha512" && len(signed.Hash) == 64
}

// ErrRefused is the answer to everything but listing the key and a git signature.
var ErrRefused = errors.New("this agent only signs git commits and tags")

// restricted is the agent a box talks to.
type restricted struct{ key *Key }

func (r restricted) List() ([]*agent.Key, error) {
	return []*agent.Key{{Format: r.key.public.Type(), Blob: r.key.public.Marshal(), Comment: "git signing"}}, nil
}

func (r restricted) SignWithFlags(public ssh.PublicKey, data []byte, flags agent.SignatureFlags) (*ssh.Signature, error) {
	if !bytes.Equal(public.Marshal(), r.key.public.Marshal()) || !gitSignature(data) {
		return nil, ErrRefused
	}
	return r.key.sign(data, flags)
}

func (r restricted) Sign(public ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return r.SignWithFlags(public, data, 0)
}

func (restricted) Add(agent.AddedKey) error       { return ErrRefused }
func (restricted) Remove(ssh.PublicKey) error     { return ErrRefused }
func (restricted) RemoveAll() error               { return ErrRefused }
func (restricted) Lock([]byte) error              { return ErrRefused }
func (restricted) Unlock([]byte) error            { return ErrRefused }
func (restricted) Signers() ([]ssh.Signer, error) { return nil, ErrRefused }
func (restricted) Extension(string, []byte) ([]byte, error) {
	return nil, agent.ErrExtensionUnsupported
}

// maxSocketPath is the longest path of a unix socket on this system: the last byte of the field
// stays zero.
const maxSocketPath = len(syscall.RawSockaddrUnix{}.Path) - 1

// Serve listens on a new socket at path until the returned function is called.
func (k *Key) Serve(ctx context.Context, path string) (stop func(), err error) {
	if len(path) > maxSocketPath {
		return nil, fmt.Errorf("the path of the signing socket has %d bytes and this system allows %d, use a shorter work directory for the runner: %s", len(path), maxSocketPath, path)
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen for signing requests: %w", err)
	}
	var mu sync.Mutex
	open := map[net.Conn]bool{}
	var wait sync.WaitGroup
	wait.Add(1)
	go func() {
		defer wait.Done()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			open[conn] = true
			mu.Unlock()
			wait.Add(1)
			go func() {
				defer wait.Done()
				_ = agent.ServeAgent(restricted{k}, conn)
				_ = conn.Close()
				mu.Lock()
				delete(open, conn)
				mu.Unlock()
			}()
		}
	}()
	return func() {
		_ = listener.Close()
		mu.Lock()
		for conn := range open {
			_ = conn.Close()
		}
		mu.Unlock()
		wait.Wait()
	}, nil
}
