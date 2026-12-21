// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// capacity is one agent type of a runner with its account.
type capacity struct {
	agentType, account string
	slots              int
}

// typedProfile creates an agent profile of an agent type.
func (e *env) typedProfile(name, agentType, model string) {
	e.t.Helper()
	decode[gen.AgentProfile](e.t, e.do(http.MethodPost, "/agent-profiles", map[string]any{
		"name": name, "agent_type": agentType, "model": model,
	}), http.StatusCreated)
}

// runnerWith creates a connected runner with a capacity and an account per agent type.
func (e *schedEnv) runnerWith(name string, readAccess bool, caps ...capacity) uuid.UUID {
	e.t.Helper()
	list := make([]map[string]any, 0, len(caps))
	types := make([]string, 0, len(caps))
	for _, c := range caps {
		list = append(list, map[string]any{"agent_type": c.agentType, "slots": c.slots, "account": c.account})
		types = append(types, c.agentType)
	}
	body := map[string]any{"name": name, "account": caps[0].account, "enabled": true, "read_access": readAccess, "capacity": list}
	id := decode[gen.RunnerWithToken](e.t, e.do(http.MethodPost, "/runners", body), http.StatusCreated).Runner.Id
	e.exec("UPDATE runners SET last_seen_at = $1 WHERE id = $2", e.clock.Now(), id)
	for _, c := range caps {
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

// quota stores a reading of the quota of an account, taken now.
func (e *schedEnv) quota(account string, percent int) {
	e.t.Helper()
	e.exec("UPDATE provider_accounts SET quota_left_percent = $2, quota_observed_at = $3 WHERE name = $1", account, percent, e.clock.Now())
}

// reviewFlow creates the workflow implement, then an independent review that may run on claude-opus or codex.
func (e *schedEnv) reviewFlow(private bool) gen.Project {
	e.t.Helper()
	e.typedProfile("claude-sonnet", "claude", "sonnet")
	e.typedProfile("claude-opus", "claude", "opus")
	e.typedProfile("codex", "codex", "gpt")
	steps := []map[string]any{
		{
			"key": "implement", "name": "Implement", "type": "agent",
			"agent":    map[string]any{"agent_profile": "claude-sonnet", "instruction": "p"},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}},
		},
		{
			"key": "review", "name": "Review", "type": "agent",
			"agent": map[string]any{
				"agent_profile": "claude-opus", "agent_profiles": []string{"claude-opus", "codex"}, "independent": true, "instruction": "p",
			},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}},
		},
	}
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
		"skills": map[string]any{"repository_url": skillsRepository, "ref": skillsRef},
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

func TestPlacementFollowsTheProfileOrderThenTheQuota(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.typedProfile("codex", "codex", "gpt")
	e.typedProfile("claude-sonnet", "claude", "sonnet")
	steps := []map[string]any{{
		"key": "build", "name": "Build", "type": "agent",
		"agent":    map[string]any{"agent_profile": "codex", "agent_profiles": []string{"codex", "claude-sonnet"}, "instruction": "p"},
		"outcomes": []map[string]any{{"key": "ok", "to": "next"}},
	}}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 3})
	e.quota("claude-a", 95)
	low := e.runnerWith("codex-low", true, capacity{"codex", "codex-low", 1})
	high := e.runnerWith("codex-high", true, capacity{"codex", "codex-high", 1})
	e.quota("codex-low", 30)
	e.quota("codex-high", 80)

	first := e.started(project.Id)
	second := e.started(project.Id)
	third := e.started(project.Id)
	e.tick()

	// The profile order wins over a better quota: codex comes before claude.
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
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
	project := e.project("shop", w.Id)
	e.runnerWith("r1", true, capacity{"claude", "claude-a", 1})
	e.exec("UPDATE provider_accounts SET billing = 'unknown' WHERE name = 'claude-a'")

	task := e.started(project.Id)
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "waiting" || len(e.hub.started()) != 0 {
		t.Fatalf("task = %s/%s, starts = %v", st, status, e.hub.started())
	}
	accounts := decode[[]gen.ProviderAccount](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK)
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
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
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
	e.typedProfile("codex", "codex", "gpt")
	w := e.workflow("flow", "codex", "build")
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
	e.typedProfile("codex", "codex", "gpt")
	w := e.workflow("flow", "codex", "build")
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
	accounts := decode[[]gen.ProviderAccount](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK)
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

