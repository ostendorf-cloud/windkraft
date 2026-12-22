// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"crypto/sha256"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

func runnerBody(name string) map[string]any {
	return map[string]any{
		"name": name, "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": "claude", "slots": 2}},
	}
}

func (e *env) storedHash(id uuid.UUID) []byte {
	e.t.Helper()
	var hash []byte
	if err := e.pool.QueryRow(e.t.Context(), "SELECT token_hash FROM runners WHERE id = $1", id).Scan(&hash); err != nil {
		e.t.Fatalf("read token hash: %v", err)
	}
	return hash
}

func TestRunnerLifecycleAndToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", runnerBody("workstation")), http.StatusCreated)
	if created.Runner.Connected || !created.Runner.Enabled || !created.Runner.ReadAccess || len(created.Runner.Capacity) != 1 || created.Runner.Capacity[0].Slots != 2 {
		t.Errorf("runner = %+v", created.Runner)
	}
	if !strings.HasPrefix(created.Token, token.Prefix) || len(created.Token) < 40 {
		t.Errorf("token = %q", created.Token)
	}

	// Only the hash is stored, and it matches the token in constant time.
	hash := e.storedHash(created.Runner.Id)
	sum := sha256.Sum256([]byte(created.Token))
	if !bytes.Equal(hash, sum[:]) || bytes.Contains(hash, []byte(created.Token)) || !token.Equal(created.Token, hash) {
		t.Error("the stored value is not the hash of the token")
	}
	var leaked int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM runners WHERE name LIKE $1", "%"+created.Token+"%").Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("token in a column: %d, %v", leaked, err)
	}
	if strings.Contains(e.logs.String(), created.Token) {
		t.Error("the token is in the log")
	}

	// A read never returns the token.
	rec := e.do(http.MethodGet, "/runners/"+created.Runner.Id.String(), nil)
	if strings.Contains(rec.Body.String(), "token") {
		t.Errorf("get shows a token: %s", rec.Body.String())
	}
	got := decode[gen.Runner](t, rec, http.StatusOK)
	if got.Name != "workstation" {
		t.Errorf("get = %+v", got)
	}

	body := runnerBody("renamed")
	body["enabled"] = false
	body["read_access"] = false
	body["capacity"] = []map[string]any{{"agent_type": "claude", "slots": 5}}
	replaced := decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+created.Runner.Id.String(), body), http.StatusOK)
	if replaced.Name != "renamed" || replaced.Enabled || replaced.ReadAccess || replaced.Capacity[0].Slots != 5 {
		t.Errorf("replaced = %+v", replaced)
	}
	if !bytes.Equal(e.storedHash(created.Runner.Id), hash) {
		t.Error("replace changed the token")
	}

	rotated := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners/"+created.Runner.Id.String()+"/rotate-token", nil), http.StatusOK)
	newHash := e.storedHash(created.Runner.Id)
	if rotated.Token == created.Token || token.Equal(created.Token, newHash) || !token.Equal(rotated.Token, newHash) {
		t.Error("the old token still matches or the new one does not")
	}
	if strings.Contains(e.logs.String(), rotated.Token) {
		t.Error("the new token is in the log")
	}
}

func TestRunnerErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", runnerBody("one")), http.StatusCreated)

	t.Run("two capacities for one agent type", func(t *testing.T) {
		body := runnerBody("x")
		body["capacity"] = []map[string]any{{"agent_type": "claude", "slots": 1}, {"agent_type": "claude", "slots": 2}}
		p := expectProblem(t, e.do(http.MethodPost, "/runners", body), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "capacity[1].agent_type", gen.NotUnique)
	})
	t.Run("too many slots", func(t *testing.T) {
		body := runnerBody("x")
		body["capacity"] = []map[string]any{{"agent_type": "claude", "slots": 51}}
		p := expectProblem(t, e.do(http.MethodPut, "/runners/"+created.Runner.Id.String(), body), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "capacity[0].slots", gen.OutOfRange)
	})
	t.Run("not found", func(t *testing.T) {
		id := uuid.NewString()
		expectProblem(t, e.do(http.MethodGet, "/runners/"+id, nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodPut, "/runners/"+id, runnerBody("x")), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodPost, "/runners/"+id+"/rotate-token", nil), http.StatusNotFound, gen.NotFound)
	})
}

// capacityAccounts are the accounts of the capacities of a runner by agent type, "" for none.
func capacityAccounts(r gen.Runner) map[gen.AgentType]string {
	got := map[gen.AgentType]string{}
	for _, c := range r.Capacity {
		got[c.AgentType] = ""
		if c.Account != nil {
			got[c.AgentType] = *c.Account
		}
	}
	return got
}

