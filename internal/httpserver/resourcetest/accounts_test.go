// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// secondAccount makes the account claude-b and puts it on a runner beside the one it has.
func (e *schedEnv) secondAccount(runner uuid.UUID) gen.ProviderAccountRunner {
	e.t.Helper()
	decode[gen.ProviderAccount](e.t, e.do(http.MethodPost, "/provider-accounts", providerBody("claude-b", "anthropic", "subscription", 20)), http.StatusCreated)
	return e.attach(runner, "claude-b")
}

// attach puts an account that exists on a runner.
func (e *schedEnv) attach(runner uuid.UUID, name string) gen.ProviderAccountRunner {
	e.t.Helper()
	return decode[gen.ProviderAccountRunner](e.t, e.do(http.MethodPut, "/provider-accounts/"+name+"/runners/"+runner.String(), nil), http.StatusOK)
}

func (e *schedEnv) accountsStarted() []string {
	e.t.Helper()
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	var out []string
	for _, s := range e.hub.starts {
		out = append(out, s.Account+":"+s.Login)
	}
	slices.Sort(out)
	return out
}

func (e *schedEnv) runnerAccounts(runner uuid.UUID) []string {
	e.t.Helper()
	r := decode[gen.Runner](e.t, e.do(http.MethodGet, "/runners/"+runner.String(), nil), http.StatusOK)
	var out []string
	for _, c := range r.Capacity {
		if c.Account != nil {
			out = append(out, *c.Account)
		}
	}
	return out
}

// failRun ends a run without a result, so its step runs again in the same session.
func (e *schedEnv) failRun(run uuid.UUID, usageLimit bool) {
	e.t.Helper()
	one := 1
	if err := e.run(engine.RunFinished{ExitCode: &one, UsageLimit: usageLimit}, run); err != nil {
		e.t.Fatalf("RunFinished: %v", err)
	}
}

func TestTwoAccountsOfOneProgramRunAtOnceEachWithinItsSlots(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	added := e.secondAccount(runner)
	if added.SignInCommand == nil || *added.SignInCommand != "windkraft-runner sign-in claude claude-b" || added.Slots != 1 {
		t.Fatalf("added = %+v", added)
	}
	for range 3 {
		e.started(project.Id)
	}
	e.tick()
	e.tick()
	if got, want := e.accountsStarted(), []string{"claude-a:", "claude-b:claude-b"}; !slices.Equal(got, want) {
		t.Fatalf("started = %v, want %v", got, want)
	}
}

