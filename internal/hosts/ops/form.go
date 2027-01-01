// SPDX-License-Identifier: Elastic-2.0

package ops

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	runnerlogin "github.com/ostendorf-cloud/windkraft/internal/runnerlogin/form"
)

var (
	envLine      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=.*$`)
	repositoryID = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)?$`)
)

// The bounds of the contract. The server has no request validator, so they are checked here.
const (
	maxRunnerName   = 60
	maxRepositories = 100
	maxRepository   = 140
	maxEnv          = 8192
	maxJSON         = 65536
)

// ValidRepository reports whether a string can be an entry of the list of allowed repositories.
func ValidRepository(r string) bool { return len(r) <= maxRepository && repositoryID.MatchString(r) }

// ValidateSetup checks the form of a setup. A field error names the field and
// never holds a value, because the logins in it are secrets.
func ValidateSetup(s *gen.HostSetup) []gen.FieldError {
	if s == nil || (s.Agents == nil && s.AddAgent == nil) {
		return []gen.FieldError{problem.Field("setup.agents", gen.Required)}
	}
	if s.AddAgent != nil {
		if !s.AddAgent.Valid() || *s != (gen.HostSetup{AddAgent: s.AddAgent}) {
			return []gen.FieldError{problem.Field("setup.add_agent", gen.InvalidFormat)}
		}
		return nil
	}
	var out []gen.FieldError
	bad := func(field string, code gen.FieldErrorCode) { out = append(out, problem.Field("setup."+field, code)) }
	// line checks a value that must stay on one line, within its length.
	line := func(field string, v *string, limit int) {
		if v == nil {
			return
		}
		if code, ok := runnerlogin.CheckLine(*v, limit); !ok {
			bad(field, code)
		}
	}
	// A missing name means the name of the host. A given one must be a name.
	if n := s.RunnerName; n != nil {
		switch {
		case strings.TrimSpace(*n) == "":
			bad("runner_name", gen.Required)
		case len(*n) > maxRunnerName:
			bad("runner_name", gen.TooLong)
		case runnerlogin.HasControl(*n):
			bad("runner_name", gen.InvalidFormat)
		}
	}
	if list := s.AllowedRepositories; list != nil {
		if len(*list) > maxRepositories {
			bad("allowed_repositories", gen.TooLong)
		}
		for i, r := range *list {
			if !ValidRepository(r) {
				bad(fmt.Sprintf("allowed_repositories[%d]", i), gen.InvalidFormat)
			}
		}
	}
	for _, f := range []struct {
		name  string
		slots *int
	}{{"claude_slots", s.ClaudeSlots}, {"codex_slots", s.CodexSlots}, {"antigravity_slots", s.AntigravitySlots}} {
		if f.slots != nil && (*f.slots < 1 || *f.slots > 50) {
			bad(f.name, gen.OutOfRange)
		}
	}
	line("git_name", s.GitName, runnerlogin.MaxShort)
	line("git_email", s.GitEmail, runnerlogin.MaxShort)
	line("gh_token", s.GhToken, runnerlogin.MaxToken)
	for _, f := range []struct {
		name string
		v    *string
		max  int
	}{{"claude_env", s.ClaudeEnv, maxEnv}, {"mise_env", s.MiseEnv, maxEnv}} {
		if f.v == nil {
			continue
		}
		if len(*f.v) > f.max {
			bad(f.name, gen.TooLong)
			continue
		}
		for l := range strings.SplitSeq(*f.v, "\n") {
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") && (!envLine.MatchString(l) || runnerlogin.HasControl(l)) {
				bad(f.name, gen.InvalidFormat)
				break
			}
		}
	}
	for _, f := range []struct {
		name string
		v    *string
	}{{"claude_settings", s.ClaudeSettings}, {"claude_json", s.ClaudeJson}} {
		if f.v == nil || strings.TrimSpace(*f.v) == "" {
			continue
		}
		var m map[string]any
		switch {
		case len(*f.v) > maxJSON:
			bad(f.name, gen.TooLong)
		case json.Unmarshal([]byte(*f.v), &m) != nil || m == nil:
			bad(f.name, gen.InvalidFormat)
		}
	}
	if s.SigningKey != nil && strings.TrimSpace(*s.SigningKey) != "" {
		if f := runnerlogin.SigningKeyError("setup.signing_key", *s.SigningKey); f != nil {
			out = append(out, *f)
		}
	}
	if s.Plugins != nil {
		out = append(out, runnerlogin.PluginErrors("setup.plugins", *s.Plugins)...)
	}
	return out
}

// signInSeparator splits the agent type from its command in a line of the sign-in message.
const signInSeparator = ": "

// SignInMessage is the message of the sign-in step: one command per agent.
func SignInMessage(list []gen.HostSignIn) string {
	if len(list) == 0 {
		return "No agent program was chosen, so there is nothing to sign in to."
	}
	var b strings.Builder
	b.WriteString("Choose the account of each agent and sign in on the page Hosts, in the section Accounts and sign-in of this host. A signed-out agent gets no run, and neither does one without an account. The commands to sign in on the host, as the user windkraft:\n")
	for _, s := range list {
		fmt.Fprintf(&b, "%s%s%s\n", s.AgentType, signInSeparator, s.Command)
	}
	return strings.TrimSpace(b.String())
}

// SignInFromMessage reads the commands back from the message of the sign-in step.
func SignInFromMessage(msg string) []gen.HostSignIn {
	var out []gen.HostSignIn
	for line := range strings.SplitSeq(msg, "\n") {
		t, cmd, ok := strings.Cut(line, signInSeparator)
		if ok && (t == "claude" || t == "codex" || t == "antigravity") {
			out = append(out, gen.HostSignIn{AgentType: gen.AgentType(t), Command: cmd})
		}
	}
	return out
}
