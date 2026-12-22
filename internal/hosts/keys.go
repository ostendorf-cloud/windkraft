// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

// Errors of a pasted key. Their text is safe to show to a person.
var (
	ErrPassphrase = seal.ErrPassphrase
	ErrBadKey     = seal.ErrBadKey
)

// KeyComment is the comment of the public key windkraft shows.
const KeyComment = seal.KeyComment

// GenerateKey makes an ed25519 key, as seal.GenerateKey.
func GenerateKey() (private []byte, public string, err error) { return seal.GenerateKey() }

// ParseKey reads a pasted private key, as seal.ParseKey.
func ParseKey(pasted string) (private []byte, public string, err error) { return seal.ParseKey(pasted) }

// Signer makes the signer of a stored private key.
func Signer(private []byte) (ssh.Signer, error) {
	s, err := ssh.ParsePrivateKey(private)
	if err != nil {
		return nil, ErrBadKey
	}
	return s, nil
}
