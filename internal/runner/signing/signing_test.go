// SPDX-License-Identifier: Elastic-2.0

package signing_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/ostendorf-cloud/windkraft/internal/runner/signing"
)

func keyFile(t *testing.T, private any) string {
	t.Helper()
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func serve(t *testing.T, key *signing.Key) (agent.ExtendedAgent, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no agent runs on Windows")
	}
	dir, err := os.MkdirTemp("", "sign")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "a.sock")
	stop, err := key.Serve(t.Context(), socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return agent.NewClient(conn), socket
}

func TestServeNamesTheLimitOfASocketPath(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no agent runs on Windows")
	}
	limit := 107
	if runtime.GOOS == "darwin" {
		limit = 103
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := signing.Load(t.Context(), keyFile(t, private), "", "")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "sign") //nolint:usetesting // t.TempDir can be longer than the limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	pad := limit - len(dir) - 1
	if pad < 1 {
		t.Fatalf("the temporary folder %s leaves no room below the limit of %d bytes", dir, limit)
	}

	stop, err := key.Serve(t.Context(), filepath.Join(dir, strings.Repeat("a", pad)))
	if err != nil {
		t.Fatalf("a path of %d bytes: %v", limit, err)
	}
	stop()

	want := fmt.Sprintf("has %d bytes and this system allows %d, use a shorter work directory", limit+1, limit)
	stop, err = key.Serve(t.Context(), filepath.Join(dir, strings.Repeat("b", pad+1)))
	if err == nil {
		stop()
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("a path of %d bytes: %v, want %q", limit+1, err, want)
	}
}

func signedData(namespace string) []byte {
	hash := sha512.Sum512([]byte("commit"))
	return append([]byte("SSHSIG"), ssh.Marshal(struct {
		Namespace, Reserved, Algorithm string
		Hash                           []byte
	}{namespace, "", "sha512", hash[:]})...)
}

func TestTheAgentSignsGitSignaturesAndNothingElse(t *testing.T) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := signing.Load(t.Context(), keyFile(t, private), "", "")
	if err != nil {
		t.Fatal(err)
	}
	client, _ := serve(t, key)
	keys, err := client.List()
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys %v, %v: want one", keys, err)
	}
	if _, err := client.Sign(keys[0], signedData("git")); err != nil {
		t.Fatalf("a git signature: %v", err)
	}
	for name, data := range map[string][]byte{
		"a login":                []byte("\x00\x00\x00\x20session-and-user-auth-request-data"),
		"another namespace":      signedData("file"),
		"bytes after the hash":   append(signedData("git"), 0),
		"nothing but the prefix": []byte("SSHSIG"),
	} {
		if _, err := client.Sign(keys[0], data); err == nil {
			t.Errorf("%s was signed", name)
		}
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := ssh.NewPublicKey(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Sign(foreign, signedData("git")); err == nil {
		t.Error("a request for another key was signed")
	}
	if err := client.Add(agent.AddedKey{PrivateKey: private}); err == nil {
		t.Error("a key was added")
	}
}

func TestGitSignsThroughTheAgent(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for name, private := range map[string]any{"ed25519": edKey, "rsa": rsaKey} {
		t.Run(name, func(t *testing.T) {
			key, err := signing.Load(t.Context(), keyFile(t, private), "", "")
			if err != nil {
				t.Fatal(err)
			}
			_, socket := serve(t, key)
			dir := t.TempDir()
			git := func(args ...string) string {
				cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "gpg.format=ssh", "-c", "user.signingkey=" + key.Literal(), "-c", "user.name=a", "-c", "user.email=a@example.com"}, args...)...) //nolint:gosec // a test
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "SSH_AUTH_SOCK="+socket, "GIT_CONFIG_GLOBAL="+os.DevNull)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %s: %v: %s", args, err, out)
				}
				return string(out)
			}
			git("init", "--quiet")
			git("commit", "--quiet", "--allow-empty", "-S", "-m", "signed")
			if got := git("cat-file", "commit", "HEAD"); !strings.Contains(got, "BEGIN SSH SIGNATURE") {
				t.Fatalf("the commit has no signature: %s", got)
			}
		})
	}
}
