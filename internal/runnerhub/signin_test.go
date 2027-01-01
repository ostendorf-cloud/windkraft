// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

const (
	testCode = "QZXK-93817"
	testLink = "https://auth.openai.com/codex/device"
)

// signInEnv connects a runner that has a Codex capacity and reports its sign-in state.
func signInEnv(t *testing.T) (*env, *client) {
	t.Helper()
	e := newEnv(t)
	e.exec(`INSERT INTO provider_accounts (name, family) VALUES ('acc', 'openai')`)
	e.exec(`INSERT INTO runner_capacities (runner_id, agent_type, slots, account) VALUES ($1, 'codex', 1, 'acc'), ($1, 'claude', 1, 'acc')`, e.runnerID)
	c, _ := e.connect(wire.Hello{Version: "1", AgentTypes: []gen.AgentType{gen.Codex, gen.Claude}})
	recv(t, e.reports.hellos, "hello")
	return e, c
}

func (e *env) signInRow(agentType string) (state string, kind, reason *string, ends, checked *time.Time) {
	e.t.Helper()
	err := e.pool.QueryRow(e.t.Context(),
		`SELECT sign_in_state, sign_in_kind, sign_in_reason, sign_in_ends_at, sign_in_checked_at FROM runner_capacities WHERE runner_id = $1 AND agent_type = $2`,
		e.runnerID, agentType).Scan(&state, &kind, &reason, &ends, &checked)
	if err != nil {
		e.t.Fatal(err)
	}
	return
}

func (c *client) reportSignIn(e *env, entries ...wire.SignInStatusEntry) {
	c.sendJSON(wire.SignInStatus{Type: wire.TypeSignInStatus, Statuses: entries})
	recv(c.t, e.handled, "the status to be handled")
}

func TestSignInStatusIsStoredAndPublished(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	before := e.bus.count(events.KindRunner, e.runnerID)
	if state, _, _, _, checked := e.signInRow("codex"); state != "unknown" || checked != nil {
		t.Fatalf("state before a report = %q, %v", state, checked)
	}

	ends := e.clock.Now().Add(72 * time.Hour).UTC()
	c.reportSignIn(e,
		wire.SignInStatusEntry{AgentType: gen.Claude, State: wire.SignedIn, Kind: wire.KindSubscription, EndsAt: &ends},
		wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"},
		wire.SignInStatusEntry{AgentType: gen.Opencode, State: wire.SignedIn}, // no capacity: nothing to store
		wire.SignInStatusEntry{AgentType: gen.Claude, State: "maybe"},         // invalid: left out
	)
	state, kind, _, gotEnds, checked := e.signInRow("claude")
	if state != "signed_in" || kind == nil || *kind != "subscription" || gotEnds == nil || !gotEnds.Equal(ends) || checked == nil || !checked.Equal(e.clock.Now()) {
		t.Fatalf("claude = %q %v %v %v", state, kind, gotEnds, checked)
	}
	state, kind, reason, _, _ := e.signInRow("codex")
	if state != "signed_out" || kind != nil || reason == nil || *reason != "not_signed_in" {
		t.Fatalf("codex = %q %v %v", state, kind, reason)
	}
	if got := e.bus.count(events.KindRunner, e.runnerID); got <= before {
		t.Fatalf("no runner event after a changed state: %d, before %d", got, before)
	}

	// The same report again changes nothing a client could see: no new event.
	after := e.bus.count(events.KindRunner, e.runnerID)
	c.reportSignIn(e,
		wire.SignInStatusEntry{AgentType: gen.Claude, State: wire.SignedIn, Kind: wire.KindSubscription, EndsAt: &ends},
		wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"},
		wire.SignInStatusEntry{AgentType: gen.Opencode, State: wire.SignedIn},
	)
	if got := e.bus.count(events.KindRunner, e.runnerID); got != after {
		t.Fatalf("an unchanged report published an event: %d, before %d", got, after)
	}

	for _, entries := range [][]wire.SignInStatusEntry{nil, {{AgentType: gen.Codex, State: "unknown", Reason: "status_failed"}}} {
		c.reportSignIn(e, entries...)
		if state, _, _, _, _ := e.signInRow("codex"); state != "signed_out" {
			t.Errorf("Codex after inconclusive report = %q", state)
		}
	}

	// An agent type that a later report leaves out goes back to unknown.
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedIn, Kind: wire.KindAPIKey})
	if state, _, _, _, checked := e.signInRow("claude"); state != "unknown" || checked != nil {
		t.Fatalf("claude after it left the report = %q %v", state, checked)
	}
	if state, kind, _, _, _ := e.signInRow("codex"); state != "signed_in" || kind == nil || *kind != "api_key" {
		t.Fatalf("codex = %q %v", state, kind)
	}
}