func TestALimitPauseMovesAReadyTaskToAnotherRunner(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
	project := e.project("shop", w.Id)
	bound := e.runnerWith("bound", true, capacity{"claude", "claude-a", 1})
	other := e.runnerWith("other", true, capacity{"claude", "claude-b", 1})

	task := e.started(project.Id)
	e.exec("UPDATE tasks SET runner_id = $2 WHERE id = $1", task.Id, bound)
	e.exec("UPDATE task_step_counters SET visits = 2, failures = 1 WHERE task_id = $1 AND step_key = 'build'", task.Id)
	e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('claude-a', 'claude', $1)", e.clock.Now().Add(time.Hour))

	e.tick()
	start := e.hub.lastStart(t)
	if start.TaskID != task.Id || start.Resume {
		t.Fatalf("start = %+v", start)
	}
	var runner uuid.UUID
	var visits, failures int
	if err := e.pool.QueryRow(t.Context(), "SELECT runner_id FROM tasks WHERE id = $1", task.Id).Scan(&runner); err != nil || runner != other {
		t.Errorf("the task is on %v, want %v", runner, other)
	}
	if err := e.pool.QueryRow(t.Context(), "SELECT visits, failures FROM task_step_counters WHERE task_id = $1 AND step_key = 'build'", task.Id).Scan(&visits, &failures); err != nil ||
		visits != 2 || failures != 1 {
		t.Errorf("visits = %d, failures = %d, %v", visits, failures, err)
	}
}

func TestAMoveNeverWidensTheReadAccessOrLeavesTheAllowedRunners(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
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
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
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
		"name": name, "family": family, "billing": billing, "extra_usage": false,
		"reserve_percent": reserve, "public_projects": false,
	}
}

func TestReplaceProviderAccountsChecksTheList(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.runnerWith("r1", true, capacity{"claude", "claude-a", 1}, capacity{"codex", "codex-a", 1})
	put := func(list ...map[string]any) *httptest.ResponseRecorder {
		return e.do(http.MethodPut, "/provider-accounts", list)
	}
	good := []map[string]any{providerBody("claude-a", "anthropic", "subscription", 20), providerBody("codex-a", "openai", "api", 10)}

	t.Run("a duplicate name", func(t *testing.T) {
		p := expectProblem(t, put(append(slices.Clone(good), providerBody("claude-a", "anthropic", "api", 20))...), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "[2].name", gen.NotUnique)
	})
	t.Run("a reserve out of range", func(t *testing.T) {
		for _, reserve := range []int{-1, 91} {
			p := expectProblem(t, put(providerBody("claude-a", "anthropic", "subscription", reserve), good[1]), http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, "[0].reserve_percent", gen.OutOfRange)
		}
	})
	t.Run("a family that does not fit the agent type", func(t *testing.T) {
		p := expectProblem(t, put(providerBody("claude-a", "openai", "subscription", 20), good[1]), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "[0].family", gen.InvalidFormat)
	})
	t.Run("an account in use cannot be removed", func(t *testing.T) {
		expectProblem(t, put(good[0]), http.StatusConflict, gen.InvalidState)
	})
	t.Run("nothing changed after the errors", func(t *testing.T) {
		accounts := decode[[]gen.ProviderAccount](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK)
		if len(accounts) != 2 {
			t.Fatalf("accounts = %+v", accounts)
		}
	})
	t.Run("a valid list is stored and an unused account can go", func(t *testing.T) {
		extra := providerBody("spare", "google", "api", 0)
		got := decode[[]gen.ProviderAccount](t, put(append(slices.Clone(good), extra)...), http.StatusOK)
		if len(got) != 3 {
			t.Fatalf("stored = %+v", got)
		}
		for _, a := range got {
			if a.Name == "codex-a" && (a.Billing != gen.ProviderBillingApi || a.ReservePercent != 10 || a.BlockedBy == nil || *a.BlockedBy != gen.ProviderAccountBlockedByApiWithoutBudget) {
				t.Errorf("codex-a = %+v, want API billing, reserve 10, blocked without a budget", a)
			}
		}
		got = decode[[]gen.ProviderAccount](t, put(good...), http.StatusOK)
		if len(got) != 2 {
			t.Fatalf("after the removal = %+v", got)
		}
	})
}

func TestAnOffCapacityDoesNotCountForTheFamilyOfAnAccount(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	body := runnerBody("form")
	body["account"] = "a"
	body["capacity"] = []map[string]any{
		{"agent_type": "claude", "slots": 1, "account": "a"},
		{"agent_type": "codex", "slots": 0, "account": "a"},
	}
	decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", body), http.StatusCreated)
	got := decode[[]gen.ProviderAccount](t, e.do(http.MethodPut, "/provider-accounts", []map[string]any{providerBody("a", "anthropic", "subscription", 20)}), http.StatusOK)
	if len(got) != 1 || got[0].Family != gen.Anthropic {
		t.Errorf("accounts = %+v", got)
	}
}

