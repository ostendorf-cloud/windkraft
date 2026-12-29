// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/secrets"
)

// commonEnv are the variables of the runner every agent gets: the shell, the
// locale, the directories, the network and where git, signing and gh find their
// configuration. They hold paths and addresses. A name that ends in * is a prefix.
var commonEnv = []string{
	"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "LC_*", "TZ", "TMPDIR", "TMP", "TEMP", "XDG_*",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
	"GIT_CONFIG_GLOBAL", "GIT_SSH_COMMAND", "SSH_AUTH_SOCK", "GNUPGHOME", "GH_CONFIG_DIR", "DBUS_SESSION_BUS_ADDRESS",
}

// envAllow says which variables of the runner one agent program gets.
type envAllow struct {
	// own are the variables of the program, extra the ones the settings name.
	own, extra []string
	// usage is set when the runner collects usage: the telemetry settings of the host then stay here.
	usage bool
}

func (r *Runner) envAllow(a agent.Adapter) envAllow {
	return envAllow{own: a.EnvVars(), extra: r.o.AgentEnv, usage: r.o.Usage}
}

func (e envAllow) allows(name string) bool {
	// What the runner sets itself never comes from its environment.
	if name == "TERM" || name == agent.EnvRunMarker || strings.HasPrefix(name, "WINDKRAFT_") {
		return false
	}
	// The switches the runner sets in its own process, so its own calls of agy
	// and Claude Code, such as the status command, keep them. They are no secrets.
	if name == agent.EnvAgyNoUpdate || name == agent.EnvClaudeNoUpdate {
		return true
	}
	if slices.Contains(e.extra, name) || matches(commonEnv, name) {
		return true
	}
	// The settings of mise, but none of its tokens.
	if strings.HasPrefix(name, "MISE_") && !secrets.SecretName(name) {
		return true
	}
	if e.usage && strings.HasPrefix(name, "OTEL_") {
		return false
	}
	return matches(e.own, name)
}

// AgentGets reports whether a variable of the runner reaches an agent of this
// program without being named in the settings. The host setup is tested with it.
func AgentGets(a agent.Adapter, name string) bool {
	return envAllow{own: a.EnvVars()}.allows(name)
}

func matches(patterns []string, name string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool {
		if prefix, ok := strings.CutSuffix(p, "*"); ok {
			return strings.HasPrefix(name, prefix)
		}
		return p == name
	})
}

// withheld names the variables of an environment no agent of this runner gets.
// The settings of the runner itself are not listed.
func (r *Runner) withheld(environ []string) []string {
	var names []string
	for _, kv := range environ {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" || name == "TERM" || name == agent.EnvRunMarker || strings.HasPrefix(name, config.Prefix) {
			continue
		}
		if !slices.ContainsFunc(r.o.Adapters, func(a agent.Adapter) bool { return r.envAllow(a).allows(name) }) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// logWithheld says at start which variables no agent gets, so a build that
// misses one is easy to explain. It never logs a value.
func (r *Runner) logWithheld(environ []string) {
	if names := r.withheld(environ); len(names) > 0 {
		r.log.Info("variables of the runner that no agent gets: name one with --agent-env when a build needs it", "names", names)
	}
}

func hookEnv(env []string, dir string) []string {
	if dir == "" {
		return env
	}
	return append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0="+dir)
}