// advanceAlive moves the clock in steps and sends a heartbeat after each, so the watchdog of the connection does not end it.
func (e *env) advanceAlive(c *client, d time.Duration) {
	e.t.Helper()
	for left := d; left > 0; left -= 30 * time.Second {
		e.clock.Advance(min(left, 30*time.Second))
		c.sendJSON(wire.Heartbeat{Type: wire.TypeHeartbeat})
		recv(e.t, e.handled, "the heartbeat to be handled")
	}
}

func TestSignInFlow(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"})

	s, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if s.State != runnerhub.SignInStarting || s.URL != "" || s.UserCode != "" {
		t.Fatalf("started = %+v", s)
	}
	start := expect[*wire.SignInStart](c)
	if start.SignInID != s.ID || start.AgentType != gen.Codex {
		t.Fatalf("frame = %+v", start)
	}

	// A second sign-in of the same type is refused while the first one runs.
	if _, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "", ""); !errors.Is(err, runnerhub.ErrSignInBusy) {
		t.Fatalf("second start: %v", err)
	}

	c.sendJSON(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: s.ID, URL: testLink, UserCode: testCode, ExpiresAt: e.clock.Now().Add(15 * time.Minute)})
	recv(t, e.handled, "the prompt to be handled")
	got, ok := e.hub.GetSignIn(e.runnerID, s.ID)
	if !ok || got.State != runnerhub.SignInWaiting || got.URL != testLink || got.UserCode != testCode {
		t.Fatalf("after the prompt = %+v %v", got, ok)
	}

	c.sendJSON(wire.SignInFinished{Type: wire.TypeSignInFinished, SignInID: s.ID, Outcome: wire.SignInOK})
	recv(t, e.handled, "the end to be handled")
	got, _ = e.hub.GetSignIn(e.runnerID, s.ID)
	if got.State != runnerhub.SignInSucceeded || got.URL != "" || got.UserCode != "" {
		t.Fatalf("after the end = %+v", got)
	}
	// The next sign-in may start.
	if _, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "", ""); err != nil {
		t.Fatalf("start after the end: %v", err)
	}
}

func TestSignInPromptThatDoesNotFitEndsTheSignIn(t *testing.T) {
	t.Parallel()
	for name, p := range map[string]wire.SignInPrompt{
		"other host": {URL: "https://evil.example/codex/device", UserCode: testCode},
		"bad code":   {URL: testLink, UserCode: "do-not-trust-me"},
	} {
		t.Run(name, func(t *testing.T) {
			e, c := signInEnv(t)
			c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut})
			s, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "", "")
			if err != nil {
				t.Fatal(err)
			}
			expect[*wire.SignInStart](c)
			p.Type, p.SignInID, p.ExpiresAt = wire.TypeSignInPrompt, s.ID, e.clock.Now().Add(time.Minute)
			c.sendJSON(p)
			recv(t, e.handled, "the prompt to be handled")
			got, _ := e.hub.GetSignIn(e.runnerID, s.ID)
			if got.State != runnerhub.SignInFailed || got.URL != "" || got.UserCode != "" {
				t.Fatalf("after a bad prompt = %+v", got)
			}
			if cancel := expect[*wire.SignInCancel](c); cancel.SignInID != s.ID {
				t.Fatalf("cancel = %+v", cancel)
			}
		})
	}
}

