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

func TestNewReadHasItsOwnPrefixAndHash(t *testing.T) {
	t.Parallel()

	random := bytes.Repeat([]byte{7}, 32)
	read, hash, err := token.NewRead(bytes.NewReader(random))
	if err != nil {
		t.Fatalf("NewRead: %v", err)
	}
	runner, _, err := token.New(bytes.NewReader(random))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if !strings.HasPrefix(read, token.ReadPrefix) || strings.HasPrefix(read, token.Prefix) {
		t.Errorf("read token %q has the wrong prefix", read)
	}
	if strings.TrimPrefix(read, token.ReadPrefix) != strings.TrimPrefix(runner, token.Prefix) {
		t.Error("the random part differs for the same random bytes")
	}
	if !bytes.Equal(hash, token.Hash(read)) || !token.Equal(read, hash) {
		t.Error("the hash is not the SHA-256 hash of the token")
	}
	if _, _, err := token.NewRead(bytes.NewReader(nil)); err == nil {
		t.Error("NewRead accepted an empty random source")
	}
	generated, _, err := token.GenerateRead()
	if err != nil || !strings.HasPrefix(generated, token.ReadPrefix) {
		t.Errorf("GenerateRead: %q, %v", generated, err)
	}
}

func TestNewWithPrefix(t *testing.T) {
	t.Parallel()

	random := bytes.Repeat([]byte{9}, 32)
	for name, prefix := range map[string]string{"runner": token.Prefix, "personal": token.PersonalPrefix} {
		tok, hash, err := token.NewWithPrefix(bytes.NewReader(random), prefix)
		if err != nil {
			t.Fatalf("%s: NewWithPrefix: %v", name, err)
		}
		if !strings.HasPrefix(tok, prefix) || !token.Shape(tok, prefix) {
			t.Errorf("%s: token %q has the wrong form", name, tok)
		}
		if !token.Equal(tok, hash) {
			t.Errorf("%s: the hash does not match the token", name)
		}
	}
	runner, _, _ := token.New(bytes.NewReader(random))
	personal, _, _ := token.NewWithPrefix(bytes.NewReader(random), token.PersonalPrefix)
	if token.Shape(runner, token.PersonalPrefix) || token.Shape(personal, token.Prefix) {
		t.Error("a token passed the shape of the other kind")
	}
}

func TestGeneratePersonal(t *testing.T) {
	t.Parallel()

	tok, hash, err := token.GeneratePersonal()
	if err != nil {
		t.Fatalf("GeneratePersonal: %v", err)
	}
	if !token.Shape(tok, token.PersonalPrefix) || len(hash) != 32 {
		t.Errorf("token %q, hash length %d", tok, len(hash))
	}
}

func TestShape(t *testing.T) {
	t.Parallel()

	good := token.PersonalPrefix + strings.Repeat("a", 43)
	for name, tt := range map[string]struct {
		value string
		want  bool
	}{
		"valid":           {good, true},
		"url characters":  {token.PersonalPrefix + strings.Repeat("-_Az09", 7) + "a", true},
		"empty":           {"", false},
		"only the prefix": {token.PersonalPrefix, false},
		"too short":       {good[:len(good)-1], false},
		"too long":        {good + "a", false},
		"padding":         {token.PersonalPrefix + strings.Repeat("a", 42) + "=", false},
		"a space":         {token.PersonalPrefix + strings.Repeat("a", 42) + " ", false},
		"other prefix":    {token.Prefix + strings.Repeat("a", 43), false},
		"no prefix":       {strings.Repeat("a", 47), false},
	} {
		if got := token.Shape(tt.value, token.PersonalPrefix); got != tt.want {
			t.Errorf("%s: Shape = %v, want %v", name, got, tt.want)
		}
	}
}
