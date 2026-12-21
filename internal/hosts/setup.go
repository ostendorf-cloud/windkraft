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
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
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

// Registrar makes the runner of a host, or rotates the token of the one it has, and controls it.
type Registrar interface {
	// HasRunner reports whether the host still points to a runner. A runner deleted in the app
	// leaves the host without one.
	HasRunner(ctx context.Context, hostID uuid.UUID) (bool, error)
	Register(ctx context.Context, hostID uuid.UUID, p RegisterParams) (Registration, error)
	// Enabled reports whether the runner of the host is enabled. It is false without a runner.
	Enabled(ctx context.Context, hostID uuid.UUID) (bool, error)
	// SetEnabled enables or disables the runner of the host and returns what it was. A host
	// without a runner changes nothing and returns false.
	SetEnabled(ctx context.Context, hostID uuid.UUID, enabled bool) (was bool, err error)
	// LiveRuns counts the runs that are starting or running on the runner of the host.
	LiveRuns(ctx context.Context, hostID uuid.UUID) (int, error)
	// CutOff disables the runner of the host, makes its token useless, ends its connection and
	// takes it from the host. The runner row stays as history. Without a runner it does nothing.
	CutOff(ctx context.Context, hostID uuid.UUID) error
	// RunnerOwnsToken reports whether the hash is the token hash of the runner of the host.
	RunnerOwnsToken(ctx context.Context, hostID uuid.UUID, tokenHash []byte) (bool, error)
	// TaskNumbers returns the number of each task that exists.
	TaskNumbers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]int64, error)
}

// Dropper ends the live connection of a runner. The runner hub is one.
type Dropper interface{ Drop(runnerID uuid.UUID) }

// SetHub sets the hub that ends the connection of a runner that was cut off. Call it before the
// handlers serve. Without a hub nothing is dropped.
func (h *Handlers) SetHub(d Dropper) { h.hub = d }

// SetupSteps builds the steps of the operations on a host. The package setup implements it: it
// imports this package, so the handlers get it by a setter.
type SetupSteps interface {
	Steps(t Target, hostID uuid.UUID, body gen.HostSetup) ([]Step, error)
	// UpdateSteps builds the steps that bring a host that was set up from here to the current versions.
	UpdateSteps(t Target, hostID uuid.UUID) ([]Step, error)
	// RemoveSteps builds the steps that take the runner from a host that was set up from here.
	RemoveSteps(t Target, hostID uuid.UUID) ([]Step, error)
}

// SetSetup turns the setup on. Call it before the handlers serve. Without it a setup answers 409.
func (h *Handlers) SetSetup(s SetupSteps) { h.setup = s }

// Registrar returns the registrar of the handlers.
func (h *Handlers) Registrar() Registrar { return registrar{h} }

type registrar struct{ h *Handlers }

// HasRunner reports whether hosts.runner_id is set.
func (r registrar) HasRunner(ctx context.Context, hostID uuid.UUID) (bool, error) {
	id, err := sqlcgen.New(r.h.pool).GetHostRunnerID(ctx, hostID)
	if err != nil {
		return false, fmt.Errorf("get host runner: %w", err)
	}
	return id != nil, nil
}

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

// Enabled reports whether the runner of the host is enabled.
func (r registrar) Enabled(ctx context.Context, hostID uuid.UUID) (bool, error) {
	q := sqlcgen.New(r.h.pool)
	id, err := q.GetHostRunnerIDNoLock(ctx, hostID)
	if err != nil {
		return false, fmt.Errorf("get host runner: %w", err)
	}
	if id == nil {
		return false, nil
	}
	on, err := q.GetRunnerEnabled(ctx, *id)
	if db.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get runner: %w", err)
	}
	return on, nil
}