func TestSignInOfAnotherRunnerIsIgnored(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut})
	other, _ := e.addRunner("r2", true)
	s, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "", "")
	if err != nil {
		t.Fatal(err)
	}
	expect[*wire.SignInStart](c)
	if _, ok := e.hub.GetSignIn(other, s.ID); ok {
		t.Fatal("another runner reads the sign-in")
	}
	if _, ok := e.hub.CancelSignIn(other, s.ID); ok {
		t.Fatal("another runner cancels the sign-in")
	}
	// A frame for an unknown ID changes nothing and does not close the connection.
	c.sendJSON(wire.SignInFinished{Type: wire.TypeSignInFinished, SignInID: uuid.New(), Outcome: wire.SignInOK})
	recv(t, e.handled, "the end to be handled")
	if got, _ := e.hub.GetSignIn(e.runnerID, s.ID); got.State != runnerhub.SignInStarting {
		t.Fatalf("state = %q", got.State)
	}
}

func TestSignInCancel(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut})
	s, _ := e.hub.StartSignIn(e.runnerID, gen.Codex, "", "")
	expect[*wire.SignInStart](c)
	c.sendJSON(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: s.ID, URL: testLink, UserCode: testCode, ExpiresAt: e.clock.Now().Add(time.Minute)})
	recv(t, e.handled, "the prompt to be handled")

	got, ok := e.hub.CancelSignIn(e.runnerID, s.ID)
	if !ok || got.State != runnerhub.SignInCanceled || got.URL != "" || got.UserCode != "" {
		t.Fatalf("after cancel = %+v %v", got, ok)
	}
	if cancel := expect[*wire.SignInCancel](c); cancel.SignInID != s.ID {
		t.Fatalf("frame = %+v", cancel)
	}
	// Canceling again answers with the end state and sends nothing.
	if again, ok := e.hub.CancelSignIn(e.runnerID, s.ID); !ok || again.State != runnerhub.SignInCanceled {
		t.Fatalf("second cancel = %+v %v", again, ok)
	}
}

func TestSignInExpiresAfterFifteenMinutes(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut})
	s, _ := e.hub.StartSignIn(e.runnerID, gen.Codex, "", "")
	expect[*wire.SignInStart](c)
	c.sendJSON(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: s.ID, URL: testLink, UserCode: testCode, ExpiresAt: e.clock.Now().Add(15 * time.Minute)})
	recv(t, e.handled, "the prompt to be handled")

	e.advanceAlive(c, 14*time.Minute)
	if got, _ := e.hub.GetSignIn(e.runnerID, s.ID); got.State != runnerhub.SignInWaiting {
		t.Fatalf("after 14 minutes = %q", got.State)
	}
	e.advanceAlive(c, time.Minute)
	got, _ := e.hub.GetSignIn(e.runnerID, s.ID)
	if got.State != runnerhub.SignInExpired || got.URL != "" || got.UserCode != "" {
		t.Fatalf("after 15 minutes = %+v", got)
	}
	if cancel := expect[*wire.SignInCancel](c); cancel.SignInID != s.ID {
		t.Fatalf("frame = %+v", cancel)
	}
	// The record itself goes after the retention.
	e.advanceAlive(c, 16*time.Minute)
	if _, ok := e.hub.GetSignIn(e.runnerID, s.ID); ok {
		t.Fatal("the ended sign-in is still kept")
	}
}

