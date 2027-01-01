// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hostwire"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// Options is what the server brings to a setup.
type Options struct {
	// Version is the version of the server. The runner binary of this release is installed.
	Version string
	// ServerURL is the public URL the runner connects to.
	ServerURL string
	// Registrar makes or rotates the runner of the host.
	Registrar ops.Registrar
	// SelfProgram is the path of the running program. The runner is installed from it, so a machine
	// that runs the steps needs it. The server, which only reads the release, leaves it empty.
	SelfProgram string
}

// Setup builds the steps of a setup, an update and a remove.
type Setup struct {
	opt Options
	v   Versions
	// drain is how an update waits for the runs of the runner to end.
	drain drainConfig
	// reconnect is how the hardening waits for the second connection.
	reconnect reconnectConfig
	// smoke is how long the smoke run of the agent programs may take.
	smoke smokeConfig
	// restart is how an update waits for the restarted service.
	restart restartConfig
	// connect is how an operation waits until the server sees the runner connected.
	connect connectConfig
}

// New returns a Setup. It fails when versions.yaml is broken.
func New(opt Options) (*Setup, error) {
	v, err := LoadVersions()
	if err != nil {
		return nil, err
	}
	return &Setup{opt: opt, v: v, drain: defaultDrain, reconnect: defaultReconnect, smoke: defaultSmoke, restart: defaultRestart, connect: defaultConnect}, nil
}

// state is what the steps of one operation share. It lives in memory and ends with the operation.
type state struct {
	plan   *hostwire.PluginPlan
	s      *Setup
	body   gen.HostSetup
	hostID uuid.UUID
	h      host
	// target is how the machine was reached: the hardening proves with a new connection that it
	// still can be.
	target ops.Target
	// Facts of the host, read once.
	arch, osID, osVersion string
	probed                bool
	// version is the release of the runner binary, without a leading v.
	version string
	// token is the token of the runner for the step that writes it. It is never in a message.
	token string
	// forced is set once the logins step wrote the files that cannot be compared.
	forced bool
	// checked is set once the check of the runner passed in this operation. checkNote is what its
	// message says then.
	checked   bool
	checkNote string
	// workSaved is set once the runner said that the work of every task is pushed.
	workSaved bool
	// smokeNote is the message of the smoke run, set once it ran in this operation.
	smokeNote string
	// The facts of an update, read or done by its steps.
	disabledByDrain, drained, reenabled bool
	// sync is what the operation takes from the stored login.
	sync          storeSync
	nativeApplied bool
	// boxApplied is set once the box step did what it can for the box.
	boxApplied bool
	// unitChanged is set from the write of the unit of the runner until the restart.
	unitChanged bool
	// Remove: set once the registration was cut off.
	cutOff bool
}

// Steps returns the steps of a setup: the system check, then the setup itself, which ends with
// the check of the runner, the sign-in commands, the wait for the connection of the runner and the
// smoke run of the agent programs.
// A login field and the plugins that the form does not send come from the store.
func (s *Setup) Steps(t ops.Target, hostID uuid.UUID, body gen.HostSetup, login ops.HostLogin) ([]ops.Step, error) {
	st := &state{s: s, body: body, hostID: hostID, target: t, version: strings.TrimPrefix(s.opt.Version, "v")}
	if body.AddAgent != nil {
		return st.addSteps(), nil
	}
	st.useStore(login)
	steps := ops.CheckSteps()
	if t.WSL {
		steps = append(steps, WSLSteps()...)
		steps = append(steps, st.step("wsl-clock", st.wslClockCheck, st.wslClockApply))
	}
	steps = append(steps,
		st.step("user", st.userCheck, st.userApply),
		st.step("apt-repositories", st.reposCheck, st.reposApply),
		st.step("packages", st.packagesCheck, st.packagesApply),
		st.step("box", st.boxCheck, st.boxApply),
		// A host is secured before a login or a token reaches it.
		st.step("security-updates", st.updatesCheck, st.updatesApply),
		st.step("firewall", st.firewallCheck, st.firewallApply),
		st.step("ssh", st.sshCheck, st.sshApply),
		st.programStep(st.uv()),
		st.programStep(st.mise()),
		st.programStep(st.gh()),
		st.step("agents", st.agentsCheck, st.agentsApply),
		st.step("runner-binary", st.binaryCheck, st.binaryApply),
		st.step("register", st.registerCheck, st.registerApply),
		st.step("logins", st.loginsCheck, st.loginsApply),
		st.noteSent(st.step("plugins", st.pluginsCheck, st.pluginsApply)),
		st.step("service", st.serviceCheck, st.serviceApply),
		st.runnerCheckStep(),
		st.oldCachesStep(),
		ops.Step{Key: "sign-in", Check: func(ctx context.Context, _ *ops.Session) (bool, string, error) {
			// The check of the runner passed, so the user has a complete login.
			if err := s.opt.Registrar.SetHasLogin(ctx, hostID, true); err != nil {
				return false, "", err
			}
			return true, ops.SignInMessage(SignInCommands(body)), nil
		}},
		// It only waits: a new runner connects by itself, and a restart could end a live run of a
		// host that is set up again.
		st.connectedStep(false),
		// Last: it takes minutes, and the sign-in commands are recorded before it.
		st.smokeRunStep(),
	)
	return steps, nil
}

