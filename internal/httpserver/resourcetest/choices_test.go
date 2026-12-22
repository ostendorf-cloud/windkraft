// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// choiceFlow creates a workflow of one agent step with a choice and a project on it.
func (e *schedEnv) choiceFlow(run map[string]any, fallbacks ...map[string]any) gen.Project {
	e.t.Helper()
	steps := []map[string]any{choiceStep("build", run, fallbacks...)}
	w := decode[gen.Workflow](e.t, e.do(http.MethodPost, "/workflows", map[string]any{"name": uuid.NewString(), "steps": steps}), http.StatusCreated)
	return e.project("shop", w.Id)
}

// defaultRun sets the default choice of the installation.
func (e *schedEnv) defaultRun(run any) {
	e.t.Helper()
	decode[gen.Settings](e.t, e.do(http.MethodPut, "/settings", map[string]any{
		"independent_family": false, "suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil},
		"skills":      map[string]any{"repository_url": skillsRepository, "ref": skillsRef},
		"default_run": run,
	}), http.StatusOK)
}

func (e *schedEnv) lastStart() engine.RunStart {
	e.t.Helper()
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	if len(e.hub.starts) == 0 {
		e.t.Fatal("nothing started")
	}
	return e.hub.starts[len(e.hub.starts)-1]
}

func TestAFallbackTakesOverWhenTheRunIsNotPossible(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "claude", "model": "opus"}, map[string]any{"provider": "codex", "model": "gpt-5.5"})
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})
	e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('claude-a', 'claude', $1)", e.clock.Now().Add(time.Hour))

	e.started(project.Id)
	e.tick()

	got := e.lastStart()
	if got.AgentType != "codex" || got.Account != "codex-a" || got.Model != "gpt-5.5" {
		t.Errorf("start = %s/%s/%s, want codex/codex-a/gpt-5.5", got.AgentType, got.Account, got.Model)
	}
}

func TestTheRunComesBeforeItsFallbacks(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "claude", "model": "opus"}, map[string]any{"provider": "codex"})
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})
	e.quota("claude-a", 50)
	e.quota("codex-a", 90)

	e.started(project.Id)
	e.tick()

	if got := e.lastStart(); got.AgentType != "claude" || got.Model != "opus" {
		t.Errorf("start = %s/%s, want claude/opus although codex has more quota", got.AgentType, got.Model)
	}
}

func TestANamedAccountIsTheOnlyOneThatServesTheChoice(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.do(http.MethodPost, "/provider-accounts", providerBody("claude-b", "anthropic", "subscription", 20))
	project := e.choiceFlow(map[string]any{"provider": "claude", "account": "claude-b"})
	e.runnerWith("host-a", true, capacity{"claude", "claude-a", 1})
	e.quota("claude-a", 99)

	task := e.started(project.Id)
	e.tick()
	if len(e.hub.started()) != 0 {
		t.Fatalf("the account claude-b is not on a runner, yet %v started", e.hub.started())
	}
	if st, status := e.state(task.Id); st != "active" || status != "waiting" {
		t.Errorf("the task is %s/%s", st, status)
	}

	e.runnerWith("host-b", true, capacity{"claude", "claude-b", 1})
	e.quota("claude-b", 50)
	e.tick()
	if got := e.lastStart(); got.Account != "claude-b" {
		t.Errorf("account = %q, want claude-b", got.Account)
	}
}

func TestAnyAccountOfAProviderTakesTheOneWithTheMostQuotaLeft(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "claude"})
	e.runnerWith("host-a", true, capacity{"claude", "claude-a", 1})
	e.runnerWith("host-b", true, capacity{"claude", "claude-b", 1})
	e.quota("claude-a", 20)
	e.quota("claude-b", 70)

	e.started(project.Id)
	e.tick()
	if got := e.lastStart(); got.Account != "claude-b" {
		t.Errorf("account = %q, want claude-b with the most left", got.Account)
	}
}

func TestAStepWithoutARunTakesTheDefaultOfTheInstallation(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.defaultRun(map[string]any{"provider": "codex", "model": "gpt-5.5"})
	project := e.choiceFlow(nil)
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})
	e.quota("claude-a", 99)

	e.started(project.Id)
	e.tick()
	if got := e.lastStart(); got.AgentType != "codex" || got.Model != "gpt-5.5" {
		t.Errorf("start = %s/%s, want the default codex/gpt-5.5", got.AgentType, got.Model)
	}
}

func TestWithoutARunAndADefaultAnyProviderServesTheStep(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(nil)
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})

	e.started(project.Id)
	e.tick()
	if got := e.lastStart(); got.AgentType != "codex" || got.Model != "" {
		t.Errorf("start = %s/%q, want codex with the default model", got.AgentType, got.Model)
	}
}