func TestAWorkflowStepTakesAListOfProfiles(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.profile("claude-sonnet")
	e.typedProfile("codex", "codex", "gpt-5")
	step := func(profile any, list any) map[string]any {
		s := agentStep("build", "claude-sonnet")
		agentPart := s["agent"].(map[string]any)
		agentPart["agent_profile"] = profile
		if list != nil {
			agentPart["agent_profiles"] = list
		}
		return s
	}
	post := func(s map[string]any) *httptest.ResponseRecorder {
		return e.do(http.MethodPost, "/workflows", map[string]any{"name": uuid.NewString(), "steps": []map[string]any{s}})
	}

	t.Run("the old single profile still works", func(t *testing.T) {
		w := decode[gen.Workflow](t, post(step("claude-sonnet", nil)), http.StatusCreated)
		if w.Steps[0].Agent.AgentProfiles != nil {
			t.Errorf("agent_profiles = %v, want none", *w.Steps[0].Agent.AgentProfiles)
		}
	})
	t.Run("an ordered list", func(t *testing.T) {
		w := decode[gen.Workflow](t, post(step("claude-sonnet", []string{"claude-sonnet", "codex"})), http.StatusCreated)
		if got := w.Steps[0].Agent.AgentProfiles; got == nil || !slices.Equal(*got, []string{"claude-sonnet", "codex"}) {
			t.Errorf("agent_profiles = %v", got)
		}
	})
	t.Run("the first entry must be the single profile", func(t *testing.T) {
		p := expectProblem(t, post(step("claude-sonnet", []string{"codex", "claude-sonnet"})), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.agent_profiles", gen.InvalidFormat)
	})
	t.Run("a profile that does not exist", func(t *testing.T) {
		p := expectProblem(t, post(step("claude-sonnet", []string{"claude-sonnet", "ghost"})), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.agent_profiles[1]", gen.UnknownAgentProfile)
	})
	t.Run("not more than three, no repeat", func(t *testing.T) {
		e.typedProfile("c2", "codex", "m")
		e.typedProfile("c3", "codex", "m")
		p := expectProblem(t, post(step("claude-sonnet", []string{"claude-sonnet", "codex", "c2", "c3"})), http.StatusBadRequest, gen.ValidationFailed)
		// The contract limits the list to three entries before the workflow rules run.
		expectField(t, p, "steps[0].agent.agent_profiles", gen.TooLong)
		p = expectProblem(t, post(step("claude-sonnet", []string{"claude-sonnet", "codex", "codex"})), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "steps[0].agent.agent_profiles", gen.NotUnique)
	})
}

func TestTheDefaultWorkflowListsAnIndependentProfileOnlyWhenItExists(t *testing.T) {
	t.Parallel()
	steps := func(e *env) map[string][]string {
		list := decode[gen.WorkflowList](e.t, e.do(http.MethodGet, "/workflows", nil), http.StatusOK)
		out := map[string][]string{}
		for _, w := range list.Items {
			if w.Name != workflow.DefaultWorkflowName {
				continue
			}
			for _, s := range w.Steps {
				if s.Agent != nil && s.Agent.AgentProfiles != nil {
					out[s.Key] = *s.Agent.AgentProfiles
				}
			}
		}
		return out
	}
	t.Run("without a codex profile", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		if err := workflow.EnsureDefaults(t.Context(), e.pool, nopLogger()); err != nil {
			t.Fatal(err)
		}
		if got := steps(e); len(got) != 0 {
			t.Errorf("lists = %v, want none", got)
		}
	})
	t.Run("with a codex profile", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.typedProfile("codex", "codex", "gpt-5")
		if err := workflow.EnsureDefaults(t.Context(), e.pool, nopLogger()); err != nil {
			t.Fatal(err)
		}
		got := steps(e)
		for _, key := range []string{"review", "security"} {
			if !slices.Equal(got[key], []string{"claude-opus", "codex"}) {
				t.Errorf("%s = %v, want [claude-opus codex]", key, got[key])
			}
		}
		if len(got) != 2 {
			t.Errorf("lists = %v, want review and security only", got)
		}
	})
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
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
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
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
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
	e.profile("claude-sonnet")
	w := e.workflow("flow", "claude-sonnet", "build")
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
		"name": "r1", "account": "claude-a", "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": "claude", "slots": 3, "account": "claude-a"}},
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
		{"agent_type": "claude", "slots": 3, "account": "claude-a"},
		{"agent_type": "codex", "slots": 1, "account": "codex-a"},
	}
	got = decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+r1.String(), body), http.StatusOK)
	for _, c := range got.Capacity {
		if c.AgentType == gen.Codex && c.SignIn.State != gen.RunnerSignInStateUnknown {
			t.Errorf("codex after it came back = %+v", c.SignIn)
		}
	}
}
