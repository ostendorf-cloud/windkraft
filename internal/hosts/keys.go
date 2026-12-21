// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Errors of a pasted key. Their text is safe to show to a person.
var (
	ErrPassphrase = errors.New("the private key has a passphrase: use a key without one")
	ErrBadKey     = errors.New("this is not a private key in OpenSSH or PEM form")
)

// KeyComment is the comment of the public key windkraft shows.
const KeyComment = "windkraft"

// GenerateKey makes an ed25519 key. It returns the private key in OpenSSH PEM form and the
// public key as a line for authorized_keys.
func GenerateKey() (private []byte, public string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", fmt.Errorf("generate key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, KeyComment)
	if err != nil {
		return nil, "", fmt.Errorf("encode private key: %w", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, "", fmt.Errorf("encode public key: %w", err)
	}
	return pem.EncodeToMemory(block), authorizedLine(sshPub), nil
}

// ParseKey reads a pasted private key without a passphrase. It returns the key,
// normalized, and its public line. The error never holds the key.
func ParseKey(pasted string) (private []byte, public string, err error) {
	raw := []byte(strings.TrimSpace(pasted) + "\n")
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, "", ErrPassphrase
		}
		return nil, "", ErrBadKey
	}
	return raw, authorizedLine(signer.PublicKey()), nil
}

// Signer makes the signer of a stored private key.
func Signer(private []byte) (ssh.Signer, error) {
	s, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return nil, ErrBadKey
	}
	return s, nil
}

func authorizedLine(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " " + KeyComment
}