func TestADeletedDefaultAccountIsRefusedWhileASettingNamesIt(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("claude-a", "anthropic", "subscription", 20)), http.StatusCreated)
	e.defaultRun(map[string]any{"provider": "claude", "account": "claude-a"})

	p := expectProblem(t, e.do(http.MethodDelete, "/provider-accounts/claude-a", nil), http.StatusConflict, gen.Conflict)
	if !strings.Contains(p.Title, "default_run") {
		t.Errorf("the refusal does not say what uses the account: %+v", p)
	}
}

func TestAWorkflowThatNamesAnAccountKeepsItFromBeingDeleted(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("claude-a", "anthropic", "subscription", 20)), http.StatusCreated)
	steps := []map[string]any{choiceStep("build", map[string]any{"provider": "claude"}, map[string]any{"provider": "claude", "account": "claude-a"})}
	decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "my flow", "steps": steps}), http.StatusCreated)

	p := expectProblem(t, e.do(http.MethodDelete, "/provider-accounts/claude-a", nil), http.StatusConflict, gen.Conflict)
	if !strings.Contains(p.Title, "my flow") {
		t.Errorf("the refusal does not name the workflow: %+v", p)
	}
}

func TestTheAccountListCarriesTheKnownModels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	list := decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK)
	for _, p := range []string{"claude", "codex", "antigravity", "opencode"} {
		if _, ok := list.KnownModels[p]; !ok {
			t.Errorf("no entry for %s in %v", p, list.KnownModels)
		}
	}
	if len(list.KnownModels["claude"]) == 0 || len(list.KnownModels["codex"]) == 0 {
		t.Errorf("known models = %v", list.KnownModels)
	}
}

func TestTheAccountListCarriesTheThinkingLevels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	list := decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK)
	want := []gen.ThinkingLevel{gen.ThinkingLevelLow, gen.ThinkingLevelMedium, gen.ThinkingLevelHigh}
	for _, p := range []string{"claude", "codex", "antigravity"} {
		if !slices.Equal(list.ThinkingLevels[p], want) {
			t.Errorf("levels of %s = %v, want %v", p, list.ThinkingLevels[p], want)
		}
	}
	if levels, ok := list.ThinkingLevels["opencode"]; !ok || len(levels) != 0 {
		t.Errorf("levels of opencode = %v, %v, want an empty list", levels, ok)
	}
}

func TestAReplaceWithoutTheChoicesKeepsTheDefault(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.defaultRun(map[string]any{"provider": "codex", "model": "gpt-5.5"})
	// An older client that does not know the field replaces the settings.
	body := map[string]any{
		"independent_family": false, "suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil},
		"skills": map[string]any{"repository_url": skillsRepository, "ref": skillsRef},
	}
	s := decode[gen.Settings](t, e.do(http.MethodPut, "/settings", body), http.StatusOK)
	if c := choiceOf(t, s.DefaultRun); c == nil || c.Provider != gen.Codex {
		t.Errorf("default_run = %s, want it kept", s.DefaultRun)
	}
	body["default_run"] = nil
	s = decode[gen.Settings](t, e.do(http.MethodPut, "/settings", body), http.StatusOK)
	if c := choiceOf(t, s.DefaultRun); c != nil {
		t.Errorf("default_run = %s, want it cleared by null", s.DefaultRun)
	}
}

func TestAnyProviderTakesTheMostQuotaLeftNotAFixedProvider(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(nil)
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})
	e.quota("claude-a", 50)
	e.quota("codex-a", 90)

	e.started(project.Id)
	e.tick()
	if got := e.lastStart(); got.AgentType != "codex" {
		t.Errorf("start = %s, want codex with the most quota left", got.AgentType)
	}
}

func TestAFallbackOfTheFamilyThatWroteIsNotTakenWhenReviewsAreIndependent(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	review := choiceStep("review", map[string]any{"provider": "codex"}, map[string]any{"provider": "claude"})
	review["agent"].(map[string]any)["independent"] = true
	steps := []map[string]any{agentStep("implement"), review}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	e.settings(true)
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 2})

	task := e.started(project.Id)
	e.tick()
	e.finishRun(e.lastStart().RunID, okResult("ok"))

	// Codex is not there and the fallback is the family that wrote: the review waits.
	e.tick()
	if st, status := e.state(task.Id); st != "active" || status != "waiting" || len(e.hub.started()) != 1 {
		t.Fatalf("the review took the fallback of the writer family: %s/%s, %v", st, status, e.startedTypes())
	}
}

func TestARunOnAFallbackCountsAgainstTheLimitsOfTheTask(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "claude"}, map[string]any{"provider": "codex"})
	e.runnerWith("host", true, capacity{"claude", "claude-a", 1}, capacity{"codex", "codex-a", 1})
	setDefaultLimits(t, e.env, map[string]any{"runs": 1, "cost_usd": nil, "run_seconds": nil})
	task := e.newTask(project.Id, "limited")
	e.apply(task.Id, engine.Command{Kind: engine.CmdStart})
	// The run on the fallback, a Codex run, ended already.
	e.exec(`WITH s AS (
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model, ended)
			SELECT $1, 'build', 'Build', id, 'codex-a', 'codex', '', true FROM runners RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at)
		SELECT id, 1, 'failed', now() - interval '2 minutes', now() - interval '1 minute' FROM s`, task.Id)

	e.tick()
	got := e.getTask(task.Id)
	if len(e.hub.starts) != 0 || got.State != gen.TaskStateNeedsAttention || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReasonLimitReached {
		t.Errorf("task = %s %v, starts = %d, want limit_reached and no start on either choice", got.State, got.AttentionReason, len(e.hub.starts))
	}
}

