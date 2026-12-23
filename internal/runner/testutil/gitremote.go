// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Git runs git in a directory and fails the test on an error. It returns the output.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return GitEnv(t, nil, dir, args...)
}

// GitEnv is Git with variables added to the environment of this process.
func GitEnv(t *testing.T, env []string, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...) //nolint:gosec // a test helper with fixed programs
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// SigningKey makes an SSH key without a passphrase in dir and returns its path.
func SigningKey(t *testing.T, dir string) string {
	t.Helper()
	key := filepath.Join(dir, "signing-key")
	if out, err := exec.CommandContext(t.Context(), "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil { //nolint:gosec // fixed arguments, a path of the test
		t.Fatalf("make a signing key: %v\n%s", err, out)
	}
	return key
}

// SignWith makes the key at path the signing key of the git user of GitRemote.
// Call GitRemote first.
func SignWith(t *testing.T, key string) {
	t.Helper()
	SignWithEnv(t, nil, key)
}

// SignWithEnv is SignWith for the git user of GitRemoteEnv, whose variables env
// holds.
func SignWithEnv(t *testing.T, env []string, key string) {
	t.Helper()
	GitEnv(t, env, filepath.Dir(key), "config", "--global", "user.signingkey", filepath.ToSlash(key))
	GitEnv(t, env, filepath.Dir(key), "config", "--global", "gpg.format", "ssh")
}

// GitRemote creates a bare repository with the branch main and one commit, and
// points every https://github.com/ and git@github.com: URL at a directory of
// the test through the global git configuration. It returns the bare repository
// of owner/name. The test must not run in parallel, because it sets the
// environment. A test that runs in parallel uses GitRemoteEnv.
func GitRemote(t *testing.T, owner, name string) string {
	t.Helper()
	bare, env := GitRemoteEnv(t, owner, name)
	for _, kv := range env {
		key, value, _ := strings.Cut(kv, "=")
		t.Setenv(key, value)
	}
	return bare
}

// GitRemoteEnv is GitRemote for a test that runs in parallel. It sets nothing:
// it returns the variables that select the git configuration, for every program
// of the test that runs git.
func GitRemoteEnv(t *testing.T, owner, name string) (string, []string) {
	t.Helper()
	base := t.TempDir()
	config := filepath.Join(base, "gitconfig")
	// A git configuration reads a backslash as an escape, so the path has forward slashes.
	hosted := filepath.ToSlash(filepath.Join(base, "hosted")) + "/"
	content := "[user]\n\tname = Test Runner\n\temail = runner@example.com\n" +
		"[commit]\n\tgpgsign = false\n[init]\n\tdefaultBranch = main\n" +
		"[protocol \"file\"]\n\tallow = always\n" +
		"[url \"" + hosted + "\"]\n\tinsteadOf = https://github.com/\n\tinsteadOf = git@github.com:\n"
	if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{configVariable + "=" + config, "GIT_CONFIG_NOSYSTEM=1"}

	return seedRemote(t, env, base, hosted, owner, name), env
}

const configVariable = "GIT_CONFIG_GLOBAL"

// hostedDir is the directory of the repositories of the git configuration that
// env selects, or of the one of this process when env selects none.
func hostedDir(t *testing.T, env []string) string {
	t.Helper()
	config := os.Getenv(configVariable)
	for _, kv := range env {
		if value, ok := strings.CutPrefix(kv, configVariable+"="); ok {
			config = value
		}
	}
	if config == "" {
		t.Fatal("call GitRemote or GitRemoteEnv first")
	}
	return filepath.ToSlash(filepath.Join(filepath.Dir(config), "hosted")) + "/"
}

// AddGitRemote creates one more bare repository next to the one of GitRemote,
// with the branch main and one commit. Call GitRemote first.
func AddGitRemote(t *testing.T, owner, name string) string {
	t.Helper()
	return AddGitRemoteEnv(t, nil, owner, name)
}

// AddGitRemoteEnv is AddGitRemote next to the repository of GitRemoteEnv, whose
// variables env holds.
func AddGitRemoteEnv(t *testing.T, env []string, owner, name string) string {
	t.Helper()
	return seedRemote(t, env, t.TempDir(), hostedDir(t, env), owner, name)
}

func seedRemote(t *testing.T, env []string, seedBase, hosted, owner, name string) string {
	t.Helper()
	bare := filepath.Join(hosted, owner, name+".git")
	if err := os.MkdirAll(bare, 0o700); err != nil { //nolint:gosec // The path lies in the temporary directory of the test.
		t.Fatal(err)
	}
	GitEnv(t, env, bare, "init", "--bare", "--quiet")

	seed := filepath.Join(seedBase, "seed")
	if err := os.MkdirAll(seed, 0o700); err != nil {
		t.Fatal(err)
	}
	GitEnv(t, env, seed, "init", "--quiet", "-b", "main")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("hello "+owner+"/"+name+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	GitEnv(t, env, seed, "add", "README.md")
	GitEnv(t, env, seed, "commit", "--quiet", "-m", "chore: seed")
	GitEnv(t, env, seed, "push", "--quiet", bare, "main:main")
	return bare
}

// RedirectGitHub adds to the global git configuration of the test a rule that
// points addresses with the given prefixes at the directory of bare, a
// repository of GitRemote. FakeGH replaces the configuration of GitRemote, so a
// test that needs both calls GitRemote, then FakeGH, then this.
func RedirectGitHub(t *testing.T, bare string, prefixes ...string) {
	t.Helper()
	config := os.Getenv("GIT_CONFIG_GLOBAL")
	if config == "" {
		t.Fatal("RedirectGitHub needs a global git configuration of the test")
	}
	hosted := filepath.ToSlash(filepath.Dir(filepath.Dir(bare))) + "/"
	section := "\n[url \"" + hosted + "\"]\n"
	for _, p := range prefixes {
		section += "\tinsteadOf = " + p + "\n"
	}
	f, err := os.OpenFile(config, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // the configuration of the test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(section); err != nil {
		t.Fatal(err)
	}
}
