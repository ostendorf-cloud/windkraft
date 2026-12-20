// SPDX-License-Identifier: Elastic-2.0

// Package token makes and checks the tokens of runners and the read tokens of
// runs. A token is shown once. The server stores only its SHA-256 hash.
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
)

// Prefix marks a runner token, so a leaked one is easy to find and to scan for.
const Prefix = "wkr_"

// ReadPrefix marks the read token of one run. It is handed to the agent of the
// run, so a leaked one is easy to find and to tell from a runner token.
const ReadPrefix = "wkt_"

// entropyBytes is the size of the random part: 256 bits.
const entropyBytes = 32

// New makes a token from the random source, for example crypto/rand.Reader.
// It returns the token and its hash.
func New(random io.Reader) (token string, hash []byte, err error) {
	return newWithPrefix(random, Prefix)
}

// NewRead makes a read token of a run from the random source. It returns the
// token and its hash.
func NewRead(random io.Reader) (token string, hash []byte, err error) {
	return newWithPrefix(random, ReadPrefix)
}

func newWithPrefix(random io.Reader, prefix string) (token string, hash []byte, err error) {
	raw := make([]byte, entropyBytes)
	if _, err := io.ReadFull(random, raw); err != nil {
		return "", nil, fmt.Errorf("read random bytes: %w", err)
	}
	token = prefix + base64.RawURLEncoding.EncodeToString(raw)
	return token, Hash(token), nil
}

// Generate makes a token with the system random source.
func Generate() (token string, hash []byte, err error) { return New(rand.Reader) }

// GenerateRead makes a read token with the system random source.
func GenerateRead() (token string, hash []byte, err error) { return NewRead(rand.Reader) }

// Hash returns the SHA-256 hash of a token.
func Hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Equal compares a presented token with a stored hash in constant time.
func Equal(presented string, stored []byte) bool {
	return subtle.ConstantTimeCompare(Hash(presented), stored) == 1
}
