// SPDX-License-Identifier: Elastic-2.0

// Package token makes and checks the tokens of runners, the personal API
// tokens of people, the read tokens of runs and the tokens of computers that
// report usage. A token is shown once. The
// server stores only its SHA-256 hash.
package token

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
)

// Prefix marks a runner token, so a leaked one is easy to find and to scan for.
const Prefix = "wkr_"

// PersonalPrefix marks a personal API token. It differs from the prefix of a
// runner token, so the server and a secret scanner tell the two apart.
const PersonalPrefix = "wkp_"

// ReadPrefix marks the read token of one run. It is handed to the agent of the
// run, so a leaked one is easy to find and to tell from a runner token.
const ReadPrefix = "wkt_"

// OrchestratorPrefix marks the token of the orchestrator.
const OrchestratorPrefix = "wko_"

// ReporterPrefix marks the token of a computer that reports the usage of the
// sessions outside windkraft.
const ReporterPrefix = "wku_"

// entropyBytes is the size of the random part: 256 bits.
const entropyBytes = 32

// New makes a runner token from the random source, for example
// crypto/rand.Reader. It returns the token and its hash.
func New(random io.Reader) (token string, hash []byte, err error) {
	return NewWithPrefix(random, Prefix)
}

// NewWithPrefix makes a token that starts with the prefix, from the random
// source. It returns the token and its hash.
func NewWithPrefix(random io.Reader, prefix string) (token string, hash []byte, err error) {
	raw := make([]byte, entropyBytes)
	if _, err := io.ReadFull(random, raw); err != nil {
		return "", nil, fmt.Errorf("read random bytes: %w", err)
	}
	token = prefix + base64.RawURLEncoding.EncodeToString(raw)
	return token, Hash(token), nil
}

// NewRead makes a read token of a run from the random source. It returns the
// token and its hash.
func NewRead(random io.Reader) (token string, hash []byte, err error) {
	return NewWithPrefix(random, ReadPrefix)
}

// Generate makes a token with the system random source.
func Generate() (token string, hash []byte, err error) { return New(rand.Reader) }

// GenerateRead makes a read token with the system random source.
func GenerateRead() (token string, hash []byte, err error) { return NewRead(rand.Reader) }

// GeneratePersonal makes a personal API token with the system random source.
func GeneratePersonal() (token string, hash []byte, err error) {
	return NewWithPrefix(rand.Reader, PersonalPrefix)
}

// Shape reports whether a value has the form of a token with the prefix: the
// prefix and 43 characters of unpadded base64url. A check of the shape keeps
// a malformed value away from the database.
func Shape(value, prefix string) bool {
	rest, ok := strings.CutPrefix(value, prefix)
	if !ok || len(rest) != base64.RawURLEncoding.EncodedLen(entropyBytes) {
		return false
	}
	for _, c := range rest {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// Hash returns the SHA-256 hash of a token.
func Hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Equal compares a presented token with a stored hash in constant time.
func Equal(presented string, stored []byte) bool {
	return subtle.ConstantTimeCompare(Hash(presented), stored) == 1
}
