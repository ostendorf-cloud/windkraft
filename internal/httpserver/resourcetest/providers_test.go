// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/httpserver"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// capacity is one agent type of a runner with its account.
type capacity struct {
	agentType, account string
	slots              int
}

// choiceStep is an agent step that goes to the next step, with the run and the fallbacks of a choice.
func choiceStep(key string, run map[string]any, fallbacks ...map[string]any) map[string]any {
	s := agentStep(key)
	part := s["agent"].(map[string]any)
	if run != nil {
		part["run"] = run
	}
	if fallbacks != nil {
		part["fallbacks"] = fallbacks
	}
	return s
}

// runnerWith creates a connected runner with a capacity and an account per agent type.
func (e *schedEnv) runnerWith(name string, readAccess bool, caps ...capacity) uuid.UUID {
	e.t.Helper()
	list := make([]map[string]any, 0, len(caps))
	types := make([]string, 0, len(caps))
	for _, c := range caps {
		list = append(list, map[string]any{"agent_type": c.agentType, "slots": c.slots})
		types = append(types, c.agentType)
	}
	body := map[string]any{"name": name, "enabled": true, "read_access": readAccess, "capacity": list}
	id := decode[gen.RunnerWithToken](e.t, e.do(http.MethodPost, "/runners", body), http.StatusCreated).Runner.Id
	e.exec("UPDATE runners SET last_seen_at = $1, agent_types = $3 WHERE id = $2", e.clock.Now(), id, types)
	for _, c := range caps {
		// The account of a capacity is set on the Providers page, not by the runner write.
		e.putAccount(id, c.agentType, c.account)
		e.ready(c.account)
	}
	e.hub.connectTypes(id, types...)
	return id
}

// ready sets the billing of an account to a subscription.
func (e *schedEnv) ready(account string) {
	e.t.Helper()
	e.exec("UPDATE provider_accounts SET billing = 'subscription' WHERE name = $1", account)
}

// quota stores a reading of the lowest limit of an account, taken now.
func (e *schedEnv) quota(account string, percent int) {
	e.limit(account, "five_hour", percent)
}

// limit stores the reading of one window of an account, taken now.
func (e *schedEnv) limit(account, window string, percent int) {
	e.t.Helper()
	e.exec(`INSERT INTO provider_account_limits (account_id, "window", left_percent, observed_at)
		SELECT id, $2, $3, $4 FROM provider_accounts WHERE name = $1
		ON CONFLICT (account_id, "window") DO UPDATE SET left_percent = EXCLUDED.left_percent, observed_at = EXCLUDED.observed_at`,
		account, window, percent, e.clock.Now())
}

// reviewFlow creates the workflow implement, then an independent review that runs on Claude and may fall back to Codex.
func (e *schedEnv) reviewFlow(private bool) gen.Project {
	e.t.Helper()
	review := choiceStep("review", map[string]any{"provider": "claude", "model": "opus"}, map[string]any{"provider": "codex"})
	review["name"] = "Review"
	review["agent"].(map[string]any)["independent"] = true
	steps := []map[string]any{agentStep("implement"), review}
	w := decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	if !private {
		e.exec("UPDATE projects SET private = false WHERE id = $1", project.Id)
	}
	return project
}

func (e *schedEnv) settings(independent bool) {
	e.t.Helper()
	decode[gen.Settings](e.t, e.do(http.MethodPut, "/settings", map[string]any{
		"independent_family": independent, "suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil},
	}), http.StatusOK)
}

func (e *schedEnv) startedTypes() []string {
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	out := make([]string, 0, len(e.hub.starts))
	for _, s := range e.hub.starts {
		out = append(out, s.AgentType)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestPlacementFollowsTheOrderOfTheChoicesThenTheQuota(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	steps := []map[string]any{choiceStep("build", map[string]any{"provider": "codex"}, map[string]any{"provider": "claude"})}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 3})
	e.quota("claude-a", 95)
	low := e.runnerWith("codex-low", true, capacity{"codex", "codex-low", 1})
	high := e.runnerWith("codex-high", true, capacity{"codex", "codex-high", 1})
	e.quota("codex-low", 30)
	e.quota("codex-high", 80)

	// Created in the opposite order, so that only the times decide.
	third := e.started(project.Id)
	second := e.started(project.Id)
	first := e.started(project.Id)
	e.oldestFirst(first, second, third)
	e.tick()

	// The order of the choices wins over a better quota: codex comes before claude.
	// Of two codex accounts, the one with more quota left comes first.
	if got := e.startedTypes(); !equal(got, []string{"codex", "codex", "claude"}) {
		t.Fatalf("started types = %v", got)
	}
	var bound uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", first.Id).Scan(&bound); err != nil || bound != high {
		t.Errorf("the first task is on %v, want the runner with the most quota left %v (low is %v)", bound, high, low)
	}
	if e.hub.starts[0].TaskID != first.Id || e.hub.starts[1].TaskID != second.Id || e.hub.starts[2].TaskID != third.Id {
		t.Errorf("start order = %v", e.hub.started())
	}
	var account, family string
	if err := e.pool.QueryRow(t.Context(), "SELECT account, family FROM runs WHERE id = $1", e.hub.starts[0].RunID).Scan(&account, &family); err != nil ||
		account != "codex-high" || family != "openai" {
		t.Errorf("the run recorded %q/%q, %v", account, family, err)
	}
}

