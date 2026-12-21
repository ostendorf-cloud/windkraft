// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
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
	// ErrSignInUnsupported is returned when the agent type has no sign-in from the app, or the
	// runner does not report sign-in state and has none.
	ErrSignInUnsupported = errors.New("the runner has no sign-in from the app for this agent type")
	// ErrSignInBusy is returned when a sign-in of the agent type runs on the runner.
	ErrSignInBusy = errors.New("a sign-in of this agent type runs already")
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
	name    string
	entries map[string]wire.SignInStatusEntry
}

// signInStore holds the sign-ins in memory. The lock of the hub guards it.
type signInStore struct {
	sessions map[uuid.UUID]*signInSession
	statuses map[uuid.UUID]signInStatuses
}

// RequestSignInCheck asks a runner for a fresh sign-in state.
func (h *Hub) RequestSignInCheck(runnerID uuid.UUID) error {
	c := h.conn(runnerID)
	if c == nil {
		return engine.ErrRunnerGone
	}
	if !c.reportsSignIn.Load() {
		return ErrSignInUnsupported
	}
	return c.sendJSON(wire.SignInCheck{Type: wire.TypeSignInCheck})
}

// StartSignIn starts the sign-in of an agent type on a runner.
func (h *Hub) StartSignIn(runnerID uuid.UUID, agentType gen.AgentType) (SignIn, error) {
	if !wire.HasWebSignIn(agentType) {
		return SignIn{}, ErrSignInUnsupported
	}
	c := h.conn(runnerID)
	if c == nil {
		return SignIn{}, engine.ErrRunnerGone
	}
	if !c.reportsSignIn.Load() || !slices.Contains(c.agentTypes, string(agentType)) {
		return SignIn{}, ErrSignInUnsupported
	}
	now := h.clock.Now()
	sess := &signInSession{SignIn: SignIn{
		ID: uuid.New(), RunnerID: runnerID, AgentType: agentType, State: SignInStarting, ExpiresAt: now.Add(wire.SignInLimit),
	}}
	h.mu.Lock()
	for _, other := range h.signIns.sessions {
		if other.RunnerID == runnerID && other.AgentType == agentType && other.active() {
			h.mu.Unlock()
			return SignIn{}, ErrSignInBusy
		}
	}
	h.signIns.sessions[sess.ID] = sess
	sess.stopExpiry = h.clock.AfterFunc(wire.SignInLimit, func() { h.expireSignIn(sess.ID) })
	view := sess.SignIn
	h.mu.Unlock()
	if err := c.sendJSON(wire.SignInStart{Type: wire.TypeSignInStart, SignInID: sess.ID, AgentType: agentType}); err != nil {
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
	h.mu.Unlock()
}

// onSignInStatus stores the sign-in state a runner reported. Entries that do not
// pass validation are left out. The state of an agent type the runner left out is
// reset to unknown.
func (c *conn) onSignInStatus(f *wire.SignInStatus) bool {
	h := c.h
	entries := f.Valid()
	c.reportsSignIn.Store(true)
	now := h.clock.Now()
	reported := make([]string, 0, len(entries))
	byType := make(map[string]wire.SignInStatusEntry, len(entries))
	for _, e := range entries {
		reported = append(reported, string(e.AgentType))
		byType[string(e.AgentType)] = e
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
			RunnerID: c.runnerID, AgentType: string(e.AgentType), State: e.State, Kind: kind, EndsAt: ends, Reason: reason, CheckedAt: &now,
		})
		if err != nil {
			h.log.WarnContext(c.hctx, "could not store a sign-in state", "runner_id", c.runnerID, "agent_type", string(e.AgentType), "error", err)
		}
	}
	if err := h.q.ResetCapacitySignIn(c.hctx, sqlcgen.ResetCapacitySignInParams{RunnerID: c.runnerID, Reported: reported}); err != nil {
		h.log.WarnContext(c.hctx, "could not reset the sign-in state", "runner_id", c.runnerID, "error", err)
	}
	h.mu.Lock()
	var before map[string]wire.SignInStatusEntry
	if cur, ok := h.signIns.statuses[c.runnerID]; ok {
		before = cur.entries
	}
	if h.conns[c.runnerID] == c {
		h.signIns.statuses[c.runnerID] = signInStatuses{name: c.name, entries: byType}
	}
	h.mu.Unlock()
	if !sameSignIn(before, byType) {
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
	for _, s := range h.signIns.statuses {
		for _, e := range s.entries {
			out = append(out, SignInStatusRow{Runner: s.name, AgentType: string(e.AgentType), State: e.State})
		}
	}
	return out
}

// SignInStatusRow is one line of the sign-in gauge.
type SignInStatusRow struct {
	Runner    string
	AgentType string
	State     string
}

func (s *signInStore) init() {
	s.sessions = map[uuid.UUID]*signInSession{}
	s.statuses = map[uuid.UUID]signInStatuses{}
}
