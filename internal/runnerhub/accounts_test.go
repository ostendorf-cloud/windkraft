// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runnerhub"
)

// twoAccountsEnv has a runner with two accounts of Codex: "first" on the default login and "second" on
// a login of its own.
func twoAccountsEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	e.exec(`INSERT INTO provider_accounts (name, family) VALUES ('first', 'openai'), ('second', 'openai')`)
	e.exec(`INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login) VALUES ($1, 'codex', 1, 'first', ''), ($1, 'codex', 1, 'second', 'second')`, e.runnerID)
	return e
}

func (e *env) connectCodex(features ...string) *client {
	e.t.Helper()
	c, _ := e.connect(wire.Hello{Version: "1", AgentTypes: []gen.AgentType{gen.Codex}, Features: features})
	recv(e.t, e.reports.hellos, "hello")
	return c
}

// ofAccount is a column of the capacity of an account.
func (e *env) ofAccount(column, account string) string {
	e.t.Helper()
	var out string
	if err := e.pool.QueryRow(e.t.Context(), `SELECT coalesce(`+column+`::text, '') FROM runner_capacities WHERE runner_id = $1 AND account = $2`, e.runnerID, account).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestEachAccountKeepsItsSignInStateAndLimits(t *testing.T) {
	t.Parallel()
	e := twoAccountsEnv(t)
	c := e.connectCodex(wire.FeatureAccounts)
	frame := expect[*wire.Accounts](c)
	if want := []wire.AccountRef{{AgentType: gen.Codex, Login: "second"}}; !slices.Equal(frame.Accounts, want) {
		t.Fatalf("accounts = %+v, want %+v", frame.Accounts, want)
	}

	c.reportSignIn(e,
		wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedIn, Kind: wire.KindSubscription},
		wire.SignInStatusEntry{AgentType: gen.Codex, Login: "second", State: wire.SignedOut, Reason: "incomplete_credentials"},
	)
	if e.ofAccount("sign_in_reason", "second") != "incomplete_credentials" {
		t.Error("missing reason")
	}
	if first, second := e.ofAccount("sign_in_state", "first"), e.ofAccount("sign_in_state", "second"); first != "signed_in" || second != "signed_out" {
		t.Errorf("states = %q and %q", first, second)
	}
	want := `
# HELP windkraft_runner_signed_in Whether the host of the runner is signed in to an agent program: 1 or 0. No series while the state is unknown.
# TYPE windkraft_runner_signed_in gauge
windkraft_runner_signed_in{account="first",agent_type="codex",runner="r1"} 1
windkraft_runner_signed_in{account="second",agent_type="codex",runner="r1"} 0
`
	if err := testutil.CollectAndCompare(runnerhub.NewMetricsCollector(e.hub), strings.NewReader(want), "windkraft_runner_signed_in"); err != nil {
		t.Errorf("gauge differs: %v", err)
	}

	c.sendJSON(wire.Heartbeat{
		Type:          wire.TypeHeartbeat,
		Limits:        map[string][]wire.Limit{"codex": {{Window: "week", LeftPercent: ptr(80)}}},
		AccountLimits: []wire.AccountLimits{{Login: "second", AgentType: gen.Codex, Limits: []wire.Limit{{Window: "week", LeftPercent: ptr(7)}}}},
	})
	recv(t, e.handled, "the heartbeat to be handled")
	got := map[string]int{}
	rows, err := e.pool.Query(t.Context(), `SELECT a.name, l.left_percent FROM provider_account_limits l JOIN provider_accounts a ON a.id = l.account_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var left int
		if err := rows.Scan(&name, &left); err != nil {
			t.Fatal(err)
		}
		got[name] = left
	}
	if len(got) != 2 || got["first"] != 80 || got["second"] != 7 {
		t.Errorf("limits = %v", got)
	}
}

func TestAnOmittedNamedLoginStaysSignedOut(t *testing.T) {
	t.Parallel()
	e := twoAccountsEnv(t)
	c := e.connectCodex(wire.FeatureAccounts)
	expect[*wire.Accounts](c)
	first := wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedIn, Kind: wire.KindSubscription}
	c.reportSignIn(e, first, wire.SignInStatusEntry{AgentType: gen.Codex, Login: "second", State: wire.SignedOut, Reason: "not_signed_in"})
	c.reportSignIn(e, first)
	if e.ofAccount("sign_in_state", "first") != "signed_in" || e.ofAccount("sign_in_state", "second") != "signed_out" {
		t.Fatal("the default login changed the named login")
	}
	first.Login = "second"
	c.reportSignIn(e, first)
	if e.ofAccount("sign_in_state", "second") != "signed_in" {
		t.Fatal("the named login did not recover")
	}
}

func TestTwoAccountsOfCodexSignInAtOnce(t *testing.T) {
	t.Parallel()
	e := twoAccountsEnv(t)
	c := e.connectCodex(wire.FeatureAccounts)
	expect[*wire.Accounts](c)
	c.reportSignIn(e, wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedOut})

	first, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "first", "")
	if err != nil {
		t.Fatal(err)
	}
	if frame := expect[*wire.SignInStart](c); frame.SignInID != first.ID || frame.Login != "" {
		t.Fatalf("frame = %+v", frame)
	}
	second, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "second", "second")
	if err != nil {
		t.Fatalf("the other account: %v", err)
	}
	if frame := expect[*wire.SignInStart](c); frame.SignInID != second.ID || frame.Login != "second" {
		t.Fatalf("frame = %+v", frame)
	}
	if _, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "second", "second"); !errors.Is(err, runnerhub.ErrSignInBusy) {
		t.Errorf("the same account again: %v", err)
	}
}

// A runner that does not know of further accounts gets no frame with a login: it would use the default one.
func TestAnOutdatedRunnerGetsNoFurtherAccount(t *testing.T) {
	t.Parallel()
	e := twoAccountsEnv(t)
	c := e.connectCodex()
	c.reportSignIn(e,
		wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedIn, Kind: wire.KindSubscription},
		wire.SignInStatusEntry{AgentType: gen.Codex, Login: "second", State: wire.SignedIn, Kind: wire.KindSubscription},
	)
	if got := e.ofAccount("sign_in_state", "first"); got != "signed_in" {
		t.Errorf("default login = %q", got)
	}
	if state, reason := e.ofAccount("sign_in_state", "second"), e.ofAccount("sign_in_reason", "second"); state == "signed_in" || reason != "runner_outdated" {
		t.Errorf("further account = %q %q", state, reason)
	}
	if _, err := e.hub.StartSignIn(e.runnerID, gen.Codex, "second", "second"); !errors.Is(err, runnerhub.ErrSignInUnsupported) {
		t.Errorf("sign-in of a further account: %v", err)
	}
}

// A removal that is refused leaves the account on the runner with its slots and sign-in state. An accepted
// one takes it off and tells the connected runner.
func TestRemovingAnAccountHappensCompletelyOrNotAtAll(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		status, _, data := e.do(method, "/v1"+path, body, "")
		if status != want {
			t.Fatalf("%s %s = %d %s, want %d", method, path, status, data, want)
		}
		return data
	}
	runner := "/runners/" + e.runnerID.String()
	for _, name := range []string{"first", "second"} {
		call(http.MethodPost, "/provider-accounts", `{"name":"`+name+`","family":"openai","billing":"subscription","reserve_percent":0,"public_projects":false}`, http.StatusCreated)
		call(http.MethodPut, "/provider-accounts/"+name+"/runners/"+e.runnerID.String(), "", http.StatusOK)
	}
	call(http.MethodPut, runner, `{"name":"r1","enabled":true,"read_access":true,"capacity":[`+
		`{"agent_type":"codex","slots":1,"account":"first"},{"agent_type":"codex","slots":3,"account":"second"}]}`, http.StatusOK)

	c := e.connectCodex(wire.FeatureAccounts)
	expect[*wire.Accounts](c)
	c.reportSignIn(e,
		wire.SignInStatusEntry{AgentType: gen.Codex, State: wire.SignedIn, Kind: wire.KindSubscription},
		wire.SignInStatusEntry{AgentType: gen.Codex, Login: "second", State: wire.SignedIn, Kind: wire.KindSubscription},
	)
	capacities := func() []gen.RunnerCapacityState {
		t.Helper()
		var r gen.Runner
		if err := json.Unmarshal(call(http.MethodGet, runner, "", http.StatusOK), &r); err != nil {
			t.Fatal(err)
		}
		return r.Capacity
	}
	before := capacities()

	var workflow gen.Workflow
	if err := json.Unmarshal(call(http.MethodPost, "/workflows", `{"name":"named","steps":[{"key":"build","name":"Build","type":"agent",`+
		`"agent":{"run":{"provider":"codex","account":"second"},"instruction":"Do it."},"outcomes":[{"key":"ok","to":"next"}]}]}`, http.StatusCreated), &workflow); err != nil {
		t.Fatal(err)
	}

	var p gen.Problem
	if err := json.Unmarshal(call(http.MethodDelete, "/provider-accounts/second?detach=true", "", http.StatusConflict), &p); err != nil || p.Code != gen.Conflict {
		t.Fatalf("problem = %+v %v, want conflict", p, err)
	}
	if after := capacities(); !reflect.DeepEqual(after, before) {
		t.Fatalf("capacities after the refusal = %+v, want %+v", after, before)
	}

	call(http.MethodDelete, "/workflows/"+workflow.Id.String(), "", http.StatusNoContent)
	call(http.MethodDelete, "/provider-accounts/second?detach=true", "", http.StatusNoContent)
	if frame := expect[*wire.Accounts](c); len(frame.Accounts) != 0 {
		t.Errorf("accounts = %+v, want no login of the removed account", frame.Accounts)
	}
	if after := capacities(); len(after) != 1 || after[0].Account == nil || *after[0].Account != "first" {
		t.Errorf("capacities = %+v, want only the first account", after)
	}
}