func TestBillingUnknownParksTheTask(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.exec("UPDATE provider_accounts SET billing = 'unknown' WHERE name = 'claude-a'")

	task := e.started(project.Id)
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "waiting" || len(e.hub.started()) != 0 {
		t.Fatalf("task = %s/%s, starts = %v", st, status, e.hub.started())
	}
	accounts := decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK).Items
	if len(accounts) != 1 || accounts[0].BlockedBy == nil || *accounts[0].BlockedBy != gen.ProviderAccountBlockedByBillingUnknown {
		t.Errorf("accounts = %+v", accounts)
	}

	e.ready("claude-a")
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("after the billing is set: %v", e.hub.started())
	}
}

func TestAnApiAccountNeedsABudget(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerWith("r1", true, capacity{"claude", "claude-api", 1})
	e.exec("UPDATE provider_accounts SET billing = 'api' WHERE name = 'claude-api'")

	e.started(project.Id)
	e.tick()
	if len(e.hub.started()) != 0 {
		t.Fatalf("an API account without a budget started %v", e.hub.started())
	}
	decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "claude-api", "monthly_usd": 10}}), http.StatusOK)
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("with a budget: %v", e.hub.started())
	}
}

func TestANewAccountServesPublicProjects(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.exec("UPDATE projects SET private = false WHERE id = $1", project.Id)
	// The runner names the account, so the insert takes the default of the column.
	e.runnerWith("r1", true, capacity{"codex", "codex-a", 1})

	e.started(project.Id)
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("a new account did not take a public project: %v", e.hub.started())
	}
}

func TestAnAccountKeptOffPublicProjectsNeverTakesOne(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.exec("UPDATE projects SET private = false WHERE id = $1", project.Id)
	e.runnerWith("r1", true, capacity{"codex", "codex-a", 1})
	e.exec("UPDATE provider_accounts SET public_projects = false WHERE name = 'codex-a'")

	task := e.started(project.Id)
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "waiting" || len(e.hub.started()) != 0 {
		t.Fatalf("a public project ran on the account: %s/%s, %v", st, status, e.hub.started())
	}
	// The admin allows it for the account, and the run starts.
	e.exec("UPDATE provider_accounts SET public_projects = true WHERE name = 'codex-a'")
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("with the right to public projects: %v", e.hub.started())
	}
}

func TestAReviewGoesToAnotherFamilyAndWaitsWhenThereIsNone(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.reviewFlow(true)
	e.settings(true)
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 2})

	task := e.started(project.Id)
	e.tick()
	start := e.hub.lastStart(t)
	if start.StepKey != "implement" || start.AgentType != "claude" {
		t.Fatalf("start = %s on %s", start.StepKey, start.AgentType)
	}
	e.finishRun(start.RunID, okResult("ok"))

	// Only Claude accounts are eligible: the review waits.
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "waiting" || len(e.hub.starts) != 1 {
		t.Fatalf("the review started on the family that wrote: %s/%s, %v", st, status, e.startedTypes())
	}
	accounts := decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK).Items
	if len(accounts) != 1 || accounts[0].BlockedBy != nil {
		t.Errorf("the account itself is not blocked: %+v", accounts)
	}

	// A Codex runner comes: the review goes to it.
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})
	e.tick()
	if got := e.startedTypes(); !equal(got, []string{"claude", "codex"}) {
		t.Fatalf("started types = %v", got)
	}
}

func TestTheFamilyRuleOffLetsTheSameFamilyReview(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.reviewFlow(true)
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 2})

	e.started(project.Id)
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, okResult("ok"))
	e.tick()
	if got := e.startedTypes(); !equal(got, []string{"claude", "claude"}) {
		t.Fatalf("started types = %v", got)
	}
}

func TestARunnerWithoutAnAccountMovesAReadyTaskToAnotherRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	bound := e.runnerWith("bound", true, capacity{"claude", "claude-a", 1})
	other := e.runnerWith("other", true, capacity{"claude", "claude-b", 1})

	task := e.started(project.Id)
	e.exec("UPDATE tasks SET runner_id = $2 WHERE id = $1", task.Id, bound)
	e.exec("UPDATE runner_capacities SET account = NULL WHERE runner_id = $1", bound)

	e.tick()
	if start := e.hub.lastStart(t); start.TaskID != task.Id || start.Resume {
		t.Fatalf("start = %+v", start)
	}
	var runner uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", task.Id).Scan(&runner); err != nil || runner != other {
		t.Errorf("the task is on %v, want %v: %v", runner, other, err)
	}
}

func TestAMoveNeverWidensTheReadAccessOrLeavesTheAllowedRunners(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	bound := e.runnerWith("bound", false, capacity{"claude", "claude-a", 1})
	wider := e.runnerWith("wider", true, capacity{"claude", "claude-b", 1})
	stranger := e.runnerWith("stranger", false, capacity{"claude", "claude-c", 1})
	decode[gen.Project](t, e.do(http.MethodPatch, "/projects/"+project.Id.String(), map[string]any{"runner_ids": []uuid.UUID{bound, wider}}), http.StatusOK)

	task := e.started(project.Id)
	e.exec("UPDATE tasks SET runner_id = $2 WHERE id = $1", task.Id, bound)
	e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('claude-a', 'claude', $1)", e.clock.Now().Add(time.Hour))

	// The one allowed runner that is free reads more than the bound one, and the other is not allowed.
	e.tick()
	if len(e.hub.started()) != 0 {
		t.Fatalf("the task moved to %v, wider %v, stranger %v", e.hub.started(), wider, stranger)
	}
	var runner uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", task.Id).Scan(&runner); err != nil || runner != bound {
		t.Errorf("the task is bound to %v, want %v", runner, bound)
	}
	_ = engine.CmdStart
}

