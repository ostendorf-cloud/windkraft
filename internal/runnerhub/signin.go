// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Errors of the sign-in operations.
var (
	// ErrProgramMissing means the latest hello omitted the requested program.
	ErrProgramMissing = errors.New("agent program missing")
	// ErrSignInUnsupported is returned when the agent type has no sign-in from the app, or the
	// runner does not report sign-in state and has none.
	ErrSignInUnsupported = errors.New("the runner has no sign-in from the app for this agent type")
	// ErrSignInBusy is returned when a sign-in of the account runs on the runner.
	ErrSignInBusy = errors.New("a sign-in of this account runs already")
)

// Sign-in states.
const (
	SignInStarting  = "starting"
	SignInWaiting   = "waiting"
	SignInSucceeded = "succeeded"
	SignInFailed    = "failed"
	SignInExpired   = "expired"
	SignInCanceled  = "canceled"
)

// signInRetention is how long the hub keeps a sign-in that ended, so a client
// can read its end. Link and code are gone by then.
const signInRetention = 15 * time.Minute

// SignIn is a sign-in the hub started on a runner. It lives in memory only. The
// link and the code stay in it until the sign-in ends or its time is over, and
// nothing writes them to the database or to a log.
type SignIn struct {
	ID        uuid.UUID
	RunnerID  uuid.UUID
	AgentType gen.AgentType
	// Account is the account that signs in, and Login its login directory, empty for the default login.
	Account   string
	Login     string
	State     string
	URL       string
	UserCode  string
	ExpiresAt time.Time
	Reason    string
}

func (s *SignIn) active() bool { return s.State == SignInStarting || s.State == SignInWaiting }

// end moves the sign-in to a final state and drops the link and the code.
func (s *SignIn) end(state, reason string) {
	s.State, s.Reason, s.URL, s.UserCode = state, reason, "", ""
}

type signInSession struct {
	SignIn
	stopExpiry func() bool
}

// signInStatuses is the sign-in state a connected runner reported.
type signInStatuses struct {
	name string
	// entries and accounts are keyed by "agent type/login".
	entries  map[string]wire.SignInStatusEntry
	accounts map[string]string
}

// signInCheckLimit is how long the hub waits for the answer to a sign-in check. A status command
// may take 30 seconds, and a second check can follow one that runs already.
const signInCheckLimit = 75 * time.Second

// signInCheck is a sign-in check the hub asked for and has no answer to yet.
type signInCheck struct {
	stopExpiry func() bool
}

func loginKey(agentType, login string) string { return agentType + "/" + login }

// signInStore holds the sign-ins in memory. The lock of the hub guards it.
type signInStore struct {
	sessions map[uuid.UUID]*signInSession
	statuses map[uuid.UUID]signInStatuses
	checks   map[uuid.UUID]*signInCheck
}

// RequestSignInCheck asks a runner for a fresh sign-in state. Until the answer is there,
// SignInChecking is true for the runner.
func (h *Hub) RequestSignInCheck(runnerID uuid.UUID) error {
	c := h.conn(runnerID)
	if c == nil {
		return engine.ErrRunnerGone
	}
	if !c.reportsSignIn.Load() {
		return ErrSignInUnsupported
	}
	check := &signInCheck{}
	h.mu.Lock()
	// The check is stored before the frame is sent, so that a fast answer ends it.
	if h.conns[runnerID] != c {
		h.mu.Unlock()
		return engine.ErrRunnerGone
	}
	h.endSignInCheckLocked(runnerID)
	h.signIns.checks[runnerID] = check
	check.stopExpiry = h.clock.AfterFunc(signInCheckLimit, func() { h.expireSignInCheck(runnerID, check) })
	h.mu.Unlock()
	if err := c.sendJSON(wire.SignInCheck{Type: wire.TypeSignInCheck}); err != nil {
		h.expireSignInCheck(runnerID, check)
		return err
	}
	h.publish(events.KindRunner, runnerID, nil)
	return nil
}

// SignInChecking tells whether the hub waits for the answer to a sign-in check of the runner.
func (h *Hub) SignInChecking(runnerID uuid.UUID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.signIns.checks[runnerID]
	return ok
}

// endSignInCheckLocked forgets the check of a runner and reports whether there was one. The
// caller holds h.mu.
func (h *Hub) endSignInCheckLocked(runnerID uuid.UUID) bool {
	check, ok := h.signIns.checks[runnerID]
	if ok {
		check.stopExpiry()
		delete(h.signIns.checks, runnerID)
	}
	return ok
}

