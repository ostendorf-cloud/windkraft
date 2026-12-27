// SPDX-License-Identifier: Elastic-2.0

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
)

// SignInTimeout is how long a status command may run.
const SignInTimeout = 30 * time.Second

// States of a sign-in.
const (
	StateSignedIn  = "signed_in"
	StateSignedOut = "signed_out"
	StateUnknown   = "unknown"
)

// Kinds of a sign-in.
const (
	KindSubscription = "subscription"
	KindAPIKey       = "api_key"
)

// Reasons of a status. They are fixed codes and never text of a program.
const (
	ReasonIncomplete    = "incomplete_credentials"
	ReasonNotSignedIn   = "not_signed_in"
	ReasonStatusFailed  = "status_failed"
	ReasonStatusTimeout = "status_timeout"
	ReasonNoSignIn      = "no_sign_in"
)

// SignInStatus is what a host knows about the login of one agent program.
type SignInStatus struct {
	// State is signed_in, signed_out or unknown.
	State string
	// Kind is subscription or api_key for a signed in host, else empty.
	Kind string
	// EndsAt is when the sign-in ends, when the program names it.
	EndsAt *time.Time
	// Reason is a fixed code that says why the state is not signed_in.
	Reason string
}

// SignInReporter is implemented by an adapter that can read the sign-in state
// of its program without cost. The environment is the one of a run, so the
// command sees the same configuration directory and the same key variables.
// run starts the command, in the box of a sign-in check. Nil starts it on the
// host.
type SignInReporter interface {
	SignInStatus(ctx context.Context, env []string, run checks.Exec) SignInStatus
}

// SignInPrompt is what the person needs to finish a sign-in at the vendor.
type SignInPrompt struct {
	URL      string
	UserCode string
}

// SignInStarter is implemented by an adapter whose program signs in without
// anything that must be relayed back: the person enters a code at the vendor.
type SignInStarter interface {
	// SignInCommand is the command of the sign-in.
	SignInCommand() Command
	// ParseSignInPrompt reads the link and the code from the output of the
	// command. It returns false while the screen does not hold both.
	ParseSignInPrompt(screen []byte) (SignInPrompt, bool)
}

// presentEnv tells whether one of the variables is set to a value in env. It
// reads the presence and never keeps the value.
func presentEnv(env []string, names ...string) bool {
	return valueEnv(env, func(string) bool { return true }, names...)
}

// valueEnv tells whether one of the variables is set to a value that ok accepts.
func valueEnv(env []string, ok func(value string) bool, names ...string) bool {
	for _, kv := range env {
		name, value, found := strings.Cut(kv, "=")
		if !found || value == "" {
			continue
		}
		for _, n := range names {
			if name == n && ok(value) {
				return true
			}
		}
	}
	return false
}

// statusResult is the outcome of a status command.
type statusResult struct {
	out []byte
	// errOut is standard error. It can hold a masked key: it stays in memory and is never logged,
	// returned or put into an error.
	errOut   []byte
	exit     int
	timedOut bool
	failed   bool // the command did not start or ended in a way that says nothing
}

// runStatus runs a status command with the given environment and the timeout
// of a status. Both outputs stay in memory. run starts the command when it is
// set, with an environment of its own.
func runStatus(ctx context.Context, env []string, run checks.Exec, path string, args ...string) statusResult {
	cctx, cancel := context.WithTimeout(ctx, SignInTimeout)
	defer cancel()
	if run != nil {
		out, err := run(cctx, path, args...)
		switch {
		case cctx.Err() != nil:
			return statusResult{timedOut: true}
		case err != nil || out.ExitCode < 0:
			return statusResult{failed: true}
		}
		return statusResult{out: []byte(out.Stdout), errOut: []byte(out.Stderr), exit: out.ExitCode}
	}
	cmd := exec.CommandContext(cctx, path, args...) //nolint:gosec // The program is the one of the adapter and the arguments are fixed.
	cmd.Env = env
	cmd.WaitDelay = waitDelay
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if cctx.Err() != nil {
		return statusResult{timedOut: true}
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return statusResult{out: out.Bytes(), errOut: errOut.Bytes()}
	case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0:
		return statusResult{out: out.Bytes(), errOut: errOut.Bytes(), exit: exitErr.ExitCode()}
	default:
		return statusResult{failed: true}
	}
}

// errLine tells whether a line of standard error starts with prefix.
func (r statusResult) errLine(prefix string) bool {
	for line := range bytes.Lines(r.errOut) {
		if bytes.HasPrefix(line, []byte(prefix)) {
			return true
		}
	}
	return false
}

// failedStatus is the status for a command that gave no usable answer.
func (r statusResult) failedStatus() SignInStatus {
	if r.timedOut {
		return SignInStatus{State: StateUnknown, Reason: ReasonStatusTimeout}
	}
	return SignInStatus{State: StateUnknown, Reason: ReasonStatusFailed}
}

// exitStatus maps the exit code of a status command that signals with it: 0 is
// signed in, 1 is signed out, anything else says nothing.
func (r statusResult) exitStatus(keyed bool) SignInStatus {
	switch {
	case r.timedOut || r.failed:
		return r.failedStatus()
	case r.exit == 0:
		kind := KindSubscription
		if keyed {
			kind = KindAPIKey
		}
		return SignInStatus{State: StateSignedIn, Kind: kind}
	case r.exit == 1:
		return SignInStatus{State: StateSignedOut, Reason: ReasonNotSignedIn}
	}
	return r.failedStatus()
}