func TestAReserveKeepsTheAccountOutOfTheChoice(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.quota("claude-a", 15) // The reserve is 20 percent by default.

	e.started(project.Id)
	e.tick()
	if len(e.hub.started()) != 0 {
		t.Fatalf("an account below its reserve started %v", e.hub.started())
	}
	// An old reading counts as unknown.
	e.clock.Advance(engine.QuotaMaxAge + time.Minute)
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("after the reading went stale: %v", e.hub.started())
	}
}

func providerBody(name, family, billing string, reserve int) map[string]any {
	return map[string]any{
		"name": name, "family": family, "billing": billing,
		"reserve_percent": reserve, "public_projects": false,
	}
}

// account reads one account of the list, or fails.
func (e *schedEnv) account(name string) gen.ProviderAccount {
	e.t.Helper()
	for _, a := range decode[gen.ProviderAccountList](e.t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK).Items {
		if a.Name == name {
			return a
		}
	}
	e.t.Fatalf("no account %s", name)
	return gen.ProviderAccount{}
}

func TestCreateProviderAccountChecksTheBody(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	post := func(body map[string]any) *httptest.ResponseRecorder {
		return e.do(http.MethodPost, "/provider-accounts", body)
	}

	got := decode[gen.ProviderAccount](t, post(providerBody("claude-a", "anthropic", "subscription", 20)), http.StatusCreated)
	if got.Name != "claude-a" || got.Provider != gen.Claude || got.Billing != gen.ProviderBillingSubscription || got.ReservePercent != 20 ||
		len(got.Limits) != 0 || len(got.Runners) != 0 || got.Usage.TodayTokens != 0 {
		t.Fatalf("created = %+v", got)
	}
	for family, want := range map[string]gen.AgentType{"openai": gen.Codex, "google": gen.Antigravity, "other": gen.Opencode} {
		if p := decode[gen.ProviderAccount](t, post(providerBody("a-"+family, family, "api", 0)), http.StatusCreated).Provider; p != want {
			t.Errorf("provider of %s = %s, want %s", family, p, want)
		}
	}
	t.Run("a name twice", func(t *testing.T) {
		p := expectProblem(t, post(providerBody("claude-a", "anthropic", "api", 20)), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "name", gen.NotUnique)
	})
	t.Run("a reserve out of range", func(t *testing.T) {
		for _, reserve := range []int{-1, 91} {
			expectProblem(t, post(providerBody("other-a", "anthropic", "subscription", reserve)), http.StatusBadRequest, gen.ValidationFailed)
		}
	})
	t.Run("a name that is not valid", func(t *testing.T) {
		expectProblem(t, post(providerBody("Not Valid", "anthropic", "subscription", 20)), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("a family that does not exist", func(t *testing.T) {
		expectProblem(t, post(providerBody("x", "mistral", "subscription", 20)), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("nothing was made by the errors", func(t *testing.T) {
		if n := len(decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK).Items); n != 4 {
			t.Fatalf("accounts = %d, want 4", n)
		}
	})
}

func TestUpdateProviderAccountChangesOnlyWhatIsSent(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	patch := func(name string, body map[string]any) *httptest.ResponseRecorder {
		return e.do(http.MethodPatch, "/provider-accounts/"+name, body)
	}

	got := decode[gen.ProviderAccount](t, patch("claude-a", map[string]any{"reserve_percent": 35}), http.StatusOK)
	if got.ReservePercent != 35 || got.Billing != gen.ProviderBillingSubscription || got.Family != gen.Anthropic {
		t.Fatalf("patched = %+v, want the reserve changed and the rest kept", got)
	}
	got = decode[gen.ProviderAccount](t, patch("claude-a", map[string]any{"billing": "api", "public_projects": true}), http.StatusOK)
	if got.Billing != gen.ProviderBillingApi || !got.PublicProjects || got.ReservePercent != 35 {
		t.Fatalf("patched = %+v", got)
	}
	t.Run("a family that does not fit the agent type of a runner", func(t *testing.T) {
		p := expectProblem(t, patch("claude-a", map[string]any{"family": "openai"}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "family", gen.InvalidFormat)
	})
	t.Run("a family that does not fit a capacity with 0 slots", func(t *testing.T) {
		e.exec("UPDATE runner_capacities SET slots = 0 WHERE account = 'claude-a'")
		p := expectProblem(t, patch("claude-a", map[string]any{"family": "openai"}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "family", gen.InvalidFormat)
	})
	t.Run("a reserve out of range", func(t *testing.T) {
		expectProblem(t, patch("claude-a", map[string]any{"reserve_percent": 95}), http.StatusBadRequest, gen.ValidationFailed)
	})
	t.Run("an account that does not exist", func(t *testing.T) {
		expectProblem(t, patch("nobody", map[string]any{"reserve_percent": 5}), http.StatusNotFound, gen.NotFound)
	})
}

func TestDeleteProviderAccountRefusesAnAccountOnARunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("spare", "google", "api", 0)), http.StatusCreated)

	expectProblem(t, e.do(http.MethodDelete, "/provider-accounts/claude-a", nil), http.StatusConflict, gen.InvalidState)
	expectProblem(t, e.do(http.MethodDelete, "/provider-accounts/nobody", nil), http.StatusNotFound, gen.NotFound)
	if rec := e.do(http.MethodDelete, "/provider-accounts/spare", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if n := len(decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK).Items); n != 1 {
		t.Fatalf("accounts = %d, want only the one on the runner", n)
	}
}

func TestDeleteProviderAccountWithDetachChangesNothingWhenItIsNamed(t *testing.T) {
	t.Parallel()
	choice := map[string]any{"provider": "claude", "account": "claude-a"}
	other := map[string]any{"provider": "claude"}
	settings := func(e *schedEnv, key string, value any) {
		e.t.Helper()
		decode[gen.Settings](e.t, e.do(http.MethodPut, "/settings", map[string]any{
			"independent_family": false, "suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil},
			key: value,
		}), http.StatusOK)
	}
	workflowNames := func(step map[string]any) func(e *schedEnv) func() {
		return func(e *schedEnv) func() {
			e.t.Helper()
			w := decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "named", "steps": []map[string]any{step}}), http.StatusCreated)
			return func() {
				e.t.Helper()
				if rec := e.do(http.MethodDelete, "/workflows/"+w.Id.String(), nil); rec.Code != http.StatusNoContent {
					e.t.Fatalf("delete the workflow = %d %s", rec.Code, rec.Body)
				}
			}
		}
	}
	tests := []struct {
		name string
		// use names the account and returns what takes the name away again.
		use func(e *schedEnv) func()
	}{
		{"the run of a step", workflowNames(choiceStep("build", choice))},
		{"a fallback of a step", workflowNames(choiceStep("build", other, choice))},
		{"default_run", func(e *schedEnv) func() {
			settings(e, "default_run", choice)
			return func() { settings(e, "default_run", nil) }
		}},
		{"opinion_runs", func(e *schedEnv) func() {
			settings(e, "opinion_runs", []any{other, choice})
			return func() { settings(e, "opinion_runs", []any{}) }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSignInEnv(t)
			decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("claude-a", "anthropic", "subscription", 20)), http.StatusCreated)
			for _, name := range []string{"r1", "r2"} {
				r := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", map[string]any{
					"name": name, "enabled": true, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 2}},
				}), http.StatusCreated).Runner
				decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, "/provider-accounts/claude-a/runners/"+r.Id.String(), nil), http.StatusOK)
			}
			unname := tt.use(e)
			before := e.account("claude-a").Runners
			e.hub.calls = nil

			expectProblem(t, e.do(http.MethodDelete, "/provider-accounts/claude-a?detach=true", nil), http.StatusConflict, gen.Conflict)
			if got := e.account("claude-a").Runners; len(got) != 2 || !reflect.DeepEqual(got, before) {
				t.Fatalf("runners after the refusal = %+v, want %+v", got, before)
			}
			if len(e.hub.calls) != 0 {
				t.Fatalf("a refused delete told the runners %v", e.hub.calls)
			}

			unname()
			if rec := e.do(http.MethodDelete, "/provider-accounts/claude-a?detach=true", nil); rec.Code != http.StatusNoContent {
				t.Fatalf("delete = %d %s", rec.Code, rec.Body)
			}
			if want := []string{"accounts", "accounts"}; !slices.Equal(e.hub.calls, want) {
				t.Errorf("calls = %v, want %v", e.hub.calls, want)
			}
			for _, r := range decode[gen.RunnerList](t, e.do(http.MethodGet, "/runners", nil), http.StatusOK).Items {
				for _, c := range r.Capacity {
					if c.Account != nil {
						t.Errorf("runner %s still has the account %s", r.Name, *c.Account)
					}
				}
			}
		})
	}
}