// expireSignInCheck ends a check that got no answer. A newer check of the runner stays.
func (h *Hub) expireSignInCheck(runnerID uuid.UUID, check *signInCheck) {
	h.mu.Lock()
	if h.signIns.checks[runnerID] != check {
		h.mu.Unlock()
		return
	}
	h.endSignInCheckLocked(runnerID)
	h.mu.Unlock()
	h.publish(events.KindRunner, runnerID, nil)
}

// StartSignIn starts the sign-in of one login of an agent type on a runner.
func (h *Hub) StartSignIn(runnerID uuid.UUID, agentType gen.AgentType, account, login string) (SignIn, error) {
	if !wire.HasWebSignIn(agentType) {
		return SignIn{}, ErrSignInUnsupported
	}
	c := h.conn(runnerID)
	if c == nil {
		return SignIn{}, engine.ErrRunnerGone
	}
	if !slices.Contains(c.agentTypes, string(agentType)) {
		return SignIn{}, ErrProgramMissing
	}
	if !c.reportsSignIn.Load() || (login != "" && !c.accounts) {
		return SignIn{}, ErrSignInUnsupported
	}
	now := h.clock.Now()
	sess := &signInSession{SignIn: SignIn{
		ID: uuid.New(), RunnerID: runnerID, AgentType: agentType, Account: account, Login: login, State: SignInStarting, ExpiresAt: now.Add(wire.SignInLimit),
	}}
	h.mu.Lock()
	for _, other := range h.signIns.sessions {
		if other.RunnerID == runnerID && other.AgentType == agentType && other.Login == login && other.active() {
			h.mu.Unlock()
			return SignIn{}, ErrSignInBusy
		}
	}
	h.signIns.sessions[sess.ID] = sess
	sess.stopExpiry = h.clock.AfterFunc(wire.SignInLimit, func() { h.expireSignIn(sess.ID) })
	view := sess.SignIn
	h.mu.Unlock()
	if login != "" {
		// The runner reports the state of an account only when it knows it.
		c.syncAccounts(c.hctx)
	}
	if err := c.sendJSON(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: sess.ID, AgentType: agentType, Login: login}); err != nil {
		h.mu.Lock()
		sess.stopExpiry()
		delete(h.signIns.sessions, sess.ID)
		h.mu.Unlock()
		return SignIn{}, err
	}
	h.publish(events.KindRunner, runnerID, nil)
	return view, nil
}

// GetSignIn returns a sign-in of a runner.
func (h *Hub) GetSignIn(runnerID, id uuid.UUID) (SignIn, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sess, ok := h.signIns.sessions[id]
	if !ok || sess.RunnerID != runnerID {
		return SignIn{}, false
	}
	return sess.SignIn, true
}

// CancelSignIn ends a sign-in. A sign-in that ended already is returned as it is.
func (h *Hub) CancelSignIn(runnerID, id uuid.UUID) (SignIn, bool) {
	h.mu.Lock()
	sess, ok := h.signIns.sessions[id]
	if !ok || sess.RunnerID != runnerID {
		h.mu.Unlock()
		return SignIn{}, false
	}
	wasActive := sess.active()
	if wasActive {
		h.endSignInLocked(sess, SignInCanceled, "canceled")
	}
	view := sess.SignIn
	h.mu.Unlock()
	if wasActive {
		h.cancelOnRunner(runnerID, id)
		h.publish(events.KindRunner, runnerID, nil)
	}
	return view, true
}

func (h *Hub) cancelOnRunner(runnerID, id uuid.UUID) {
	if c := h.conn(runnerID); c != nil {
		_ = c.sendJSON(wire.SignInCancel{Type: wire.TypeSignInCancel, SignInID: id}) // a runner that is gone has nothing to cancel
	}
}

// endSignInLocked moves a sign-in to a final state and schedules its removal. The caller holds h.mu.
func (h *Hub) endSignInLocked(sess *signInSession, state, reason string) {
	sess.end(state, reason)
	if sess.stopExpiry != nil {
		sess.stopExpiry()
	}
	id := sess.ID
	sess.stopExpiry = h.clock.AfterFunc(signInRetention, func() {
		h.mu.Lock()
		delete(h.signIns.sessions, id)
		h.mu.Unlock()
	})
}

