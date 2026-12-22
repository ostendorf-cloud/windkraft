package resourcetest

import (
	"net/http"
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