// A new capacity takes the only account of the family of its program, and none with no or several
// of them. No write of a runner makes an account.
func TestANewCapacityTakesOnlyTheOnlyAccountOfItsProgram(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	add := func(name, family string) {
		t.Helper()
		decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody(name, family, "subscription", 20)), http.StatusCreated)
	}
	accounts := func() int {
		t.Helper()
		return len(decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK).Items)
	}
	body := func(name string, codex, opencode int) map[string]any {
		b := runnerBody(name)
		b["capacity"] = []map[string]any{
			{"agent_type": "claude", "slots": 2},
			{"agent_type": "codex", "slots": codex},
			{"agent_type": "opencode", "slots": opencode},
			{"agent_type": "antigravity", "slots": 0},
		}
		return b
	}
	create := func(b map[string]any) gen.Runner {
		t.Helper()
		return decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", b), http.StatusCreated).Runner
	}
	put := func(id uuid.UUID, b map[string]any) gen.Runner {
		t.Helper()
		return decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+id.String(), b), http.StatusOK)
	}
	want := func(step string, r gen.Runner, w map[gen.AgentType]string) {
		t.Helper()
		if got := capacityAccounts(r); !maps.Equal(got, w) {
			t.Errorf("%s: accounts = %v, want %v", step, got, w)
		}
	}

	none := create(body("none", 0, 0))
	want("without any account", none, map[gen.AgentType]string{gen.Claude: ""})
	if n := accounts(); n != 0 {
		t.Fatalf("accounts = %d, want none made", n)
	}

	add("work", "anthropic")
	add("gpt-a", "openai")
	add("gpt-b", "openai")
	// Saved again after the first account exists. Codex has two accounts and OpenCode none of its family.
	want("saved again", put(none.Id, body("none", 1, 1)), map[gen.AgentType]string{gen.Claude: "work", gen.Codex: "", gen.Opencode: ""})

	// A capacity keeps its account when there are several by now.
	add("second", "anthropic")
	add("local", "other")
	want("kept", put(none.Id, body("none", 0, 0)), map[gen.AgentType]string{gen.Claude: "work", gen.Codex: "", gen.Opencode: "local"})
	want("several", create(body("several", 1, 1)), map[gen.AgentType]string{gen.Claude: "", gen.Codex: "", gen.Opencode: "local"})
	if n := accounts(); n != 5 {
		t.Errorf("accounts = %d, want the 5 of the person", n)
	}
}

func TestACapacityWithoutAnAccountStartsNoRunUntilOneIsPutOn(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", runnerBody("r1")), http.StatusCreated).Runner.Id
	e.exec("UPDATE runners SET last_seen_at = $1 WHERE id = $2", e.clock.Now(), runner)
	e.hub.connect(runner)
	e.signIn(runner, "claude", "signed_in", "subscription")
	task := e.started(project.Id)
	e.tick()
	if _, status := e.state(task.Id); status != "waiting" || len(e.startedTypes()) != 0 {
		t.Fatalf("a capacity without an account started a run: %s, %v", status, e.startedTypes())
	}

	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("work", "anthropic", "subscription", 20)), http.StatusCreated)
	// Putting an account on a capacity without one replaces nothing.
	got := decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, "/provider-accounts/work/runners/"+runner.String(), nil), http.StatusOK)
	if got.SignIn.State != gen.RunnerSignInStateSignedIn {
		t.Errorf("sign-in = %s, want the state of the host to stay", got.SignIn.State)
	}
	e.tick()
	if _, status := e.state(task.Id); status != "running" || e.lastStart().Account != "work" {
		t.Errorf("task = %s, want it running on the account", status)
	}
}

// The account of a capacity can change while a run is live. The limit the run hits is the one of the
// account it ran on.
func TestAUsageLimitPausesTheAccountOfTheRun(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	project := e.project("shop", e.workflow("flow", "build").Id)
	runner := e.runnerOf("r1", "old", 1, true)
	e.started(project.Id)
	e.tick()
	start := e.lastStart()
	decode[gen.ProviderAccount](t, e.do(http.MethodPost, "/provider-accounts", providerBody("new", "anthropic", "subscription", 20)), http.StatusCreated)
	decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, "/provider-accounts/new/runners/"+runner.String()+"?replace=true", nil), http.StatusOK)

	if err := e.svc.Reports().RunFinished(t.Context(), start.RunID, engine.RunFinished{UsageLimit: true}); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	pauses := decode[gen.Scheduler](t, e.do(http.MethodGet, "/scheduler", nil), http.StatusOK).LimitPauses
	if len(pauses) != 1 || pauses[0].Account != "old" {
		t.Errorf("pauses = %+v, want the account of the run", pauses)
	}
}

func TestRunnerPagination(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, n := range []string{"e", "b", "d", "a", "c"} {
		decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", runnerBody(n)), http.StatusCreated)
	}
	count, names := pages(t, e, "/runners", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.RunnerList](t, rec, http.StatusOK)
		out := make([]string, 0, len(list.Items))
		for _, r := range list.Items {
			out = append(out, r.Name)
		}
		return out, list.NextCursor
	})
	if count != 3 || !slices.Equal(names, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("pages = %d, names = %v", count, names)
	}
}

func TestTokenAnswersAreNotCached(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	rec := e.do(http.MethodPost, "/runners", runnerBody("one"))
	created := decode[gen.RunnerWithToken](t, rec, http.StatusCreated)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("create: Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	rec = e.do(http.MethodPost, "/runners/"+created.Runner.Id.String()+"/rotate-token", nil)
	decode[gen.RunnerWithToken](t, rec, http.StatusOK)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("rotate: Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}