// expireSignIn ends a sign-in whose time is over.
func (h *Hub) expireSignIn(id uuid.UUID) {
	h.mu.Lock()
	sess, ok := h.signIns.sessions[id]
	if !ok || !sess.active() {
		h.mu.Unlock()
		return
	}
	h.endSignInLocked(sess, SignInExpired, "timeout")
	runnerID := sess.RunnerID
	h.mu.Unlock()
	h.cancelOnRunner(runnerID, id)
	h.publish(events.KindRunner, runnerID, nil)
}

// endRunnerSignIns ends the sign-ins of a runner that is gone and forgets its state. The caller
// publishes the event of the disconnect.
func (h *Hub) endRunnerSignIns(runnerID uuid.UUID) {
	h.mu.Lock()
	for _, sess := range h.signIns.sessions {
		if sess.RunnerID == runnerID && sess.active() {
			h.endSignInLocked(sess, SignInFailed, "runner_disconnected")
		}
	}
	delete(h.signIns.statuses, runnerID)
	h.endSignInCheckLocked(runnerID)
	h.mu.Unlock()
}

// onSignInStatus stores the sign-in state a runner reported. Entries that do not
// pass validation are left out. The state of an agent type the runner left out is
// reset to unknown unless Codex is waiting for a positive sign-in.
func (c *conn) onSignInStatus(f *wire.SignInStatus) bool {
	h := c.h
	entries := f.Valid()
	c.reportsSignIn.Store(true)
	now := h.clock.Now()
	reported := make([]string, 0, len(entries))
	byLogin := make(map[string]wire.SignInStatusEntry, len(entries))
	for _, e := range entries {
		if e.Login != "" && !c.accounts {
			continue
		}
		key := loginKey(string(e.AgentType), e.Login)
		reported = append(reported, key)
		byLogin[key] = e
		var kind, reason *string
		if e.Kind != "" {
			kind = &e.Kind
		}
		if e.Reason != "" {
			reason = &e.Reason
		}
		var ends *time.Time
		if e.EndsAt != nil {
			t := e.EndsAt.UTC()
			ends = &t
		}
		err := h.q.SetCapacitySignIn(c.hctx, sqlcgen.SetCapacitySignInParams{
			RunnerID: c.runnerID, AgentType: string(e.AgentType), Login: e.Login, State: e.State, Kind: kind, EndsAt: ends, Reason: reason, CheckedAt: &now,
		})
		if err != nil {
			h.log.WarnContext(c.hctx, "could not store a sign-in state", "runner_id", c.runnerID, "agent_type", string(e.AgentType), "error", err)
		}
	}
	if err := h.q.ResetCapacitySignIn(c.hctx, sqlcgen.ResetCapacitySignInParams{RunnerID: c.runnerID, Reported: reported}); err != nil {
		h.log.WarnContext(c.hctx, "could not reset the sign-in state", "runner_id", c.runnerID, "error", err)
	}
	c.markAccountsOutdated(c.hctx)
	accounts := map[string]string{}
	rows, err := h.q.ListRunnerCapacities(c.hctx, []uuid.UUID{c.runnerID})
	if err != nil {
		h.log.WarnContext(c.hctx, "could not read the accounts of a runner", "runner_id", c.runnerID, "error", err)
	}
	for _, r := range rows {
		if r.Account != nil {
			accounts[loginKey(r.AgentType, r.Login)] = *r.Account
		}
	}
	h.mu.Lock()
	var before map[string]wire.SignInStatusEntry
	if cur, ok := h.signIns.statuses[c.runnerID]; ok {
		before = cur.entries
	}
	requested := false
	if h.conns[c.runnerID] == c {
		h.signIns.statuses[c.runnerID] = signInStatuses{name: c.name, entries: byLogin, accounts: accounts}
		requested = h.endSignInCheckLocked(c.runnerID)
	}
	h.mu.Unlock()
	// The answer to a check is news also when it equals the last report: clients wait for it, and
	// a replaced account reset the stored state.
	if requested || !sameSignIn(before, byLogin) {
		h.publish(events.KindRunner, c.runnerID, nil)
	}
	return true
}

// sameSignIn compares two reports, leaving out the check time.
func sameSignIn(a, b map[string]wire.SignInStatusEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for k, x := range a {
		y, ok := b[k]
		if !ok || x.State != y.State || x.Kind != y.Kind || x.Reason != y.Reason || (x.EndsAt == nil) != (y.EndsAt == nil) ||
			(x.EndsAt != nil && !x.EndsAt.Equal(*y.EndsAt)) {
			return false
		}
	}
	return true
}