// claudeStatus is the JSON of `claude auth status`.
type claudeStatus struct {
	LoggedIn       *bool  `json:"loggedIn"`
	AuthMethod     string `json:"authMethod"`
	LoginExpiresAt string `json:"loginExpiresAt"`
	APIKeySource   string `json:"apiKeySource"`
}

// ParseClaudeStatus reads the output of `claude auth status`.
func ParseClaudeStatus(out []byte) SignInStatus {
	var s claudeStatus
	if err := json.Unmarshal(bytes.TrimSpace(out), &s); err != nil || s.LoggedIn == nil {
		return SignInStatus{State: StateUnknown, Reason: ReasonStatusFailed}
	}
	if !*s.LoggedIn {
		return SignInStatus{State: StateSignedOut, Reason: ReasonNotSignedIn}
	}
	source := strings.ToLower(strings.TrimSpace(s.APIKeySource))
	if s.AuthMethod == "api_key" || (source != "" && source != "none") {
		return SignInStatus{State: StateSignedIn, Kind: KindAPIKey}
	}
	st := SignInStatus{State: StateSignedIn, Kind: KindSubscription}
	if t, err := time.Parse(time.RFC3339, s.LoginExpiresAt); err == nil {
		t = t.UTC()
		st.EndsAt = &t
	}
	return st
}

// SignInStatus runs `claude auth status`. The command exits 1 when nobody is signed in and
// still prints its JSON, so the output decides and not the exit code.
func (c Claude) SignInStatus(ctx context.Context, env []string, run checks.Exec) SignInStatus {
	r := runStatus(ctx, env, run, c.Binary, "auth", "status")
	if r.timedOut || r.failed {
		return r.failedStatus()
	}
	return ParseClaudeStatus(r.out)
}

// codexKey is the variable whose API key `codex exec` uses, before any stored login. It does not use
// OPENAI_API_KEY (checked with Codex CLI 0.179.0).
const codexKey = "CODEX_API_KEY"

// SignInStatus runs `codex login status`. The command ignores codexKey, so the adapter looks for it
// itself. It writes its answer to standard error: a stored API key shows only there. With codexKey
// set, exit 1 counts as signed in only for `Not logged in`, because Codex also exits 1 when it
// cannot start or cannot load its configuration.
func (c Codex) SignInStatus(ctx context.Context, env []string, run checks.Exec) SignInStatus {
	r := runStatus(ctx, env, run, c.Binary, "login", "status")
	keyed := valueEnv(env, func(v string) bool { return strings.TrimSpace(v) != "" }, codexKey)
	if !keyed && !r.failed && !r.timedOut && r.exit == 0 {
		if kind, exists := storedCodexKind(CodexHome(env)); exists {
			if kind == "" {
				return SignInStatus{State: StateSignedOut, Reason: ReasonIncomplete}
			}
			return SignInStatus{State: StateSignedIn, Kind: kind}
		}
	}
	if keyed && r.exit == 1 && r.errLine("Not logged in") {
		return SignInStatus{State: StateSignedIn, Kind: KindAPIKey}
	}
	return r.exitStatus(keyed || r.errLine("API key configured"))
}

// agyKeys are the variables that make agy use a key instead of a login.
var agyKeys = []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}

// SignInStatus runs `agy login --status`. The kind is api_key when a key variable
// or AGY_ADC_AUTH=true is set.
func (a Antigravity) SignInStatus(ctx context.Context, env []string, run checks.Exec) SignInStatus {
	keyed := presentEnv(env, agyKeys...) || valueEnv(env, func(v string) bool { return v == "true" }, "AGY_ADC_AUTH")
	return runStatus(ctx, env, run, a.Binary, "login", "--status").exitStatus(keyed)
}

// SignInStatus is unknown: OpenCode has no sign-in of its own.
func (OpenCode) SignInStatus(context.Context, []string, checks.Exec) SignInStatus {
	return SignInStatus{State: StateUnknown, Reason: ReasonNoSignIn}
}

// signInURL and userCodeShape are what the device sign-in of Codex prints.
var (
	signInURL     = regexp.MustCompile(`https://[^\s"'<>]+`)
	userCodeShape = regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4,6}$`)
)

// CodexSignInURLPrefix is the only place a link of the Codex sign-in may point to.
const CodexSignInURLPrefix = "https://auth.openai.com/"

// SignInCommand is `codex login --device-auth`, the sign-in without a code to relay.
func (c Codex) SignInCommand() Command {
	return Command{Path: c.Binary, Args: []string{"login", "--device-auth"}}
}

// ParseSignInPrompt reads the link and the one-time code from the screen of
// `codex login --device-auth`. The link must start with CodexSignInURLPrefix and
// the code must have the shape of a device code. It returns false until the
// screen holds both.
func (Codex) ParseSignInPrompt(screen []byte) (SignInPrompt, bool) {
	text := ansiSequence.ReplaceAllString(string(screen), "")
	var p SignInPrompt
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if p.URL == "" {
			if u := signInURL.FindString(line); strings.HasPrefix(u, CodexSignInURLPrefix) {
				p.URL = strings.TrimRight(u, ".,)")
				continue
			}
		}
		if p.UserCode == "" {
			for _, word := range strings.Fields(line) {
				if userCodeShape.MatchString(word) {
					p.UserCode = word
					break
				}
			}
		}
	}
	return p, p.URL != "" && p.UserCode != ""
}
