// SPDX-License-Identifier: Elastic-2.0

// Package hosts sets up Linux hosts over SSH: it keeps their SSH keys
// encrypted, pins their host keys and runs checks and, later, the setup of a
// runner as steps with a result each.
package hosts

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// KeyVersion is the version of the master key the ciphertexts are made with.
// It leaves room for a rotation, which is not built.
const KeyVersion = 1

// ErrOpen means a ciphertext does not open: a wrong key, another host or damaged data.
var ErrOpen = errors.New("the stored key does not open with this master key")

// Seal encrypts plaintext with AES-256-GCM. The host ID is the associated data,
// so a ciphertext copied to another row does not open. The result is the nonce
// followed by the ciphertext.
func Seal(masterKey []byte, hostID uuid.UUID, plaintext []byte) ([]byte, error) {
	gcm, err := newGCM(masterKey)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("make nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, hostID[:]), nil
}

// Open decrypts what Seal made.
func Open(masterKey []byte, hostID uuid.UUID, sealed []byte) ([]byte, error) {
	gcm, err := newGCM(masterKey)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize()+gcm.Overhead() {
		return nil, ErrOpen
	}
	nonce, data := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, data, hostID[:])
	if err != nil {
		return nil, ErrOpen
	}
	return plain, nil
}

func newGCM(masterKey []byte) (cipher.AEAD, error) {
	if len(masterKey) != 32 {
		return nil, errors.New("the master key must be 32 bytes")
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, fmt.Errorf("make cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("make gcm: %w", err)
	}
	return gcm, nil
}