func TestAttachAndDetachPutAnAccountOnARunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", map[string]any{
		"name": "r1", "enabled": true, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 2}},
	}), http.StatusCreated).Runner
	for _, n := range []string{"claude-a", "claude-b"} {
		decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody(n, "anthropic", "subscription", 20)), http.StatusCreated)
	}
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("codex-a", "openai", "subscription", 20)), http.StatusCreated)
	url := func(name string) string { return "/provider-accounts/" + name + "/runners/" + runner.Id.String() }

	// The Claude capacity has no account yet, so the first one replaces nothing.
	got := decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url("claude-a"), nil), http.StatusOK)
	if got.RunnerId != runner.Id || got.RunnerName != "r1" || got.AgentType != gen.Claude || got.Slots != 2 ||
		got.SignInCommand == nil || *got.SignInCommand != "claude auth login" || got.SignIn.State != gen.RunnerSignInStateUnknown {
		t.Fatalf("attached = %+v, want the capacity with 2 slots, the command and an unknown sign-in", got)
	}
	// The same account again changes nothing and needs no replace.
	decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url("claude-a"), nil), http.StatusOK)

	// An account of another agent type creates the capacity with one slot.
	got = decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, url("codex-a"), nil), http.StatusOK)
	if got.AgentType != gen.Codex || got.Slots != 1 {
		t.Fatalf("attached = %+v, want a new Codex capacity with 1 slot", got)
	}
	if a := e.account("codex-a"); len(a.Runners) != 1 || a.Runners[0].RunnerName != "r1" {
		t.Fatalf("runners of the account = %+v", a.Runners)
	}
	// The runner shows the account of each capacity.
	r := decode[gen.Runner](t, e.do(http.MethodGet, "/runners/"+runner.Id.String(), nil), http.StatusOK)
	accounts := map[gen.AgentType]string{}
	for _, c := range r.Capacity {
		if c.Account != nil {
			accounts[c.AgentType] = *c.Account
		}
	}
	if accounts[gen.Claude] != "claude-a" || accounts[gen.Codex] != "codex-a" {
		t.Fatalf("capacity accounts = %v", accounts)
	}
	// A write of the runner keeps the accounts of the capacities that stay.
	decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+runner.Id.String(), map[string]any{
		"name": "r1", "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": "claude", "slots": 3}, {"agent_type": "codex", "slots": 1}},
	}), http.StatusOK)
	if a := e.account("claude-a"); len(a.Runners) != 1 || a.Runners[0].Slots != 3 {
		t.Fatalf("after the write of the runner: %+v", a.Runners)
	}

	t.Run("the runner or the account is not there", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPut, "/provider-accounts/nobody/runners/"+runner.Id.String(), nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodPut, "/provider-accounts/claude-a/runners/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
	})
	t.Run("detach", func(t *testing.T) {
		// The account that is not on the runner is not found.
		expectProblem(t, e.do(http.MethodDelete, url("claude-b"), nil), http.StatusNotFound, gen.NotFound)
		if rec := e.do(http.MethodDelete, url("codex-a"), nil); rec.Code != http.StatusNoContent {
			t.Fatalf("detach = %d %s", rec.Code, rec.Body)
		}
		if a := e.account("codex-a"); len(a.Runners) != 0 {
			t.Fatalf("runners after the detach = %+v", a.Runners)
		}
		// With the capacity gone, the account can be removed.
		if rec := e.do(http.MethodDelete, "/provider-accounts/codex-a", nil); rec.Code != http.StatusNoContent {
			t.Fatalf("delete = %d %s", rec.Code, rec.Body)
		}
	})
}

