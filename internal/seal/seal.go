// SPDX-License-Identifier: Elastic-2.0

// Package seal encrypts what the server stores with its master key, and makes
// and reads SSH keys.
package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

// ErrOpen means a ciphertext does not open: a wrong key, another place or damaged data.
var ErrOpen = errors.New("the stored key does not open with this master key")

// Seal encrypts plaintext with AES-256-GCM. The associated data names the place
// of the value, so a ciphertext copied elsewhere does not open. The result is
// the nonce followed by the ciphertext.
func Seal(masterKey, associated, plaintext []byte) ([]byte, error) {
	gcm, err := newGCM(masterKey)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("make nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, plaintext, associated), nil
}

// Open decrypts what Seal made with the same associated data.
func Open(masterKey, associated, sealed []byte) ([]byte, error) {
	gcm, err := newGCM(masterKey)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize()+gcm.Overhead() {
		return nil, ErrOpen
	}
	nonce, data := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, data, associated)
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