func TestSignInEndsWhenTheRunnerDisconnects(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut})
	s, _ := e.hub.StartSignIn(e.runnerID, gen.Codex, "", "")
	expect[*wire.SignInStart](c)
	c.sendJSON(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: s.ID, URL: testLink, UserCode: testCode, ExpiresAt: e.clock.Now().Add(time.Minute)})
	recv(t, e.handled, "the prompt to be handled")
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "the disconnect")

	deadline := time.Now().Add(wait)
	for {
		got, _ := e.hub.GetSignIn(e.runnerID, s.ID)
		if got.State == runnerhub.SignInFailed {
			if got.Reason != "runner_disconnected" || got.URL != "" || got.UserCode != "" {
				t.Fatalf("after the disconnect = %+v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("state after the disconnect = %q", got.State)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "", ""); !errors.Is(err, engine.ErrRunnerGone) {
		t.Fatalf("start without a connection: %v", err)
	}
}

func TestSignInStartIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.exec(`INSERT INTO provider_accounts (name, family) VALUES ('acc', 'openai')`)
	e.exec(`INSERT INTO runner_capacities (runner_id, agent_type, slots, account) VALUES ($1, 'codex', 1, 'acc')`, e.runnerID)

	if _, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "", ""); !errors.Is(err, engine.ErrRunnerGone) {
		t.Fatalf("no connection: %v", err)
	}
	// An older runner sends no sign_in_status: it never gets a sign_in frame.
	c, _ := e.connect(wire.Hello{Version: "1", AgentTypes: []gen.AgentType{gen.Codex, gen.Claude}})
	recv(t, e.reports.hellos, "hello")
	if _, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "", ""); !errors.Is(err, runnerhub.ErrSignInUnsupported) {
		t.Fatalf("older runner: %v", err)
	}
	if err := e.hub.RequestSignInCheck(e.runnerID); !errors.Is(err, runnerhub.ErrSignInUnsupported) {
		t.Fatalf("check on an older runner: %v", err)
	}
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut})
	for _, ty := range []gen.AgentType{gen.Claude, gen.Antigravity, gen.Opencode} {
		if _, err := e.hub.StartSignIn(e.runnerID, ty, "", ""); !errors.Is(err, runnerhub.ErrSignInUnsupported) {
			t.Errorf("%s: %v", ty, err)
		}
	}
	if err := e.hub.RequestSignInCheck(e.runnerID); err != nil {
		t.Fatal(err)
	}
	expect[*wire.SignInCheck](c)
}