func TestTheAccountListShowsLimitsUsageAndTheSignInOfEachRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	id := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.exec("UPDATE runner_capacities SET sign_in_state = 'signed_out', sign_in_reason = 'not_signed_in', sign_in_checked_at = $2 WHERE runner_id = $1", id, e.clock.Now())
	reset := e.clock.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	e.exec(`INSERT INTO provider_account_limits (account_id, "window", left_percent, resets_at, observed_at, unavailable)
		SELECT id, w."window", w.left_percent, w.resets_at, $1, w.unavailable FROM provider_accounts,
		(VALUES ('week', 41, $2::timestamptz, NULL::text), ('five_hour', 62, $2::timestamptz, NULL), ('model:opus', NULL::int, NULL::timestamptz, 'not_reported')) AS w("window", left_percent, resets_at, unavailable)
		WHERE name = 'claude-a'`, e.clock.Now(), reset)

	a := e.account("claude-a")
	if len(a.Limits) != 3 {
		t.Fatalf("limits = %+v", a.Limits)
	}
	// The tightest first, then the one without a value.
	if a.Limits[0].Window != "week" || *a.Limits[0].LeftPercent != 41 || a.Limits[1].Window != "five_hour" || a.Limits[2].Window != "model:opus" ||
		a.Limits[2].LeftPercent != nil || a.Limits[2].Unavailable == nil || *a.Limits[2].Unavailable != gen.ProviderLimitUnavailableNotReported {
		t.Fatalf("limits = %+v, want week 41, five_hour 62 and model:opus without a value", a.Limits)
	}
	if a.Limits[1].ResetsAt == nil || !a.Limits[1].ResetsAt.Equal(reset) {
		t.Fatalf("the reset time of the five hour window = %v, want %v", a.Limits[1].ResetsAt, reset)
	}
	if len(a.Runners) != 1 || a.Runners[0].SignIn.State != gen.RunnerSignInStateSignedOut || a.Runners[0].SignIn.Reason == nil || *a.Runners[0].SignIn.Reason != "not_signed_in" {
		t.Fatalf("runners = %+v", a.Runners)
	}
}

func TestSeveralWindowsLimitAnAccountAndAnUnavailableOneDoesNot(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.limit("claude-a", "five_hour", 90)
	e.limit("claude-a", "week", 10) // The reserve is 20 percent by default.

	e.started(project.Id)
	e.tick()
	if len(e.hub.started()) != 0 {
		t.Fatalf("an account with a week below its reserve started %v", e.hub.started())
	}
	if a := e.account("claude-a"); a.BlockedBy == nil || *a.BlockedBy != gen.ProviderAccountBlockedByBelowReserve {
		t.Fatalf("blocked by = %v, want below_reserve", a.BlockedBy)
	}
	// The week is not readable now: it counts as unknown, not as zero.
	e.exec(`UPDATE provider_account_limits SET left_percent = NULL, unavailable = 'read_failed' WHERE "window" = 'week'`)
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("with the week unreadable: %v", e.hub.started())
	}
}

