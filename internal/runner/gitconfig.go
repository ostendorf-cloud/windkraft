// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
)

// hostGit is what the git configuration of the runner user says that a box needs.
type hostGit struct {
	// keep are the settings a box takes over, in the order of the host.
	keep [][2]string
	// values are the last value of each setting.
	values map[string]string
}

// githubOverSSH matches the start of an SSH address of GitHub.
var githubOverSSH = regexp.MustCompile(`(?i)^((git\+)?ssh://([^/@]*@)?(ssh\.)?github\.com(:[0-9]+)?(/|$)|([^/@:]+@)?(ssh\.)?github\.com:)`)

// takenOver are the settings of the host that a box gets as they are. Hooks,
// aliases, includes and credential helpers of the host stay outside.
func takenOver(key string) bool {
	switch {
	case slices.Contains([]string{"user.name", "user.email", "commit.gpgsign", "tag.gpgsign", "init.defaultbranch", "core.autocrlf"}, key):
		return true
	case strings.HasPrefix(key, "filter.lfs."):
		return true
	case strings.HasPrefix(key, "url.") && (strings.HasSuffix(key, ".insteadof") || strings.HasSuffix(key, ".pushinsteadof")):
		// A box has no SSH key: a rule that leads to GitHub over SSH would
		// break every fetch and push.
		return !githubOverSSH.MatchString(key[len("url."):strings.LastIndex(key, ".")])
	}
	return false
}

// readHostGit reads the global configuration of git with the environment of the runner.
func readHostGit(ctx context.Context, env []string) (hostGit, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "config", "--global", "--includes", "--list", "-z")
	cmd.Dir = os.TempDir()
	cmd.Env = config.ChildEnv(env, "LC_ALL=C")
	out, err := cmd.Output()
	g := hostGit{values: map[string]string{}}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 128 {
			return g, nil // there is no global configuration
		}
		return g, fmt.Errorf("read the git configuration of the runner user: %w", err)
	}
	for _, entry := range strings.Split(string(out), "\x00") {
		key, value, ok := strings.Cut(entry, "\n")
		if !ok {
			value = "true"
		}
		if key == "" {
			continue
		}
		g.values[key] = value
		if takenOver(key) {
			g.keep = append(g.keep, [2]string{key, value})
		}
	}
	return g, nil
}

func quoteGitConfig(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
}

// boxConfig is the global git configuration of a box: the identity of the host
// user, gh as the login for GitHub, GitHub addresses over https and, with a key,
// signatures through the agent of the runner.
func (g hostGit) boxConfig(signingKey string) []byte {
	var b strings.Builder
	set := func(key, value string) {
		first, last := strings.Index(key, "."), strings.LastIndex(key, ".")
		section := key[:first]
		if first != last {
			section += " " + quoteGitConfig(key[first+1:last])
		}
		fmt.Fprintf(&b, "[%s]\n\t%s = %s\n", section, key[last+1:], quoteGitConfig(value))
	}
	for _, kv := range g.keep {
		set(kv[0], kv[1])
	}
	set("credential.https://github.com.helper", "!gh auth git-credential")
	set("url.https://github.com/.insteadof", "git@github.com:")
	set("url.https://github.com/.insteadof", "ssh://git@github.com/")
	if signingKey != "" {
		set("gpg.format", "ssh")
		set("user.signingkey", signingKey)
	}
	return []byte(b.String())
}

// signs tells whether the host signs every commit.
func (g hostGit) signs() bool {
	switch strings.ToLower(g.values["commit.gpgsign"]) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}