// sessionThinking seeds a session of the task on the runner that already ran once, at a thinking level.
func (e *schedEnv) sessionThinking(task, runner uuid.UUID, thinking string) {
	e.t.Helper()
	e.exec(`WITH s AS (
			INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model, thinking)
			VALUES ($1, 'build', 'build', $2, 'claude-a', 'claude', 'opus', $3) RETURNING id)
		INSERT INTO runs (session_id, attempt, state, started_at, ended_at) SELECT id, 1, 'succeeded', now(), now() FROM s`, task, runner, thinking)
}

func (e *schedEnv) sessionsOf(task uuid.UUID) (alive int, thinking []string) {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT thinking, NOT ended FROM sessions WHERE task_id = $1 ORDER BY created_at, id`, task)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var level string
		var isAlive bool
		if err := rows.Scan(&level, &isAlive); err != nil {
			e.t.Fatal(err)
		}
		thinking = append(thinking, level)
		if isAlive {
			alive++
		}
	}
	return alive, thinking
}

func TestAnotherThinkingLevelEndsTheSessionAndStartsANewOne(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "claude", "model": "opus", "thinking": "high"})
	runner := e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	task := e.started(project.Id)
	e.sessionThinking(task.Id, runner, "low")

	e.tick()

	got := e.lastStart()
	if got.Resume || got.Thinking != "high" {
		t.Errorf("start = resume %v, thinking %q, want a new session at high", got.Resume, got.Thinking)
	}
	if alive, levels := e.sessionsOf(task.Id); alive != 1 || !slices.Equal(levels, []string{"low", "high"}) {
		t.Errorf("sessions = %v with %d alive, want the low one ended and a high one alive", levels, alive)
	}
}

func TestTheSameThinkingLevelResumesTheSession(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "claude", "model": "opus", "thinking": "high"})
	runner := e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	task := e.started(project.Id)
	e.sessionThinking(task.Id, runner, "high")

	e.tick()

	if got := e.lastStart(); !got.Resume || got.Thinking != "high" {
		t.Errorf("start = resume %v, thinking %q, want the session resumed at high", got.Resume, got.Thinking)
	}
	if alive, levels := e.sessionsOf(task.Id); alive != 1 || len(levels) != 1 {
		t.Errorf("sessions = %v with %d alive, want one", levels, alive)
	}
}

func TestNoThinkingLevelIsAnotherLevelThanHigh(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "claude", "model": "opus"})
	runner := e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	task := e.started(project.Id)
	e.sessionThinking(task.Id, runner, "high")

	e.tick()

	if got := e.lastStart(); got.Resume || got.Thinking != "" {
		t.Errorf("start = resume %v, thinking %q, want a new session at the default", got.Resume, got.Thinking)
	}
}

func TestAFallbackStartsItsOwnSessionAtItsOwnLevel(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(map[string]any{"provider": "claude", "model": "opus", "thinking": "high"},
		map[string]any{"provider": "codex", "model": "gpt-5.5", "thinking": "low"})
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})
	e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('claude-a', 'claude', $1)", e.clock.Now().Add(time.Hour))

	e.started(project.Id)
	e.tick()

	if got := e.lastStart(); got.AgentType != "codex" || got.Thinking != "low" {
		t.Errorf("start = %s at %q, want codex at low", got.AgentType, got.Thinking)
	}
}

func TestAStepWithFallbacksButNoRunTriesAnyProviderFirst(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(nil, map[string]any{"provider": "codex", "model": "gpt-5.5"})
	e.runnerWith("claude-host", true, capacity{"claude", "claude-a", 1})
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})
	e.quota("claude-a", 90)
	e.quota("codex-a", 10)

	e.started(project.Id)
	e.tick()

	if got := e.lastStart(); got.AgentType != "claude" || got.Model != "" {
		t.Errorf("start = %s/%q, want claude with the default model: any provider comes before the fallback", got.AgentType, got.Model)
	}
}

func TestAStepWithFallbacksButNoRunUsesTheFallbackWhenNoOtherProviderCan(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.choiceFlow(nil, map[string]any{"provider": "codex", "model": "gpt-5.5"})
	e.runnerWith("codex-host", true, capacity{"codex", "codex-a", 1})

	e.started(project.Id)
	e.tick()

	if got := e.lastStart(); got.AgentType != "codex" {
		t.Errorf("start = %s, want codex", got.AgentType)
	}
}