func TestAWorkflowStepTakesARunAndFallbacks(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.do(http.MethodPost, "/provider-accounts", providerBody("claude-a", "anthropic", "subscription", 20))
	e.do(http.MethodPost, "/provider-accounts", providerBody("codex-a", "openai", "subscription", 20))
	post := func(s map[string]any) *httptest.ResponseRecorder {
		return e.do(http.MethodPost, "/workflows", map[string]any{"name": uuid.NewString(), "steps": []map[string]any{s}})
	}

	t.Run("a step without a choice", func(t *testing.T) {
		w := decode[gen.Workflow](t, post(agentStep("build")), http.StatusCreated)
		if w.Steps[0].Agent.Run != nil || w.Steps[0].Agent.Fallbacks != nil {
			t.Errorf("run = %+v, fallbacks = %+v, want none", w.Steps[0].Agent.Run, w.Steps[0].Agent.Fallbacks)
		}
	})
	t.Run("a run with an account and a model, and ordered fallbacks", func(t *testing.T) {
		w := decode[gen.Workflow](t, post(choiceStep("build",
			map[string]any{"provider": "claude", "account": "claude-a", "model": "opus"},
			map[string]any{"provider": "codex", "account": "codex-a"}, map[string]any{"provider": "antigravity"})), http.StatusCreated)
		a := w.Steps[0].Agent
		if a.Run == nil || a.Run.Provider != gen.Claude || *a.Run.Account != "claude-a" || *a.Run.Model != "opus" {
			t.Errorf("run = %+v", a.Run)
		}
		if a.Fallbacks == nil || len(*a.Fallbacks) != 2 || (*a.Fallbacks)[0].Provider != gen.Codex || (*a.Fallbacks)[1].Provider != gen.Antigravity {
			t.Errorf("fallbacks = %+v", a.Fallbacks)
		}
	})
	t.Run("a thinking level round-trips", func(t *testing.T) {
		w := decode[gen.Workflow](t, post(choiceStep("build",
			map[string]any{"provider": "claude", "model": "opus", "thinking": "high"},
			map[string]any{"provider": "codex", "thinking": "low"})), http.StatusCreated)
		a := w.Steps[0].Agent
		if a.Run == nil || a.Run.Thinking == nil || *a.Run.Thinking != gen.ThinkingLevelHigh {
			t.Errorf("run = %+v", a.Run)
		}
		if a.Fallbacks == nil || (*a.Fallbacks)[0].Thinking == nil || *(*a.Fallbacks)[0].Thinking != gen.ThinkingLevelLow {
			t.Errorf("fallbacks = %+v", a.Fallbacks)
		}
	})
	t.Run("a thinking level outside the enum of the contract", func(t *testing.T) {
		// The schema refuses it before the provider is asked.
		p := expectProblem(t, post(choiceStep("build", map[string]any{"provider": "claude", "thinking": "max"})), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.run.thinking", gen.InvalidFormat)
	})
	t.Run("a thinking level on opencode", func(t *testing.T) {
		p := expectProblem(t, post(choiceStep("build", map[string]any{"provider": "opencode", "thinking": "high"})), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.run.thinking", gen.InvalidThinking)
	})
	t.Run("an account that does not exist", func(t *testing.T) {
		p := expectProblem(t, post(choiceStep("build", map[string]any{"provider": "claude", "account": "ghost"})), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.run.account", gen.UnknownProviderAccount)
	})
	t.Run("a fallback with an account that does not exist", func(t *testing.T) {
		p := expectProblem(t, post(choiceStep("build", map[string]any{"provider": "claude"}, map[string]any{"provider": "codex", "account": "ghost"})), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.fallbacks[0].account", gen.UnknownProviderAccount)
	})
	t.Run("an account of another family", func(t *testing.T) {
		p := expectProblem(t, post(choiceStep("build", map[string]any{"provider": "codex", "account": "claude-a"})), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.run.account", gen.ProviderAccountMismatch)
	})
	t.Run("opencode with an account of another program", func(t *testing.T) {
		choice := map[string]any{"provider": "opencode", "account": "claude-a"}
		p := expectProblem(t, post(choiceStep("build", choice)), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.run.account", gen.ProviderAccountMismatch)
		p = expectProblem(t, e.do(http.MethodPut, "/settings", map[string]any{
			"independent_family": false, "suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil},
			"default_run": choice,
		}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "default_run.account", gen.ProviderAccountMismatch)
	})
	t.Run("a model that does not fit", func(t *testing.T) {
		p := expectProblem(t, post(choiceStep("build", map[string]any{"provider": "claude", "model": "opus --settings x"})), http.StatusBadRequest, gen.ValidationFailed)
		if p.Errors == nil || len(*p.Errors) == 0 || !strings.HasPrefix((*p.Errors)[0].Field, "steps[0].agent.run") {
			t.Errorf("errors = %+v", p.Errors)
		}
	})
	t.Run("not more than three fallbacks", func(t *testing.T) {
		four := []map[string]any{{"provider": "codex"}, {"provider": "codex"}, {"provider": "claude"}, {"provider": "claude"}}
		p := expectProblem(t, post(choiceStep("build", map[string]any{"provider": "claude"}, four...)), http.StatusBadRequest, gen.ValidationFailed)
		if p.Errors == nil || len(*p.Errors) == 0 || (*p.Errors)[0].Field != "steps[0].agent.fallbacks" {
			t.Errorf("errors = %+v", p.Errors)
		}
	})
	t.Run("an unknown provider", func(t *testing.T) {
		expectProblem(t, post(choiceStep("build", map[string]any{"provider": "gemini"})), http.StatusBadRequest, gen.ValidationFailed)
	})
}

func TestTheDefaultWorkflowsNameNoVendor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := workflow.Install(t.Context(), e.pool, nopLogger(), "dev"); err != nil {
		t.Fatal(err)
	}
	list := decode[gen.WorkflowList](t, e.do(http.MethodGet, "/workflows", nil), http.StatusOK)
	if len(list.Items) != 3 {
		t.Fatalf("workflows = %d, want 3", len(list.Items))
	}
	for _, w := range list.Items {
		for _, s := range w.Steps {
			if s.Agent == nil {
				continue
			}
			if s.Agent.Run != nil || s.Agent.Fallbacks != nil {
				t.Errorf("%s step %s names a choice: %+v", w.Name, s.Key, s.Agent)
			}
			if independent := s.Key == "review" || s.Key == "security"; (s.Agent.Independent != nil && *s.Agent.Independent) != independent {
				t.Errorf("%s step %s independent = %v", w.Name, s.Key, s.Agent.Independent)
			}
		}
	}
}

// signIn stores the sign-in state a runner reported for one agent type.
func (e *schedEnv) signIn(runner uuid.UUID, agentType, state, kind string) {
	e.t.Helper()
	var k *string
	if kind != "" {
		k = &kind
	}
	e.exec("UPDATE runner_capacities SET sign_in_state = $3, sign_in_kind = $4 WHERE runner_id = $1 AND agent_type = $2", runner, agentType, state, k)
}

func TestARunnerThatIsSignedOutGetsNoRun(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	r1 := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})

	// A host that reports nothing is unknown and stays eligible.
	task := e.started(project.Id)
	e.signIn(r1, "claude", "signed_out", "")
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "waiting" || len(e.hub.started()) != 0 {
		t.Fatalf("signed out: task = %s/%s, starts = %v", st, status, e.hub.started())
	}

	// The host signs in again: the task starts at the next pass.
	e.signIn(r1, "claude", "signed_in", "subscription")
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("after the sign-in: %v", e.hub.started())
	}
}

func TestAnUnknownSignInStaysEligible(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	r1 := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.signIn(r1, "claude", "unknown", "")
	e.started(project.Id)
	e.tick()
	if len(e.hub.started()) != 1 {
		t.Errorf("starts = %v", e.hub.started())
	}
}

func TestAKeyOnASubscriptionAccountGetsNoRunAndTheTaskMovesOn(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	keyed := e.runnerWith("keyed", true, capacity{"claude", "claude-a", 1})
	other := e.runnerWith("other", true, capacity{"claude", "claude-b", 1})
	e.signIn(keyed, "claude", "signed_in", "api_key")
	e.signIn(other, "claude", "signed_in", "subscription")

	e.started(project.Id)
	e.tick()
	if n := len(e.hub.started()); n != 1 {
		t.Fatalf("starts = %v, want one", e.hub.started())
	}
	var runner uuid.UUID
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM sessions").Scan(&runner); err != nil || runner != other {
		t.Fatalf("the run went to %v (%v), want the runner with the subscription %v", runner, err, other)
	}
}

func TestEditingARunnerKeepsItsSignInState(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	r1 := e.runnerWith("r1", true, capacity{"claude", "claude-a", 1}, capacity{"codex", "codex-a", 1})
	e.signIn(r1, "claude", "signed_in", "subscription")
	e.signIn(r1, "codex", "signed_out", "")

	// More slots for claude and no capacity for codex any more.
	body := map[string]any{
		"name": "r1", "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": "claude", "slots": 3}},
	}
	got := decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+r1.String(), body), http.StatusOK)
	if len(got.Capacity) != 1 || got.Capacity[0].Slots != 3 {
		t.Fatalf("capacity = %+v", got.Capacity)
	}
	if s := got.Capacity[0].SignIn; s.State != gen.RunnerSignInStateSignedIn || s.Kind == nil || *s.Kind != gen.RunnerSignInKindSubscription {
		t.Errorf("sign-in after the edit = %+v", s)
	}

	// A capacity that comes back starts unknown, because the old state is gone.
	body["capacity"] = []map[string]any{
		{"agent_type": "claude", "slots": 3},
		{"agent_type": "codex", "slots": 1},
	}
	got = decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+r1.String(), body), http.StatusOK)
	for _, c := range got.Capacity {
		if c.AgentType == gen.Codex && c.SignIn.State != gen.RunnerSignInStateUnknown {
			t.Errorf("codex after it came back = %+v", c.SignIn)
		}
	}
}