// SetEnabled sets runners.enabled of the runner of the host, in one transaction.
func (r registrar) SetEnabled(ctx context.Context, hostID uuid.UUID, enabled bool) (bool, error) {
	var was bool
	var runnerID *uuid.UUID
	err := db.InTx(ctx, r.h.pool, func(q *sqlcgen.Queries) error {
		id, err := q.GetHostRunnerID(ctx, hostID)
		if err != nil {
			return fmt.Errorf("get host runner: %w", err)
		}
		if id == nil {
			return nil
		}
		was, err = q.GetRunnerEnabled(ctx, *id)
		if db.IsNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("get runner: %w", err)
		}
		if _, err := q.SetRunnerEnabled(ctx, sqlcgen.SetRunnerEnabledParams{ID: *id, Enabled: enabled}); err != nil {
			return fmt.Errorf("set runner enabled: %w", err)
		}
		runnerID = id
		return nil
	})
	if err != nil {
		return false, err
	}
	if runnerID != nil {
		r.h.bus.Publish(events.Event{Kind: events.KindRunner, ID: *runnerID})
		r.h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	}
	return was, nil
}

// LiveRuns counts the live runs of the runner of the host.
func (r registrar) LiveRuns(ctx context.Context, hostID uuid.UUID) (int, error) {
	return r.h.liveRuns(ctx, sqlcgen.New(r.h.pool), hostID)
}

// liveRuns counts the live runs of the runner of a host. A host without a runner has none.
func (h *Handlers) liveRuns(ctx context.Context, q *sqlcgen.Queries, hostID uuid.UUID) (int, error) {
	id, err := q.GetHostRunnerIDNoLock(ctx, hostID)
	if err != nil {
		return 0, fmt.Errorf("get host runner: %w", err)
	}
	if id == nil {
		return 0, nil
	}
	runs, err := q.ListLiveRunsOfRunner(ctx, *id)
	if err != nil {
		return 0, fmt.Errorf("list live runs: %w", err)
	}
	return len(runs), nil
}

// CutOff ends the registration of the host in one transaction: the runner is disabled, its token is
// replaced by one nobody knows, and the host forgets it. The hub then ends the connection, so the
// old token stops working at once. The runner row stays, because runs and tasks refer to it.
func (r registrar) CutOff(ctx context.Context, hostID uuid.UUID) error {
	var runnerID *uuid.UUID
	err := db.InTx(ctx, r.h.pool, func(q *sqlcgen.Queries) error {
		id, err := q.GetHostRunnerID(ctx, hostID)
		if err != nil {
			return fmt.Errorf("get host runner: %w", err)
		}
		if id == nil {
			return nil
		}
		if _, err := q.SetRunnerEnabled(ctx, sqlcgen.SetRunnerEnabledParams{ID: *id, Enabled: false}); err != nil {
			return fmt.Errorf("disable runner: %w", err)
		}
		// The new token is dropped: nobody learns it.
		if _, err := runners.RotateToken(ctx, q, *id, nil); err != nil && !isNotFound(err) {
			return err
		}
		if err := q.SetHostRunner(ctx, sqlcgen.SetHostRunnerParams{ID: hostID, RunnerID: nil}); err != nil {
			return fmt.Errorf("clear host runner: %w", err)
		}
		runnerID = id
		return nil
	})
	if err != nil {
		return err
	}
	if runnerID == nil {
		return nil
	}
	if r.h.hub != nil {
		r.h.hub.Drop(*runnerID)
	}
	r.h.bus.Publish(events.Event{Kind: events.KindRunner, ID: *runnerID})
	r.h.bus.Publish(events.Event{Kind: events.KindHost, ID: hostID})
	return nil
}

// RunnerOwnsToken reports whether the runner that has this token hash is the runner of the host.
func (r registrar) RunnerOwnsToken(ctx context.Context, hostID uuid.UUID, tokenHash []byte) (bool, error) {
	q := sqlcgen.New(r.h.pool)
	id, err := q.GetHostRunnerIDNoLock(ctx, hostID)
	if err != nil {
		return false, fmt.Errorf("get host runner: %w", err)
	}
	if id == nil {
		return false, nil
	}
	owner, err := q.GetRunnerByTokenHash(ctx, tokenHash)
	if db.IsNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get runner by token: %w", err)
	}
	return owner.ID == *id, nil
}

