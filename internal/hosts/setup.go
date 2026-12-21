// SPDX-License-Identifier: Elastic-2.0

package hosts

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runners"
)

// setupTimeout is how long a setup may run: apt and the downloads take longer than a check.
const setupTimeout = 45 * time.Minute

// Capacity is the slots of one agent type of a runner.
type Capacity struct {
	AgentType gen.AgentType
	Slots     int
}

// RegisterParams is what the setup tells the registrar about the runner.
type RegisterParams struct {
	Name     string
	Account  string
	Capacity []Capacity
}

// Registration is the runner of a host with a fresh token.
type Registration struct {
	RunnerID uuid.UUID
	// Token is shown to the setup once. Keep it out of every message.
	Token string
	// Created is false when the runner of the host existed and only its token changed.
	Created bool
}

// Registrar makes the runner of a host, or rotates the token of the one it has.
type Registrar interface {
	Register(ctx context.Context, hostID uuid.UUID, p RegisterParams) (Registration, error)
}

// SetupSteps builds the steps of a setup. The package setup implements it: it
// imports this package, so the handlers get it by a setter.
type SetupSteps interface {
	Steps(t Target, hostID uuid.UUID, body gen.HostSetup) ([]Step, error)
}

// SetSetup turns the setup on. Call it before the handlers serve. Without it a setup answers 409.
func (h *Handlers) SetSetup(s SetupSteps) { h.setup = s }

// Registrar returns the registrar of the handlers.
func (h *Handlers) Registrar() Registrar { return registrar{h} }

type registrar struct{ h *Handlers }

// Register creates the runner of the host, or reuses the one the host has and
// rotates its token, in one transaction.
func (r registrar) Register(ctx context.Context, hostID uuid.UUID, p RegisterParams) (Registration, error) {
	var out Registration
	err := db.InTx(ctx, r.h.pool, func(q *sqlcgen.Queries) error {
		existing, err := q.GetHostRunnerID(ctx, hostID)
		if err != nil {
			return fmt.Errorf("get host runner: %w", err)
		}
		if existing != nil {
			tok, err := runners.RotateToken(ctx, q, *existing, nil)
			switch {
			case err == nil:
				out = Registration{RunnerID: *existing, Token: tok}
				return nil
			case !isNotFound(err):
				return err
			}
		}
		caps := make([]gen.RunnerCapacity, len(p.Capacity))
		for i, c := range p.Capacity {
			caps[i] = gen.RunnerCapacity{AgentType: c.AgentType, Slots: c.Slots}
		}
		id, tok, err := runners.Register(ctx, q, runners.RegisterParams{Name: p.Name, Account: p.Account, Enabled: true, ReadAccess: true, Capacity: caps})
		if err != nil {
			return err
		}
		if err := q.SetHostRunner(ctx, sqlcgen.SetHostRunnerParams{ID: hostID, RunnerID: &id}); err != nil {
			return fmt.Errorf("set host runner: %w", err)
		}
		out = Registration{RunnerID: id, Token: tok, Created: true}
		return nil
	})
	if err != nil {
		return Registration{}, err
	}
	r.h.bus.Publish(events.Event{Kind: events.KindRunner, ID: out.RunnerID})
	r.h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	return out, nil
}

func isNotFound(err error) bool {
	pe, ok := err.(*problem.Error) //nolint:errorlint // problem.ErrNotFound is returned as is.
	return ok && pe.Code == problem.ErrNotFound.Code
}

var (
	envLine      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=.*$`)
	commitOrTag  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	branchNames  = map[string]bool{"main": true, "master": true, "develop": true, "dev": true, "trunk": true, "head": true}
	repositoryID = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)?$`)
)

// ValidateSetup checks the form of a setup. A field error names the field and
// never holds a value, because the logins in it are secrets.
func ValidateSetup(s *gen.HostSetup) []gen.FieldError {
	var out []gen.FieldError
	bad := func(field string, code gen.FieldErrorCode) { out = append(out, problem.Field("setup."+field, code)) }
	if strings.TrimSpace(s.RunnerName) == "" {
		bad("runner_name", gen.Required)
	}
	if len(s.AllowedRepositories) == 0 {
		bad("allowed_repositories", gen.Required)
	}
	for i, r := range s.AllowedRepositories {
		if !repositoryID.MatchString(r) {
			bad(fmt.Sprintf("allowed_repositories[%d]", i), gen.InvalidFormat)
		}
	}
	if s.ClaudeSlots != nil && (*s.ClaudeSlots < 1 || *s.ClaudeSlots > 50) {
		bad("claude_slots", gen.OutOfRange)
	}
	for _, f := range []struct {
		name string
		v    *string
	}{{"claude_env", s.ClaudeEnv}, {"mise_env", s.MiseEnv}} {
		if f.v == nil {
			continue
		}
		for line := range strings.SplitSeq(*f.v, "\n") {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") && !envLine.MatchString(line) {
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
		if json.Unmarshal([]byte(*f.v), &m) != nil || m == nil {
			bad(f.name, gen.InvalidFormat)
		}
	}
	if s.SigningKey != nil && strings.TrimSpace(*s.SigningKey) != "" {
		if _, err := ssh.ParseRawPrivateKey([]byte(*s.SigningKey)); err != nil {
			bad("signing_key", gen.InvalidFormat)
		}
	}
	if s.Plugins != nil {
		for i, p := range *s.Plugins {
			if !commitOrTag.MatchString(p.Ref) || branchNames[strings.ToLower(p.Ref)] || strings.HasPrefix(p.Ref, "refs/heads/") {
				bad(fmt.Sprintf("plugins[%d].ref", i), gen.InvalidRef)
			}
			if strings.Count(p.Plugin, "@") != 1 {
				bad(fmt.Sprintf("plugins[%d].plugin", i), gen.InvalidFormat)
			}
		}
	}
	return out
}

// signInSeparator splits the agent type from its command in a line of the sign-in message.
const signInSeparator = ": "

// SignInMessage is the message of the sign-in step: one command per agent.
func SignInMessage(list []gen.HostSignIn) string {
	var b strings.Builder
	b.WriteString("Sign in to each agent on the host, as the user windkraft. Then raise the slots of Codex and Antigravity on the Runners page.\n")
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