// newSignInEnv is a server whose handlers know the fake hub.
func newSignInEnv(t *testing.T) *schedEnv {
	t.Helper()
	hub, clk := newFakeHub(), newClock()
	return &schedEnv{env: newEnvOptions(t, hub, clk.Now, nil, nil, httpserver.WithRunnerHub(&apiHub{fakeHub: hub})), hub: hub, clock: clk}
}

func TestAttachingAnAccountAsksAConnectedRunnerForItsSignIn(t *testing.T) {
	t.Parallel()
	e := newSignInEnv(t)
	runner := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", map[string]any{
		"name": "r1", "enabled": true, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 1}},
	}), http.StatusCreated).Runner
	for _, n := range []string{"claude-a", "claude-b"} {
		decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody(n, "anthropic", "subscription", 20)), http.StatusCreated)
	}
	attach := func(name string) gen.ProviderAccountRunner {
		t.Helper()
		return decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, "/provider-accounts/"+name+"/runners/"+runner.Id.String()+"?replace=true", nil), http.StatusOK)
	}

	if got := attach("claude-a"); got.SignIn.Checking || len(e.hub.takeSignInAsked()) != 0 {
		t.Fatalf("a runner without a connection: %+v, want no check", got.SignIn)
	}

	e.hub.connect(runner.Id)
	if got := attach("claude-b"); !got.SignIn.Checking {
		t.Fatalf("sign-in = %+v, want a running check", got.SignIn)
	}
	// Every answer says so until the runner reported.
	if a := e.account("claude-b"); !a.Runners[0].SignIn.Checking {
		t.Fatalf("account = %+v, want a running check", a.Runners[0].SignIn)
	}
	if r := decode[gen.Runner](t, e.do(http.MethodGet, "/runners/"+runner.Id.String(), nil), http.StatusOK); !r.Capacity[0].SignIn.Checking {
		t.Fatalf("runner = %+v, want a running check", r.Capacity[0].SignIn)
	}
	list := decode[gen.RunnerList](t, e.do(http.MethodGet, "/runners", nil), http.StatusOK)
	if !list.Items[0].Capacity[0].SignIn.Checking {
		t.Fatalf("list = %+v, want a running check", list.Items[0].Capacity[0].SignIn)
	}
	if asked := e.hub.takeSignInAsked(); !slices.Equal(asked, []uuid.UUID{runner.Id}) {
		t.Fatalf("asked = %v, want the runner once", asked)
	}

	// An attach that is refused asks nothing. A runner that is too old takes no second account.
	e.hub.outdated[runner.Id] = true
	expectProblem(t, e.do(http.MethodPut, "/provider-accounts/claude-a/runners/"+runner.Id.String(), nil), http.StatusConflict, gen.InvalidState)
	delete(e.hub.outdated, runner.Id)
	if asked := e.hub.takeSignInAsked(); len(asked) != 0 {
		t.Fatalf("a refused attach asked %v", asked)
	}

	// A runner that is too old to report cannot be asked.
	e.hub.oldRunners = true
	if got := attach("claude-a"); got.SignIn.Checking {
		t.Fatalf("an old runner: %+v, want no check", got.SignIn)
	}
}