// TaskNumbers returns the numbers of the tasks of the ids that exist.
func (r registrar) TaskNumbers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	rows, err := sqlcgen.New(r.h.pool).ListTaskNumbers(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list task numbers: %w", err)
	}
	out := make(map[uuid.UUID]int64, len(rows))
	for _, row := range rows {
		out[row.ID] = row.Number
	}
	return out, nil
}

func isNotFound(err error) bool {
	pe, ok := err.(*problem.Error) //nolint:errorlint // problem.ErrNotFound is returned as is.
	return ok && pe.Code == problem.ErrNotFound.Code
}

var (
	envLine       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=.*$`)
	repositoryID  = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)?$`)
	marketplaceID = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	pluginID      = regexp.MustCompile(`^[A-Za-z0-9_.-]+@[A-Za-z0-9_.-]+$`)
)

// The bounds of the contract. The server has no request validator, so they are checked here.
const (
	maxRunnerName   = 60
	maxRepositories = 100
	maxRepository   = 140
	maxPlugins      = 20
	maxShort        = 200
	maxKey          = 16384
	maxToken        = 1000
	maxEnv          = 8192
	maxJSON         = 65536
)

// hasControl reports whether a value holds a control character such as a newline.
func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// ValidateSetup checks the form of a setup. A field error names the field and
// never holds a value, because the logins in it are secrets.
func ValidateSetup(s *gen.HostSetup) []gen.FieldError {
	var out []gen.FieldError
	bad := func(field string, code gen.FieldErrorCode) { out = append(out, problem.Field("setup."+field, code)) }
	// line checks a value that must stay on one line, within its length.
	line := func(field string, v *string, limit int) {
		switch {
		case v == nil:
		case len(*v) > limit:
			bad(field, gen.TooLong)
		case hasControl(*v):
			bad(field, gen.InvalidFormat)
		}
	}
	name := strings.TrimSpace(s.RunnerName)
	switch {
	case name == "":
		bad("runner_name", gen.Required)
	case len(s.RunnerName) > maxRunnerName:
		bad("runner_name", gen.TooLong)
	case hasControl(s.RunnerName):
		bad("runner_name", gen.InvalidFormat)
	}
	switch {
	case len(s.AllowedRepositories) == 0:
		bad("allowed_repositories", gen.Required)
	case len(s.AllowedRepositories) > maxRepositories:
		bad("allowed_repositories", gen.TooLong)
	}
	for i, r := range s.AllowedRepositories {
		if len(r) > maxRepository || !repositoryID.MatchString(r) {
			bad(fmt.Sprintf("allowed_repositories[%d]", i), gen.InvalidFormat)
		}
	}
	if s.ClaudeSlots != nil && (*s.ClaudeSlots < 1 || *s.ClaudeSlots > 50) {
		bad("claude_slots", gen.OutOfRange)
	}
	line("git_name", s.GitName, maxShort)
	line("git_email", s.GitEmail, maxShort)
	line("gh_token", s.GhToken, maxToken)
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
			if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") && (!envLine.MatchString(l) || hasControl(l)) {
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
		if len(*s.SigningKey) > maxKey {
			bad("signing_key", gen.TooLong)
		} else if _, err := ssh.ParseRawPrivateKey([]byte(*s.SigningKey)); err != nil {
			bad("signing_key", gen.InvalidFormat)
		}
	}
	if s.Plugins != nil {
		if len(*s.Plugins) > maxPlugins {
			bad("plugins", gen.TooLong)
		}
		for i, p := range *s.Plugins {
			if len(p.Marketplace) > maxRepository || !marketplaceID.MatchString(p.Marketplace) {
				bad(fmt.Sprintf("plugins[%d].marketplace", i), gen.InvalidFormat)
			}
			// A tag or a full commit, never a branch: the rule of decision 0001.
			if len(p.Ref) > 100 || !wire.ValidSkillsRef(p.Ref) {
				bad(fmt.Sprintf("plugins[%d].ref", i), gen.InvalidRef)
			}
			if len(p.Plugin) > maxRepository || !pluginID.MatchString(p.Plugin) {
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
