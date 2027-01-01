// SPDX-License-Identifier: Elastic-2.0

package wire

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Sign-in states and kinds.
const (
	SignedIn  = "signed_in"
	SignedOut = "signed_out"
	Unknown   = "unknown"

	KindSubscription = "subscription"
	KindAPIKey       = "api_key"
)

// Outcomes of a sign-in the runner started.
const (
	SignInOK       = "ok"
	SignInFailed   = "failed"
	SignInTimeout  = "timeout"
	SignInCanceled = "canceled"
)

// SignInReasons are the fixed codes a sign-in frame may carry. A frame never
// carries text of a program.
var SignInReasons = []string{
	"not_signed_in", "incomplete_credentials", "status_failed", "status_timeout", "no_sign_in", // the status
	"program_missing", "no_prompt", "start_failed", "exited", "canceled", "timeout", "runner_disconnected", // the end of a sign-in
}

// Limits of the sign-in frames.
const (
	// MaxSignInStatuses is how many logins a status frame lists at most: the default ones and the further accounts.
	MaxSignInStatuses = MaxAccounts + 20
	// MaxSignInURL is the longest link of a prompt.
	MaxSignInURL = 500
	// SignInLimit is how long a sign-in lasts at most.
	SignInLimit = 15 * time.Minute
)

