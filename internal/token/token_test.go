// SPDX-License-Identifier: Elastic-2.0

package token_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/token"
)

func TestNewIsDeterministicForARandomSource(t *testing.T) {
	t.Parallel()

	random := bytes.Repeat([]byte{7}, 32)
	a, hashA, err := token.New(bytes.NewReader(random))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	b, _, err := token.New(bytes.NewReader(random))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a != b {
		t.Error("the same random bytes gave two tokens")
	}
	if !strings.HasPrefix(a, token.Prefix) || len(hashA) != 32 {
		t.Errorf("token %q, hash length %d", a, len(hashA))
	}
}

func TestGenerateMakesDistinctTokens(t *testing.T) {
	t.Parallel()

	a, hashA, err := token.Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	b, hashB, err := token.Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if a == b || bytes.Equal(hashA, hashB) {
		t.Error("two tokens are equal")
	}
	if bytes.Contains(hashA, []byte(a)) {
		t.Error("the hash holds the token")
	}
}

func TestNewFailsWithoutRandomness(t *testing.T) {
	t.Parallel()

	if _, _, err := token.New(strings.NewReader("short")); err == nil {
		t.Error("New accepted too few random bytes")
	}
	if _, _, err := token.New(errReader{}); err == nil {
		t.Error("New accepted a failing source")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("no randomness") }

func TestEqual(t *testing.T) {
	t.Parallel()

	tok, hash, err := token.Generate()
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for name, tt := range map[string]struct {
		presented string
		stored    []byte
		want      bool
	}{
		"the token":       {tok, hash, true},
		"another token":   {tok + "x", hash, false},
		"an empty token":  {"", hash, false},
		"an empty hash":   {tok, nil, false},
		"a short hash":    {tok, hash[:16], false},
		"the hash itself": {string(hash), hash, false},
	} {
		if got := token.Equal(tt.presented, tt.stored); got != tt.want {
			t.Errorf("%s: Equal = %v, want %v", name, got, tt.want)
		}
	}
}