// onSignInPrompt keeps the link and the code of a sign-in in memory. A prompt that does
// not fit the sign-in ends it. Nothing of the prompt is logged.
func (c *conn) onSignInPrompt(f *wire.SignInPrompt) bool {
	h := c.h
	h.mu.Lock()
	sess, ok := h.signIns.sessions[f.SignInID]
	if !ok || sess.RunnerID != c.runnerID || !sess.active() {
		h.mu.Unlock()
		return true
	}
	if err := f.Validate(sess.AgentType); err != nil {
		h.endSignInLocked(sess, SignInFailed, "no_prompt")
		agentType := sess.AgentType
		h.mu.Unlock()
		h.log.WarnContext(c.hctx, "a runner sent a sign-in prompt that is not valid", "runner_id", c.runnerID, "agent_type", string(agentType))
		h.cancelOnRunner(c.runnerID, f.SignInID)
		h.publish(events.KindRunner, c.runnerID, nil)
		return true
	}
	sess.State, sess.URL, sess.UserCode = SignInWaiting, f.URL, f.UserCode
	h.mu.Unlock()
	h.publish(events.KindRunner, c.runnerID, nil)
	return true
}

// onSignInFinished ends a sign-in with what the runner reports.
func (c *conn) onSignInFinished(f *wire.SignInFinished) bool {
	h := c.h
	if f.Validate() != nil {
		return true
	}
	h.mu.Lock()
	sess, ok := h.signIns.sessions[f.SignInID]
	if !ok || sess.RunnerID != c.runnerID || !sess.active() {
		h.mu.Unlock()
		return true
	}
	state := map[string]string{
		wire.SignInOK: SignInSucceeded, wire.SignInFailed: SignInFailed, wire.SignInTimeout: SignInExpired, wire.SignInCanceled: SignInCanceled,
	}[f.Outcome]
	h.endSignInLocked(sess, state, f.Reason)
	h.mu.Unlock()
	h.publish(events.KindRunner, c.runnerID, nil)
	return true
}

// SignInStatuses lists the sign-in state of the connected runners, for the gauge.
func (h *Hub) SignInStatuses() []SignInStatusRow {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []SignInStatusRow
	seen := map[SignInStatusRow]bool{}
	for _, s := range h.signIns.statuses {
		for key, e := range s.entries {
			account, known := s.accounts[key]
			if !known && e.Login != "" {
				continue // The account is off the runner.
			}
			// The gauge takes one series for each runner, program and account.
			series := SignInStatusRow{Runner: s.name, AgentType: string(e.AgentType), Account: account}
			if seen[series] {
				continue
			}
			seen[series] = true
			series.State = e.State
			out = append(out, series)
		}
	}
	return out
}

// SignInStatusRow is one line of the sign-in gauge.
type SignInStatusRow struct {
	Runner    string
	AgentType string
	// Account is empty for a default login without an account.
	Account string
	State   string
}

func (s *signInStore) init() {
	s.sessions = map[uuid.UUID]*signInSession{}
	s.statuses = map[uuid.UUID]signInStatuses{}
	s.checks = map[uuid.UUID]*signInCheck{}
}

// refreshRejected mirrors committed state, including on replay. A finish is
// not a snapshot and cannot reset the other accounts.
func (c *conn) refreshRejected(ctx context.Context) {
	h := c.h
	rows, err := h.q.ListRunnerCapacities(ctx, []uuid.UUID{c.runnerID})
	if err != nil {
		h.log.WarnContext(ctx, "read login after rejection", "error", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conns[c.runnerID] != c {
		return
	}
	cur := h.signIns.statuses[c.runnerID]
	if cur.entries == nil {
		cur = signInStatuses{name: c.name, entries: map[string]wire.SignInStatusEntry{}, accounts: map[string]string{}}
	}
	for _, row := range rows {
		if row.AgentType != "codex" || row.SignInState != "signed_out" || row.SignInReason == nil {
			continue
		}
		key := loginKey(row.AgentType, row.Login)
		cur.entries[key] = wire.SignInStatusEntry{AgentType: gen.Codex, Login: row.Login, State: row.SignInState, Reason: *row.SignInReason}
		if row.Account != nil {
			cur.accounts[key] = *row.Account
		}
	}
	h.signIns.statuses[c.runnerID] = cur
}