func TestChangingARunnerAsksForTheSignInOfANewCapacity(t *testing.T) {
	t.Parallel()
	e := newSignInEnv(t)
	runner := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", map[string]any{
		"name": "r1", "enabled": true, "read_access": true, "capacity": []map[string]any{{"agent_type": "claude", "slots": 1}},
	}), http.StatusCreated).Runner
	e.hub.connect(runner.Id)
	replace := func(name string, types ...string) gen.Runner {
		t.Helper()
		capacity := []map[string]any{}
		for _, ty := range types {
			capacity = append(capacity, map[string]any{"agent_type": ty, "slots": 1})
		}
		return decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+runner.Id.String(), map[string]any{
			"name": name, "enabled": true, "read_access": true, "capacity": capacity,
		}), http.StatusOK)
	}

	if r := replace("renamed", "claude"); r.Capacity[0].SignIn.Checking || len(e.hub.takeSignInAsked()) != 0 {
		t.Fatalf("a change of the name: %+v, want no check", r.Capacity)
	}
	r := replace("renamed", "claude", "codex")
	for _, c := range r.Capacity {
		if !c.SignIn.Checking {
			t.Fatalf("a new capacity: %+v, want a running check", r.Capacity)
		}
	}
	if asked := e.hub.takeSignInAsked(); !slices.Equal(asked, []uuid.UUID{runner.Id}) {
		t.Fatalf("asked = %v, want the runner once", asked)
	}
}

func TestStartRechecksRejectedLogin(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "codex", "model": "gpt-5.5"})
	runner := e.runnerWith("r1", true, capacity{"codex", "codex-a", 2})
	e.signIn(runner, "codex", "signed_in", "subscription")
	_, first := e.running(project.Id)
	second := e.started(project.Id)

	// Stop the tick after it chose the login, before it can start the second task.
	ctx := t.Context()
	tx := e.holdTask(second.Id)
	ticked := make(chan error, 1)
	go func() {
		defer close(ticked)
		ticked <- e.svc.Tick(ctx)
	}()
	defer func() {
		_ = tx.Rollback(ctx)
		if err := <-ticked; err != nil {
			t.Errorf("tick during cleanup: %v", err)
		}
	}()
	dbtest.WaitForWaiter(t, tx)
	e.end(first.RunID, engine.RunFinished{SignedOut: true})
	if e.count(`SELECT count(*) FROM runner_capacities WHERE runner_id = $1
		AND sign_in_state = 'signed_out' AND sign_in_reason = 'not_signed_in'`, runner) != 1 {
		t.Fatal("the rejection did not sign out the login")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-ticked; err != nil {
		t.Fatal(err)
	}
	state, status := e.state(second.Id)
	runs := e.count("SELECT count(*) FROM runs")
	if state != "active" || status != "waiting" || runs != 1 || len(e.hub.started()) != 1 {
		t.Fatalf("after rejection: second task %s/%s, %d runs, starts %v", state, status, runs, e.hub.started())
	}

	e.signIn(runner, "codex", "signed_in", "subscription")
	e.tick()
	e.hub.startOf(t, second.Id)
}

func TestCreateProviderAccountRespectsRetainedBudget(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	post := func(name string) *httptest.ResponseRecorder {
		return e.do(http.MethodPost, "/provider-accounts", providerBody(name, "anthropic", "api", 0))
	}
	remove := func(name string) {
		t.Helper()
		if rec := e.do(http.MethodDelete, "/provider-accounts/"+name, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("delete %s = %d %s", name, rec.Code, rec.Body)
		}
	}
	decode[gen.ProviderAccount](t, post("retired"), http.StatusCreated)
	before := decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "retired", "monthly_usd": 10}}), http.StatusOK)
	if len(before) != 1 || before[0].Account != "retired" {
		t.Fatalf("budget = %+v", before)
	}
	expectField(t, expectProblem(t, post("retired"), http.StatusBadRequest, gen.ValidationFailed), "name", gen.NotUnique)
	remove("retired")

	create := expectProblem(t, post("retired"), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, create, "name", gen.NameInHistory)
	if create.Errors == nil || len(*create.Errors) != 1 || (*create.Errors)[0].Detail == nil || *(*create.Errors)[0].Detail == "" {
		t.Fatal("expected one field error with recovery advice")
	}
	decode[gen.ProviderAccount](t, post("fresh"), http.StatusCreated)
	rename := expectProblem(t, e.do(http.MethodPatch, "/provider-accounts/fresh", map[string]any{"name": "retired"}), http.StatusBadRequest, gen.ValidationFailed)
	if !reflect.DeepEqual(create.Errors, rename.Errors) {
		t.Fatalf("create errors = %+v, rename errors = %+v", create.Errors, rename.Errors)
	}
	accounts := decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK).Items
	if len(accounts) != 1 || accounts[0].Name != "fresh" {
		t.Fatalf("accounts = %+v", accounts)
	}
	if after := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK); !reflect.DeepEqual(before, after) {
		t.Fatalf("budgets changed from %+v to %+v", before, after)
	}
	remove("fresh")
	decode[gen.ProviderAccount](t, post("fresh"), http.StatusCreated)
}