// TestSignInLinkAndCodeLeaveNoTrace: the code is in no column of any table and in no log line.
func TestSignInLinkAndCodeLeaveNoTrace(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"})
	s, _ := e.hub.StartSignIn(e.runnerID, gen.Codex, "", "")
	expect[*wire.SignInStart](c)
	c.sendJSON(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: s.ID, URL: testLink, UserCode: testCode, ExpiresAt: e.clock.Now().Add(time.Minute)})
	recv(t, e.handled, "the prompt to be handled")
	// A prompt that does not validate is logged by the hub: it must not carry the text either.
	c.sendJSON(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: s.ID, URL: testLink + "-bad", UserCode: testCode, ExpiresAt: e.clock.Now()})
	recv(t, e.handled, "the second prompt to be handled")
	c.sendJSON(wire.SignInFinished{Type: wire.TypeSignInFinished, SignInID: s.ID, Outcome: wire.SignInOK})
	recv(t, e.handled, "the end to be handled")

	rows, err := e.pool.Query(t.Context(), `SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	if len(tables) < 10 {
		t.Fatalf("only %d tables found", len(tables))
	}
	for _, table := range tables {
		var n int
		q := fmt.Sprintf(`SELECT count(*) FROM %q x WHERE x::text LIKE '%%' || $1 || '%%' OR x::text LIKE '%%auth.openai.com%%'`, table)
		if err := e.pool.QueryRow(t.Context(), q, testCode).Scan(&n); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if n != 0 {
			t.Errorf("table %s holds the link or the code", table)
		}
	}
	logs := e.logs.String()
	if strings.Contains(logs, testCode) || strings.Contains(logs, "auth.openai.com") {
		t.Errorf("the log holds the link or the code")
	}
}

// do sends a request as the web app with a session and returns the status, the header and the body.
func (e *env) do(method, path, body string, withRun string) (int, http.Header, []byte) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Origin", webOrigin)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if withRun != "" {
		req.Header.Set("Authorization", "Bearer "+withRun)
	} else {
		req.AddCookie(&http.Cookie{Name: "__Host-session", Value: sessionCookie}) //nolint:gosec // A test cookie.
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, data
}

func TestSignInAPI(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	base := "/v1/runners/" + e.runnerID.String()
	c.reportSignIn(e,
		wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"},
		wire.SignInStatusEntry{AgentType: gen.Claude, State: wire.SignedIn, Kind: wire.KindAPIKey},
	)

	// The runner shows the state of each capacity.
	status, _, data := e.do(http.MethodGet, base, "", "")
	var r gen.Runner
	if err := json.Unmarshal(data, &r); status != http.StatusOK || err != nil {
		t.Fatalf("get the runner: %d %v %s", status, err, data)
	}
	got := map[gen.AgentType]gen.RunnerSignIn{}
	for _, cp := range r.Capacity {
		got[cp.AgentType] = cp.SignIn
	}
	if s := got[gen.Codex]; s.State != gen.RunnerSignInStateSignedOut || s.Reason == nil || *s.Reason != "not_signed_in" || s.CheckedAt == nil {
		t.Errorf("codex = %+v", s)
	}
	if s := got[gen.Claude]; s.State != gen.RunnerSignInStateSignedIn || s.Kind == nil || *s.Kind != gen.RunnerSignInKindApiKey {
		t.Errorf("claude = %+v", s)
	}

	// Check again: 202, and the runner is asked.
	status, header, _ := e.do(http.MethodPost, base+"/sign-in-check", "", "")
	if status != http.StatusAccepted || header.Get("Cache-Control") != "no-store" {
		t.Fatalf("check = %d %v", status, header)
	}
	expect[*wire.SignInCheck](c)

	// Start: 201 with no-store.
	status, header, data = e.do(http.MethodPost, base+"/sign-ins", `{"agent_type":"codex"}`, "")
	var s gen.SignIn
	if err := json.Unmarshal(data, &s); status != http.StatusCreated || err != nil || header.Get("Cache-Control") != "no-store" || s.State != gen.SignInProgressStarting || s.Url != nil || s.UserCode != nil {
		t.Fatalf("start = %d %v %s", status, header, data)
	}
	expect[*wire.SignInStart](c)

	// A second start: 409.
	if status, _, data = e.do(http.MethodPost, base+"/sign-ins", `{"agent_type":"codex"}`, ""); status != http.StatusConflict || !strings.Contains(string(data), `"conflict"`) {
		t.Fatalf("second start = %d %s", status, data)
	}

	// The prompt shows in the sign-in.
	c.sendJSON(wire.SignInPrompt{Type: wire.TypeSignInPrompt, SignInID: s.Id, URL: testLink, UserCode: testCode, ExpiresAt: e.clock.Now().Add(time.Minute)})
	recv(t, e.handled, "the prompt to be handled")
	status, header, data = e.do(http.MethodGet, base+"/sign-ins/"+s.Id.String(), "", "")
	var w gen.SignIn
	if err := json.Unmarshal(data, &w); status != http.StatusOK || err != nil || header.Get("Cache-Control") != "no-store" ||
		w.State != gen.SignInProgressWaiting || w.Url == nil || *w.Url != testLink || w.UserCode == nil || *w.UserCode != testCode {
		t.Fatalf("get = %d %v %s", status, header, data)
	}

	// A run token cannot read the code.
	run := e.seedRun(e.runnerID, "running")
	tok := e.readTokenOf(run.RunID)
	if status, _, _ := e.do(http.MethodGet, base+"/sign-ins/"+s.Id.String(), "", tok); status != http.StatusForbidden {
		t.Fatalf("a run token reads the sign-in: %d", status)
	}

	// Cancel: 200 with no-store, link and code gone.
	status, header, data = e.do(http.MethodDelete, base+"/sign-ins/"+s.Id.String(), "", "")
	var d gen.SignIn
	if err := json.Unmarshal(data, &d); status != http.StatusOK || err != nil || header.Get("Cache-Control") != "no-store" ||
		d.State != gen.SignInProgressCanceled || d.Url != nil || d.UserCode != nil {
		t.Fatalf("cancel = %d %v %s", status, header, data)
	}
	expect[*wire.SignInCancel](c)

	// An unknown sign-in and an unknown runner: 404.
	if status, _, _ = e.do(http.MethodGet, base+"/sign-ins/"+uuid.NewString(), "", ""); status != http.StatusNotFound {
		t.Errorf("unknown sign-in = %d", status)
	}
	if status, _, _ = e.do(http.MethodPost, "/v1/runners/"+uuid.NewString()+"/sign-ins", `{"agent_type":"codex"}`, ""); status != http.StatusNotFound {
		t.Errorf("unknown runner = %d", status)
	}
}

func TestSignInAPIRefusals(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	base := "/v1/runners/" + e.runnerID.String()
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut})

	// Agent types without a sign-in from the app: 422.
	for _, ty := range []string{"claude", "antigravity", "opencode"} {
		status, _, data := e.do(http.MethodPost, base+"/sign-ins", `{"agent_type":"`+ty+`"}`, "")
		if status != http.StatusUnprocessableEntity || !strings.Contains(string(data), "validation_failed") {
			t.Errorf("%s = %d %s", ty, status, data)
		}
	}
	// A body that is no agent type: 400 from the contract.
	if status, _, _ := e.do(http.MethodPost, base+"/sign-ins", `{"agent_type":"vim"}`, ""); status != http.StatusBadRequest {
		t.Errorf("unknown agent type = %d", status)
	}

	// A runner that is not connected: 409.
	other, _ := e.addRunner("r2", true)
	if status, _, _ := e.do(http.MethodPost, "/v1/runners/"+other.String()+"/sign-ins", `{"agent_type":"codex"}`, ""); status != http.StatusConflict {
		t.Errorf("not connected = %d", status)
	}
	if status, _, _ := e.do(http.MethodPost, "/v1/runners/"+other.String()+"/sign-in-check", "", ""); status != http.StatusConflict {
		t.Errorf("check on a runner that is not connected = %d", status)
	}
}

func TestSignedInGaugeShowsOnlyAKnownStateOfAConnectedRunner(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	col := runnerhub.NewMetricsCollector(e.hub)
	c.reportSignIn(e,
		wire.SignInStatusEntry{AgentType: gen.Claude, State: wire.SignedIn, Kind: wire.KindSubscription},
		wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"},
	)
	want := `
# HELP windkraft_runner_signed_in Whether the host of the runner is signed in to an agent program: 1 or 0. No series while the state is unknown.
# TYPE windkraft_runner_signed_in gauge
windkraft_runner_signed_in{account="acc",agent_type="claude",runner="r1"} 1
windkraft_runner_signed_in{account="acc",agent_type="codex",runner="r1"} 0
`
	if err := testutil.CollectAndCompare(col, strings.NewReader(want), "windkraft_runner_signed_in"); err != nil {
		t.Errorf("gauge differs: %v", err)
	}

	// A state that turns unknown leaves no series.
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Claude, State: wire.SignedIn, Kind: wire.KindSubscription})
	want = `
# HELP windkraft_runner_signed_in Whether the host of the runner is signed in to an agent program: 1 or 0. No series while the state is unknown.
# TYPE windkraft_runner_signed_in gauge
windkraft_runner_signed_in{account="acc",agent_type="claude",runner="r1"} 1
`
	if err := testutil.CollectAndCompare(col, strings.NewReader(want), "windkraft_runner_signed_in"); err != nil {
		t.Errorf("gauge after an omitted entry differs: %v", err)
	}

	_ = c.ws.Close(1000, "bye")
	recv(t, e.reports.disconnected, "RunnerDisconnected")
	if n := testutil.CollectAndCount(col, "windkraft_runner_signed_in"); n != 0 {
		t.Errorf("series after the disconnect = %d, want 0", n)
	}
}

func TestSignInCheckEndsWithTheAnswer(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	report := wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedIn, Kind: wire.KindSubscription}
	if err := e.hub.RequestSignInCheck(e.runnerID); !errors.Is(err, runnerhub.ErrSignInUnsupported) || e.hub.SignInChecking(e.runnerID) {
		t.Fatalf("a runner that never reported: %v, checking %v", err, e.hub.SignInChecking(e.runnerID))
	}
	c.reportSignIn(e, report)

	before := e.bus.count(events.KindRunner, e.runnerID)
	if err := e.hub.RequestSignInCheck(e.runnerID); err != nil {
		t.Fatal(err)
	}
	expect[*wire.SignInCheck](c)
	if !e.hub.SignInChecking(e.runnerID) {
		t.Fatal("no check runs after the request")
	}
	if got := e.bus.count(events.KindRunner, e.runnerID); got != before+1 {
		t.Fatalf("runner events after the request: %d, want %d", got, before+1)
	}

	// The answer equals the last report, and clients still wait for it.
	c.reportSignIn(e, report)
	if e.hub.SignInChecking(e.runnerID) {
		t.Fatal("the check runs on after the answer")
	}
	if got := e.bus.count(events.KindRunner, e.runnerID); got != before+2 {
		t.Fatalf("runner events after the answer: %d, want %d", got, before+2)
	}

	// A periodic report that equals the last one is still no news.
	c.reportSignIn(e, report)
	if got := e.bus.count(events.KindRunner, e.runnerID); got != before+2 {
		t.Fatalf("an unchanged report published an event: %d, want %d", got, before+2)
	}
}

func TestSignInCheckEndsWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	e, c := signInEnv(t)
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut, Reason: "not_signed_in"})

	if err := e.hub.RequestSignInCheck(e.runnerID); err != nil {
		t.Fatal(err)
	}
	e.advanceAlive(c, 60*time.Second)
	// A second request starts the wait again.
	if err := e.hub.RequestSignInCheck(e.runnerID); err != nil {
		t.Fatal(err)
	}
	e.advanceAlive(c, 60*time.Second)
	if !e.hub.SignInChecking(e.runnerID) {
		t.Fatal("the first request ended the second one")
	}
	before := e.bus.count(events.KindRunner, e.runnerID)
	e.advanceAlive(c, 15*time.Second)
	if e.hub.SignInChecking(e.runnerID) {
		t.Fatal("the check runs on after 75 seconds")
	}
	if got := e.bus.count(events.KindRunner, e.runnerID); got != before+1 {
		t.Fatalf("runner events after the limit: %d, want %d", got, before+1)
	}

	if err := e.hub.RequestSignInCheck(e.runnerID); err != nil {
		t.Fatal(err)
	}
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "the disconnect")
	if e.hub.SignInChecking(e.runnerID) {
		t.Fatal("the check runs on after the runner disconnected")
	}
}

func TestMissingProgramAtSignIn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.exec(`INSERT INTO provider_accounts(name,family) VALUES ('acc','openai')`)
	e.exec(`INSERT INTO runner_capacities(runner_id,agent_type,slots,account,sign_in_state,sign_in_kind) VALUES ($1,'codex',1,'acc','signed_in','subscription')`, e.runnerID)
	checkAvailable := func() {
		t.Helper()
		for _, path := range []string{"/v1/runners/" + e.runnerID.String(), "/v1/provider-accounts"} {
			status, _, data := e.do(http.MethodGet, path, "", "")
			if status != http.StatusOK || strings.Contains(string(data), "program_missing") || !strings.Contains(string(data), `"state":"signed_in"`) {
				t.Errorf("unexpected login on %s: %d", path, status)
			}
		}
	}
	c, _, err := e.dial(e.token)
	if err != nil {
		t.Fatal(err)
	}
	c.sendJSON(wire.Hello{Type: wire.TypeHello, Protocol: wire.Protocol - 1, Version: "old"})
	if c.closeCode() != wire.CloseProtocol {
		t.Fatal("expected protocol refusal")
	}
	checkAvailable()
	c, _ = e.connect(wire.Hello{Version: "1", AgentTypes: []gen.AgentType{}})
	recv(t, e.reports.hellos, "hello")
	status, _, data := e.do(http.MethodPost, "/v1/runners/"+e.runnerID.String()+"/sign-ins", `{"agent_type":"codex"}`, "")
	if status != http.StatusUnprocessableEntity || !strings.Contains(string(data), "program_missing") {
		t.Errorf("missing program = %d %s", status, data)
	}
	for _, path := range []string{"/v1/runners/" + e.runnerID.String(), "/v1/provider-accounts"} {
		status, _, data = e.do(http.MethodGet, path, "", "")
		if status != http.StatusOK || !strings.Contains(string(data), "program_missing") || strings.Contains(string(data), `"state":"signed_in"`) || strings.Contains(string(data), "codex login") {
			t.Errorf("unexpected missing program response on %s: %d", path, status)
		}
	}
	if state, _, _, _, _ := e.signInRow("codex"); state != "signed_in" {
		t.Fatal("the report overwrote the login")
	}
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")
	e.connect(wire.Hello{Version: "2", AgentTypes: []gen.AgentType{gen.Codex}})
	recv(t, e.reports.hellos, "recovery")
	checkAvailable()
}