func TestASessionKeepsItsAccountAndWaitsForASlotOfIt(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.secondAccount(runner)
	e.quota("claude-a", 90)
	e.quota("claude-b", 50)

	task, start := e.running(project.Id)
	if start.Account != "claude-a" {
		t.Fatalf("first account = %s", start.Account)
	}
	e.failRun(start.RunID, false)
	// The other account has more left now: the session stays where it is.
	e.quota("claude-b", 100)
	e.quota("claude-a", 30)
	// Another task takes the one slot of the account of the session.
	e.exec("UPDATE tasks SET priority = 'low' WHERE id = $1", task.Id)
	other := e.started(project.Id)
	e.exec(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model, thinking)
		VALUES ($1, 'build', 'build', $2, 'claude-a', 'claude', '', '')`, other.Id, runner)
	e.tick()
	if last := e.lastStart(); last.TaskID != other.Id || last.Account != "claude-a" {
		t.Fatalf("the other task = %+v", last)
	}
	if _, status := e.state(task.Id); status != "waiting" {
		t.Fatalf("the task does not wait for its account: %s", status)
	}

	// The account cannot run at all: another one starts a new session.
	e.quota("claude-a", 1)
	e.tick()
	if last := e.lastStart(); last.TaskID != task.Id || last.Account != "claude-b" || last.Login != "claude-b" || last.Resume {
		t.Fatalf("after the reserve: %s %s resume=%v", last.Account, last.Login, last.Resume)
	}
}

func TestAnOutdatedRunnerGetsNoRunOfAFurtherAccount(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.secondAccount(runner)
	e.hub.mu.Lock()
	e.hub.outdated[runner] = true
	e.hub.mu.Unlock()
	e.started(project.Id)
	e.started(project.Id)
	e.tick()
	e.tick()
	if got := e.accountsStarted(); !slices.Equal(got, []string{"claude-a:"}) {
		t.Fatalf("started = %v", got)
	}
}

func TestSeveralAccountsInTheAPI(t *testing.T) {
	t.Parallel()
	e := newSignInEnv(t)
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 2}, capacity{"antigravity", "agy-a", 1})
	url := func(name string) string { return "/provider-accounts/" + name + "/runners/" + runner.String() }
	write := func(capacities ...map[string]any) map[string]any {
		return map[string]any{"name": "r1", "enabled": true, "read_access": true, "capacity": capacities}
	}
	agy := map[string]any{"agent_type": "antigravity", "slots": 1}

	// A program with one login takes a second account only in its place.
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("agy-b", "google", "subscription", 20)), http.StatusCreated)
	expectProblem(t, e.do(http.MethodPut, url("agy-b"), nil), http.StatusConflict, gen.InvalidState)

	// A runner that is too old takes no further account.
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("claude-b", "anthropic", "subscription", 20)), http.StatusCreated)
	e.hub.mu.Lock()
	e.hub.outdated[runner] = true
	e.hub.mu.Unlock()
	expectProblem(t, e.do(http.MethodPut, url("claude-b"), nil), http.StatusConflict, gen.InvalidState)
	e.hub.mu.Lock()
	e.hub.outdated[runner] = false
	e.hub.mu.Unlock()
	decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url("claude-b"), nil), http.StatusOK)

	// A client that knows of no accounts changes nothing.
	rec := e.do(http.MethodPut, "/runners/"+runner.String(), write(map[string]any{"agent_type": "claude", "slots": 5}, agy))
	expectProblem(t, rec, http.StatusUnprocessableEntity, gen.ValidationFailed)
	if body := rec.Body.String(); !strings.Contains(body, "claude-a, claude-b") {
		t.Errorf("the answer does not name the accounts: %s", body)
	}
	expectProblem(t, e.do(http.MethodPut, "/runners/"+runner.String(), write(map[string]any{"agent_type": "claude", "account": "nobody", "slots": 1}, agy)),
		http.StatusUnprocessableEntity, gen.ValidationFailed)
	if got := e.runnerAccounts(runner); !slices.Equal(got, []string{"agy-a", "claude-a", "claude-b"}) {
		t.Fatalf("accounts = %v", got)
	}
	changed := decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+runner.String(), write(
		map[string]any{"agent_type": "claude", "account": "claude-a", "slots": 3},
		map[string]any{"agent_type": "claude", "account": "claude-b", "slots": 4}, agy)), http.StatusOK)
	slots := map[string]int{}
	for _, c := range changed.Capacity {
		if c.Account != nil {
			slots[*c.Account] = c.Slots
		}
	}
	if slots["claude-a"] != 3 || slots["claude-b"] != 4 {
		t.Fatalf("slots = %v", slots)
	}

	// Taking off removes only that account.
	if rec := e.do(http.MethodDelete, url("claude-a"), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("detach = %d %s", rec.Code, rec.Body)
	}
	if got := e.runnerAccounts(runner); !slices.Equal(got, []string{"agy-a", "claude-b"}) {
		t.Fatalf("accounts = %v", got)
	}
}

func (e *schedEnv) capacityOf(runner uuid.UUID) []string {
	e.t.Helper()
	r := decode[gen.Runner](e.t, e.do(http.MethodGet, "/runners/"+runner.String(), nil), http.StatusOK)
	var out []string
	for _, c := range r.Capacity {
		account, command := "", ""
		if c.Account != nil {
			account = *c.Account
		}
		if c.SignInCommand != nil {
			command = *c.SignInCommand
		}
		out = append(out, fmt.Sprintf("%s %d %s", account, c.Slots, command))
	}
	slices.Sort(out)
	return out
}

// replaceEnv is a runner with the account a on the default login and the account b, with 5 slots,
// on a login of its own.
func replaceEnv(t *testing.T, agentType, family string) (e *schedEnv, runner uuid.UUID, url func(string) string) {
	t.Helper()
	e = newSignInEnv(t)
	runner = e.runnerWith("r1", true, capacity{agentType, "a", 1})
	url = func(name string) string { return "/provider-accounts/" + name + "/runners/" + runner.String() }
	for _, name := range []string{"b", "c"} {
		decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody(name, family, "subscription", 20)), http.StatusCreated)
	}
	decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url("b"), nil), http.StatusOK)
	e.exec("UPDATE runner_capacities SET slots = 5 WHERE runner_id = $1 AND account = 'b'", runner)
	return e, runner, url
}

func TestReplacingAnAccountOfAProgramWithSeveralAccounts(t *testing.T) {
	t.Parallel()
	for agentType, p := range map[string]struct{ family, command, further string }{
		"claude": {"anthropic", "claude auth login", "windkraft-runner sign-in claude b"},
		"codex":  {"openai", "codex login --device-auth", "windkraft-runner sign-in codex b"},
	} {
		t.Run(agentType+" the default login is replaced", func(t *testing.T) {
			t.Parallel()
			e, runner, url := replaceEnv(t, agentType, p.family)
			decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url("c")+"?replace=true", nil), http.StatusOK)
			if got, want := e.capacityOf(runner), []string{"b 5 " + p.further, "c 1 " + p.command}; !slices.Equal(got, want) {
				t.Fatalf("capacity = %v, want %v", got, want)
			}
		})
		t.Run(agentType+" an account moves to the default login with its slots", func(t *testing.T) {
			t.Parallel()
			e, runner, url := replaceEnv(t, agentType, p.family)
			decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url("b")+"?replace=true", nil), http.StatusOK)
			if got, want := e.capacityOf(runner), []string{"b 5 " + p.command}; !slices.Equal(got, want) {
				t.Fatalf("capacity = %v, want %v", got, want)
			}
		})
		t.Run(agentType+" the only account is replaced when it has no default login", func(t *testing.T) {
			t.Parallel()
			e, runner, url := replaceEnv(t, agentType, p.family)
			if rec := e.do(http.MethodDelete, url("a"), nil); rec.Code != http.StatusNoContent {
				t.Fatalf("detach = %d %s", rec.Code, rec.Body)
			}
			decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url("c")+"?replace=true", nil), http.StatusOK)
			if got, want := e.capacityOf(runner), []string{"c 5 " + p.command}; !slices.Equal(got, want) {
				t.Fatalf("capacity = %v, want %v", got, want)
			}
		})
	}
}

func TestOneCapacityNamedTwiceIsRefused(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 2})
	rec := e.do(http.MethodPut, "/runners/"+runner.String(), map[string]any{
		"name": "r1", "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": "claude", "slots": 1}, {"agent_type": "claude", "account": "claude-a", "slots": 3}},
	})
	expectProblem(t, rec, http.StatusUnprocessableEntity, gen.ValidationFailed)
}

func TestARunnerHoldsAtMostAHundredAccounts(t *testing.T) {
	t.Parallel()
	e := newSignInEnv(t)
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.exec(`INSERT INTO runner_capacities (runner_id, agent_type, slots, account, login)
		SELECT $1, 'claude', 0, 'acc-' || n, 'acc-' || n FROM generate_series(1, 99) AS n`, runner)
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("claude-b", "anthropic", "subscription", 20)), http.StatusCreated)
	url := "/provider-accounts/claude-b/runners/" + runner.String()
	expectProblem(t, e.do(http.MethodPut, url, nil), http.StatusConflict, gen.InvalidState)
	// A replacement adds none.
	decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url+"?replace=true", nil), http.StatusOK)
}

func TestARunnerLearnsItsAccountsBeforeItIsAskedForTheSignIn(t *testing.T) {
	t.Parallel()
	e := newSignInEnv(t)
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.hub.mu.Lock()
	e.hub.calls = nil
	e.hub.mu.Unlock()
	e.secondAccount(runner)
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	if len(e.hub.calls) < 2 || e.hub.calls[0] != "accounts" || e.hub.calls[1] != "check" {
		t.Fatalf("calls = %v", e.hub.calls)
	}
}

func TestAStepThatNamesAnAccountUsesOnlyThatOne(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("claude-b", "anthropic", "subscription", 20)), http.StatusCreated)
	project := e.choiceFlow(map[string]any{"provider": "claude", "account": "claude-b"})
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.attach(runner, "claude-b")
	e.quota("claude-a", 99)
	e.quota("claude-b", 50)

	e.started(project.Id)
	e.started(project.Id)
	e.tick()
	e.tick()

	if got := e.accountsStarted(); !slices.Equal(got, []string{"claude-b:claude-b"}) {
		t.Fatalf("started = %v", got)
	}
}

func TestTheSecondChoiceRunsWhileTheAccountOfTheFirstIsFull(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("claude-b", "anthropic", "subscription", 20)), http.StatusCreated)
	project := e.choiceFlow(map[string]any{"provider": "claude", "account": "claude-b"}, map[string]any{"provider": "claude"})
	runner := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.attach(runner, "claude-b")

	e.started(project.Id)
	e.tick()
	if got := e.lastStart(); got.Account != "claude-b" {
		t.Fatalf("first choice = %q", got.Account)
	}
	e.started(project.Id)
	e.tick()
	if got := e.lastStart(); got.Account != "claude-a" || got.Login != "" {
		t.Fatalf("second choice = %q %q", got.Account, got.Login)
	}
}

func TestTurnsOfTheOrchestratorCountPerAccount(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t)
	e.exec("UPDATE runner_capacities SET slots = 1 WHERE runner_id = $1", e.runner)
	e.secondAccount(e.runner)

	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", map[string]any{"mode": "built-in"}), http.StatusOK)
	decode[gen.OrchestratorMessage](t, e.do(http.MethodPost, "/orchestrator/messages", map[string]any{"body": "Fix the typo in the login hint"}), http.StatusCreated)
	e.taskOfPriority(e.project.Id, "Billing per project", "normal")
	e.tick()
	e.tick()

	if got := e.accountsStarted(); !slices.Equal(got, []string{"claude-b:claude-b", "personal:"}) {
		t.Fatalf("started = %v", got)
	}
}