// claudeChosen reports whether Claude Code is chosen. A missing value means yes.
func claudeChosen(a *gen.HostSetupAgents) bool { return a == nil || a.Claude == nil || *a.Claude }

// SignInCommands lists the command to sign in for each chosen agent.
func SignInCommands(body gen.HostSetup) []gen.HostSignIn {
	var out []gen.HostSignIn
	if claudeChosen(body.Agents) {
		out = append(out, gen.HostSignIn{AgentType: gen.Claude, Command: "sudo -u windkraft -i claude auth login"})
	}
	if body.Agents.Codex != nil && *body.Agents.Codex {
		out = append(out, gen.HostSignIn{AgentType: gen.Codex, Command: "sudo -u windkraft -i codex login --device-auth"})
	}
	if body.Agents.Antigravity != nil && *body.Agents.Antigravity {
		out = append(out, gen.HostSignIn{AgentType: gen.Antigravity, Command: "sudo -u windkraft -i agy login --no-browser"})
	}
	return out
}

// minSecret is the length from which the value of a NAME=value line is hidden in messages.
const minSecret = 6

// envValues lists the values of the NAME=value lines of a text, each also without the quotes
// around it, which systemd takes away.
func envValues(text string) []string {
	var out []string
	for line := range strings.SplitSeq(text, "\n") {
		_, v, ok := strings.Cut(line, "=")
		if v = strings.TrimSpace(v); !ok || len(v) < minSecret {
			continue
		}
		out = append(out, v)
		if n := len(v); (v[0] == '"' || v[0] == '\'') && v[n-1] == v[0] && n-2 >= minSecret {
			out = append(out, v[1:n-1])
		}
	}
	return out
}

// secretsOf lists the login values of a setup.
func secretsOf(b gen.HostSetup) []string {
	var out []string
	for _, p := range []*string{b.GitName, b.GitEmail, b.SigningKey, b.GhToken, b.ClaudeEnv, b.MiseEnv, b.ClaudeSettings, b.ClaudeJson} {
		if p != nil && *p != "" {
			out = append(out, *p)
			// The output of a command is trimmed before it is searched.
			if t := strings.TrimSpace(*p); t != *p && t != "" {
				out = append(out, t)
			}
			out = append(out, envValues(*p)...)
		}
	}
	// A command can print single lines of the key. The lines that frame it are no secret.
	if b.SigningKey != nil {
		for line := range strings.SplitSeq(*b.SigningKey, "\n") {
			if line = strings.TrimSpace(line); len(line) >= 16 && !strings.HasPrefix(line, "-----") {
				out = append(out, line)
			}
		}
	}
	return out
}

type (
	checkFn func(ctx context.Context) (ok bool, message string, err error)
	applyFn func(ctx context.Context) error
)

// step adapts a check and an apply to the steps of the hosts package. The step
// that ends the system check sets the remote, so these steps read it from the session.
func (st *state) step(key string, check checkFn, apply applyFn) ops.Step {
	out := ops.Step{
		Key: key,
		Check: func(ctx context.Context, s *ops.Session) (bool, string, error) {
			st.h.r = s.Remote
			return check(ctx)
		},
	}
	// A step without an apply only reports: when it does not hold, it fails.
	if apply != nil {
		out.Apply = func(ctx context.Context, s *ops.Session) error {
			st.h.r = s.Remote
			return apply(ctx)
		}
	}
	return out
}

var osReleaseKey = regexp.MustCompile(`^([A-Z_]+)=(.*)$`)

// probe reads the architecture and the release of the host once.
func (st *state) probe(ctx context.Context) error {
	if st.probed {
		return nil
	}
	res, err := st.h.run(ctx, "read the architecture", "uname -m")
	if err != nil {
		return err
	}
	switch strings.TrimSpace(res.Stdout) {
	case "x86_64":
		st.arch = "amd64"
	case "aarch64":
		st.arch = "arm64"
	default:
		return fmt.Errorf("the architecture %q is not supported", strings.TrimSpace(res.Stdout))
	}
	res, err = st.h.run(ctx, "read /etc/os-release", "cat /etc/os-release")
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(res.Stdout, "\n") {
		m := osReleaseKey.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		switch m[1] {
		case "ID":
			st.osID = strings.Trim(m[2], `"'`)
		case "VERSION_ID":
			st.osVersion = strings.Trim(m[2], `"'`)
		}
	}
	st.probed = true
	return nil
}

var semver = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// releaseVersion is the version of the runner binary, or an error when the server has no release version.
func (st *state) releaseVersion() (string, error) {
	if !semver.MatchString(st.version) {
		return "", fmt.Errorf("this server has no release version (%q), so it cannot know which runner binary to install: run a released build", st.s.opt.Version)
	}
	return st.version, nil
}
