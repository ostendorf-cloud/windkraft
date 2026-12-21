// SPDX-License-Identifier: Elastic-2.0

package hosts_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/hosts"
)

func TestSealOpenRoundTrip(t *testing.T) {
	t.Parallel()
	key := bytes.Repeat([]byte{1}, 32)
	id := uuid.New()
	sealed, err := hosts.Seal(key, id, []byte("private key"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("private key")) {
		t.Error("the ciphertext holds the plaintext")
	}
	got, err := hosts.Open(key, id, sealed)
	if err != nil || string(got) != "private key" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	again, _ := hosts.Seal(key, id, []byte("private key"))
	if bytes.Equal(again, sealed) {
		t.Error("two seals are equal: the nonce is not random")
	}
}

func TestOpenFails(t *testing.T) {
	t.Parallel()
	key := bytes.Repeat([]byte{1}, 32)
	id := uuid.New()
	sealed, _ := hosts.Seal(key, id, []byte("secret"))
	tampered := bytes.Clone(sealed)
	tampered[len(tampered)-1] ^= 1

	tests := []struct {
		name   string
		key    []byte
		id     uuid.UUID
		sealed []byte
	}{
		{"another host", key, uuid.New(), sealed},
		{"another key", bytes.Repeat([]byte{2}, 32), id, sealed},
		{"tampered", key, id, tampered},
		{"too short", key, id, []byte{1, 2, 3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := hosts.Open(tt.key, tt.id, tt.sealed); !errors.Is(err, hosts.ErrOpen) {
				t.Errorf("error = %v, want ErrOpen", err)
			}
		})
	}
	if _, err := hosts.Seal([]byte("short"), id, nil); err == nil {
		t.Error("a short master key is accepted")
	}
}

func TestGeneratedKey(t *testing.T) {
	t.Parallel()
	private, public, err := hosts.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(public, "ssh-ed25519 ") || !strings.HasSuffix(public, " windkraft") {
		t.Errorf("public = %q", public)
	}
	if _, err := hosts.Signer(private); err != nil {
		t.Errorf("Signer: %v", err)
	}
	// The same key read as a pasted one gives the same public line.
	_, again, err := hosts.ParseKey(string(private))
	if err != nil || again != public {
		t.Errorf("ParseKey = %q, %v", again, err)
	}
}

func TestParseKeyRefuses(t *testing.T) {
	t.Parallel()
	if _, _, err := hosts.ParseKey("not a key"); !errors.Is(err, hosts.ErrBadKey) {
		t.Errorf("garbage: %v", err)
	}
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "c", []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := hosts.ParseKey(string(pem.EncodeToMemory(block))); !errors.Is(err, hosts.ErrPassphrase) {
		t.Errorf("a key with a passphrase: %v", err)
	}
}