// userCodePattern is the shape of a one-time code of a device sign-in.
var userCodePattern = regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4,6}$`)

// SignInURLHosts are the hosts a link of the sign-in of an agent type may point to.
// An agent type that is not listed has no sign-in from the app.
var SignInURLHosts = map[gen.AgentType][]string{
	gen.Codex: {"auth.openai.com"},
}

// HasWebSignIn tells whether an agent type can be signed in from the web app.
func HasWebSignIn(t gen.AgentType) bool { _, ok := SignInURLHosts[t]; return ok }

// SignInStatusEntry is the sign-in state of one agent type.
type SignInStatusEntry struct {
	AgentType gen.AgentType `json:"agent_type"`
	// Login is empty for the default login.
	Login  string     `json:"login,omitempty"`
	State  string     `json:"state"`
	Kind   string     `json:"kind,omitempty"`
	EndsAt *time.Time `json:"ends_at,omitempty"`
	Reason string     `json:"reason,omitempty"`
}

// SignInStatus reports the sign-in state of every agent type of the runner.
// An older runner does not send it and its state stays unknown.
type SignInStatus struct {
	Type     string              `json:"type"`
	Statuses []SignInStatusEntry `json:"statuses"`
}

// SignInPrompt carries the link and the one-time code of a sign-in the runner
// started. The code is meant for the person who started the sign-in and goes
// nowhere else: the server keeps it in memory.
type SignInPrompt struct {
	Type      string    `json:"type"`
	SignInID  uuid.UUID `json:"sign_in_id"`
	URL       string    `json:"url"`
	UserCode  string    `json:"user_code"`
	ExpiresAt time.Time `json:"expires_at"`
}

// SignInFinished ends a sign-in.
type SignInFinished struct {
	Type     string    `json:"type"`
	SignInID uuid.UUID `json:"sign_in_id"`
	Outcome  string    `json:"outcome"`
	Reason   string    `json:"reason,omitempty"`
}

// SignInCheck asks the runner for a fresh sign_in_status.
type SignInCheck struct {
	Type string `json:"type"`
}

// SignInStart asks the runner to start the sign-in of an agent type.
type SignInStart struct {
	Type      string        `json:"type"`
	SignInID  uuid.UUID     `json:"sign_in_id"`
	AgentType gen.AgentType `json:"agent_type"`
	// Login is empty for the default login.
	Login string `json:"login,omitempty"`
}

// SignInCancel ends a sign-in.
type SignInCancel struct {
	Type     string    `json:"type"`
	SignInID uuid.UUID `json:"sign_in_id"`
}

func validReason(reason string) bool { return reason == "" || slices.Contains(SignInReasons, reason) }

// Validate checks one entry of a status frame.
func (e SignInStatusEntry) Validate() error {
	var errs []error
	if !e.AgentType.Valid() {
		errs = append(errs, fmt.Errorf("unknown agent type %q", e.AgentType))
	}
	if e.Login != "" && !ValidLogin(e.Login) {
		errs = append(errs, errors.New("login does not match the pattern"))
	}
	if e.State != SignedIn && e.State != SignedOut && e.State != Unknown {
		errs = append(errs, errors.New("state is not signed_in, signed_out or unknown"))
	}
	if e.Kind != "" && e.Kind != KindSubscription && e.Kind != KindAPIKey {
		errs = append(errs, errors.New("kind is not subscription or api_key"))
	}
	if !validReason(e.Reason) {
		errs = append(errs, errors.New("reason is not a known code"))
	}
	return errors.Join(errs...)
}

// Validate checks a status frame as a whole. A server may instead keep the
// entries that pass: see Valid.
func (s *SignInStatus) Validate() error {
	if len(s.Statuses) > MaxSignInStatuses {
		return fmt.Errorf("sign_in_status lists more than %d logins", MaxSignInStatuses)
	}
	var errs []error
	for i, e := range s.Statuses {
		if err := e.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("statuses[%d]: %w", i, err))
		}
	}
	return errors.Join(errs...)
}

// Valid returns the entries of a status frame that pass, at most one per agent type and login.
func (s *SignInStatus) Valid() []SignInStatusEntry {
	var out []SignInStatusEntry
	for i, e := range s.Statuses {
		if i >= MaxSignInStatuses {
			break
		}
		if e.Validate() != nil || slices.ContainsFunc(out, func(o SignInStatusEntry) bool { return o.AgentType == e.AgentType && o.Login == e.Login }) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ValidSignInURL tells whether a link is an https link to a host the agent type may use.
func ValidSignInURL(t gen.AgentType, raw string) bool {
	hosts, ok := SignInURLHosts[t]
	if !ok || len(raw) > MaxSignInURL || strings.ContainsAny(raw, " \t\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	return slices.Contains(hosts, u.Hostname())
}

// ValidUserCode tells whether a text has the shape of a one-time code.
func ValidUserCode(code string) bool { return userCodePattern.MatchString(code) }

// Validate checks a prompt of a sign-in of the given agent type.
func (p *SignInPrompt) Validate(t gen.AgentType) error {
	var errs []error
	if p.SignInID == uuid.Nil {
		errs = append(errs, errors.New("sign_in_id is required"))
	}
	if !ValidSignInURL(t, p.URL) {
		errs = append(errs, errors.New("url is not a link this agent type may use"))
	}
	if !ValidUserCode(p.UserCode) {
		errs = append(errs, errors.New("user_code does not have the shape of a one-time code"))
	}
	if p.ExpiresAt.IsZero() {
		errs = append(errs, errors.New("expires_at is required"))
	}
	return errors.Join(errs...)
}

// Validate checks the end of a sign-in.
func (f *SignInFinished) Validate() error {
	var errs []error
	if f.SignInID == uuid.Nil {
		errs = append(errs, errors.New("sign_in_id is required"))
	}
	switch f.Outcome {
	case SignInOK, SignInFailed, SignInTimeout, SignInCanceled:
	default:
		errs = append(errs, errors.New("outcome is not ok, failed, timeout or canceled"))
	}
	if !validReason(f.Reason) {
		errs = append(errs, errors.New("reason is not a known code"))
	}
	return errors.Join(errs...)
}

// Validate checks a start frame of a sign-in.
func (s *SignInStart) Validate() error {
	var errs []error
	if s.SignInID == uuid.Nil {
		errs = append(errs, errors.New("sign_in_id is required"))
	}
	if s.Login != "" && !ValidLogin(s.Login) {
		errs = append(errs, errors.New("login does not match the pattern"))
	}
	if !HasWebSignIn(s.AgentType) {
		errs = append(errs, fmt.Errorf("agent type %q has no sign-in from the app", s.AgentType))
	}
	return errors.Join(errs...)
}
