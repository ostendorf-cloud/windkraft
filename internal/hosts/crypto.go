// SPDX-License-Identifier: Elastic-2.0

// Package hosts sets up Linux hosts over SSH: it keeps their SSH keys
// encrypted, pins their host keys and runs checks and, later, the setup of a
// runner as steps with a result each.
package hosts

import (
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

// KeyVersion is the version of the master key the ciphertexts are made with.
// It leaves room for a rotation, which is not built.
const KeyVersion = 1

// ErrOpen means a ciphertext does not open: a wrong key, another host or damaged data.
var ErrOpen = seal.ErrOpen

// Seal encrypts the key of a host. The host ID is the associated data, so a
// ciphertext copied to another row does not open.
func Seal(masterKey []byte, hostID uuid.UUID, plaintext []byte) ([]byte, error) {
	return seal.Seal(masterKey, hostID[:], plaintext)
}

// Open decrypts what Seal made.
func Open(masterKey []byte, hostID uuid.UUID, sealed []byte) ([]byte, error) {
	return seal.Open(masterKey, hostID[:], sealed)
}
