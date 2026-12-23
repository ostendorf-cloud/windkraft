// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A box has no SSH key, so no rule of the host may lead git to GitHub over SSH.
func TestTheGitOfABoxReachesGitHubOverHTTPS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	host := filepath.Join(dir, "host")
	config := `[url "git@github.com:"]
	insteadOf = https://github.com/
	pushInsteadOf = https://github.com/
[url "ssh://git@github.com/"]
	pushInsteadOf = https://github.com/
[url "git@github.com:acme/"]
	insteadOf = https://github.com/acme/
[url "ssh://git@ssh.github.com:443/"]
	insteadOf = https://github.com/
[url "https://mirror.example.com/"]
	insteadOf = https://example.com/
`
	if err := os.WriteFile(host, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	hg, err := readHostGit(t.Context(), []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + host, "HOME=" + dir})
	if err != nil {
		t.Fatal(err)
	}
	box := filepath.Join(dir, "box")
	if err := os.WriteFile(box, hg.boxConfig(""), 0o600); err != nil {
		t.Fatal(err)
	}
	resolve := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), "git", args...) //nolint:gosec // fixed arguments of the test
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+box, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	resolve("init", "--quiet")
	for i, url := range []string{"https://github.com/acme/widgets.git", "git@github.com:acme/widgets.git", "https://github.com/o/r.git"} {
		name := "r" + string(rune('a'+i))
		resolve("remote", "add", name, url)
		want := strings.Replace(url, "git@github.com:", "https://github.com/", 1)
		for _, args := range [][]string{{"remote", "get-url", name}, {"remote", "get-url", "--push", name}} {
			if got := resolve(args...); got != want {
				t.Errorf("%v of %s = %s, want %s", args, url, got, want)
			}
		}
	}
	resolve("remote", "add", "other", "https://example.com/x.git")
	if got := resolve("remote", "get-url", "other"); got != "https://mirror.example.com/x.git" {
		t.Errorf("another rule of the host is lost: %s", got)
	}
}
