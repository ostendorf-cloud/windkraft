// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/provideraccounts"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// namingRows counts the rows of every place that holds the name of an account.
const namingRows = `SELECT
	(SELECT count(*) FROM provider_accounts WHERE name = $1) +
	(SELECT count(*) FROM runs WHERE account = $1) +
	(SELECT count(*) FROM sessions WHERE account = $1) +
	(SELECT count(*) FROM limit_pauses WHERE account = $1) +
	(SELECT count(*) FROM account_budgets WHERE account = $1) +
	(SELECT count(*) FROM usage_reporters WHERE account = $1) +
	(SELECT count(*) FROM runner_capacities WHERE account = $1) +
	(SELECT count(*) FROM workflows WHERE run_settings::text LIKE '%"account": "' || $1 || '"%') +
	(SELECT count(*) FROM settings WHERE default_run ->> 'account' = $1) +
	(SELECT count(*) FROM settings, jsonb_array_elements(opinion_runs) c WHERE c ->> 'account' = $1) +
	(SELECT count(*) FROM opinion_jobs WHERE choice ->> 'account' = $1) +
	(SELECT count(*) FROM orchestrator WHERE sort_run ->> 'account' = $1) +
	(SELECT count(*) FROM orchestrator WHERE decide_run ->> 'account' = $1)`

func (e *env) countRows(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(e.t.Context(), sql, args...).Scan(&n); err != nil {
		e.t.Fatalf("count: %v", err)
	}
	return n
}

func (e *env) text(sql string, args ...any) string {
	e.t.Helper()
	var s string
	if err := e.pool.QueryRow(e.t.Context(), sql, args...).Scan(&s); err != nil {
		e.t.Fatalf("query: %v", err)
	}
	return s
}

func (e *env) patchAccount(name string, body map[string]any) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodPatch, "/provider-accounts/"+name, body)
}

// newAccount adds a Claude account with a subscription.
func (e *env) newAccount(name string) {
	e.t.Helper()
	decode[gen.ProviderAccount](e.t, e.do(http.MethodPost, "/provider-accounts", map[string]any{
		"name": name, "family": "anthropic", "billing": "subscription", "reserve_percent": 10, "public_projects": true,
	}), http.StatusCreated)
}

func accountSettings(account string) map[string]any {
	choice := map[string]any{"provider": "claude", "account": account}
	return map[string]any{
		"independent_family": false, "suggestion_projects": map[string]any{"tool": nil, "prompt": nil, "skill": nil},
		"default_run": choice,
	}
}

// orchestratorRuns are the two run choices of the orchestrator, each with a model.
func orchestratorRuns(small, strong string) map[string]any {
	return map[string]any{
		"sort_run":   map[string]any{"provider": "claude", "account": small, "model": "haiku"},
		"decide_run": map[string]any{"provider": "claude", "account": strong, "model": "opus"},
	}
}

// expectRuns checks the account and the model of both choices of the orchestrator.
func (e *env) expectRuns(small, strong string) {
	e.t.Helper()
	o := decode[gen.Orchestrator](e.t, e.do(http.MethodGet, "/orchestrator", nil), http.StatusOK)
	want := []*gen.RunChoice{
		{Provider: "claude", Account: &small, Model: new("haiku")},
		{Provider: "claude", Account: &strong, Model: new("opus")},
	}
	if diff := cmp.Diff(want, []*gen.RunChoice{o.SortRun, o.DecideRun}); diff != "" {
		e.t.Errorf("the runs of the orchestrator differ (-want +got):\n%s", diff)
	}
}

func flowOf(name, first, second string) map[string]any {
	return map[string]any{"name": name, "steps": []map[string]any{choiceStep("build",
		map[string]any{"provider": "claude", "account": first},
		map[string]any{"provider": "claude", "account": second},
		map[string]any{"provider": "claude", "account": first, "model": "opus"},
	)}}
}

func TestRenameAccountTakesEverythingAlong(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := e.runnerOf("r1", "claude", 2, true)
	e.newAccount("other")
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", flowOf("flow", "claude", "other")), http.StatusCreated)
	untouched := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", flowOf("second flow", "other", "other")), http.StatusCreated)
	project := e.project("shop", w.Id)
	_, start := e.running(project.Id)
	e.finishRun(start.RunID, okResult("done"))
	e.exec("UPDATE runs SET usage_input_tokens = 700, usage_cost_micros = 5000000, ended_at = $1", e.clock.Now())
	decode[gen.Settings](t, e.do(http.MethodPut, "/settings", accountSettings("claude")), http.StatusOK)
	decode[[]gen.Budget](t, e.do(http.MethodPut, "/budgets", []map[string]any{
		{"account": "claude", "monthly_usd": 9, "daily_usd": 1},
		{"account": "other", "monthly_usd": 7},
	}), http.StatusOK)
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", orchestratorRuns("claude", "claude")), http.StatusOK)
	e.limit("claude", "five_hour", 40)
	e.exec("INSERT INTO usage_reporters (user_id, name, account, token_hash) VALUES ($1, 'laptop', 'claude', sha256('t'::bytea))", e.user.ID)
	e.exec("INSERT INTO limit_pauses (account, agent_type, paused_until) VALUES ('claude', 'claude', $1), ('ultra', 'claude', $1)",
		e.clock.Now().Add(time.Hour))
	e.exec("UPDATE runner_capacities SET sign_in_state = 'signed_in' WHERE runner_id = $1", runner)
	before, otherBefore := e.account("claude"), e.account("other")
	if before.BlockedBy == nil || before.PausedUntil == nil || before.Usage.TodayTokens != 700 {
		t.Fatalf("the account before the rename = %+v", before)
	}
	held := e.countRows(namingRows, "claude")
	stream := e.bus.Subscribe(t.Context())

	got := decode[gen.ProviderAccount](t, e.patchAccount("claude", map[string]any{"name": "ultra"}), http.StatusOK)

	want := before
	want.Name = "ultra"
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("the answer differs (-want +got):\n%s", diff)
	}
	if ev := recv(t, stream, "an event"); ev.Kind != events.KindResync {
		t.Errorf("event = %s", ev.Kind)
	}
	if n := e.countRows(namingRows, "claude"); n != 0 {
		t.Errorf("%d places still hold the old name", n)
	}
	if n := e.countRows(namingRows, "ultra"); n != held {
		t.Errorf("%d places hold the new name, want %d", n, held)
	}
	if diff := cmp.Diff(otherBefore, e.account("other")); diff != "" {
		t.Errorf("the other account changed (-want +got):\n%s", diff)
	}
	e.expectRuns("ultra", "ultra")
	after := decode[gen.Workflow](t, e.do(http.MethodGet, "/workflows/"+w.Id.String(), nil), http.StatusOK)
	agent := after.Steps[0].Agent
	fallbacks := *agent.Fallbacks
	if after.Version != w.Version+1 || *agent.Run.Account != "ultra" || *fallbacks[0].Account != "other" || *fallbacks[1].Account != "ultra" {
		t.Errorf("workflow = version %d, run %s, fallbacks %s, %s", after.Version, *agent.Run.Account, *fallbacks[0].Account, *fallbacks[1].Account)
	}
	if v := decode[gen.Workflow](t, e.do(http.MethodGet, "/workflows/"+untouched.Id.String(), nil), http.StatusOK).Version; v != untouched.Version {
		t.Errorf("a workflow without the account got version %d", v)
	}
	expectProblem(t, e.patchAccount("claude", map[string]any{"reserve_percent": 5}), http.StatusNotFound, gen.NotFound)
}

func TestRenameAccountKeepsAnotherAccountOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newAccount("claude")
	e.newAccount("other")
	decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", orchestratorRuns("claude", "other")), http.StatusOK)

	decode[gen.ProviderAccount](t, e.patchAccount("claude", map[string]any{"name": "ultra"}), http.StatusOK)

	e.expectRuns("ultra", "other")
}

// An action of the orchestrator holds its row and then takes the lock of the
// accounts, so a rename does not wait for the row.
func TestRenameAccountDoesNotWaitForTheOrchestrator(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, chosen string
		status       int
	}{
		{"a choice names the account", "claude", http.StatusConflict},
		{"no choice names the account", "other", http.StatusOK},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.newAccount("claude")
			e.newAccount("other")
			decode[gen.Orchestrator](t, e.do(http.MethodPatch, "/orchestrator", orchestratorRuns(c.chosen, "other")), http.StatusOK)
			e.exec("INSERT INTO account_budgets (account, monthly_cost_micros) VALUES ('claude', 1)")
			held := e.countRows(namingRows, "claude")

			rec := e.whileTheOrchestratorIsHeld(func() *httptest.ResponseRecorder {
				return e.patchAccount("claude", map[string]any{"name": "ultra"})
			})

			if c.status == http.StatusOK {
				decode[gen.ProviderAccount](t, rec, http.StatusOK)
				e.expectRuns("other", "other")
				return
			}
			expectProblem(t, rec, http.StatusConflict, gen.Conflict)
			if n := e.countRows(namingRows, "claude"); n != held {
				t.Errorf("%d places hold the old name, want %d", n, held)
			}
			e.expectRuns("claude", "other")
			decode[gen.ProviderAccount](t, e.patchAccount("claude", map[string]any{"name": "ultra"}), http.StatusOK)
			e.expectRuns("ultra", "other")
		})
	}
}

// whileTheOrchestratorIsHeld sends a request while a transaction holds the row of
// the orchestrator, as an action does, and fails when the request waits for it.
func (e *env) whileTheOrchestratorIsHeld(request func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	e.t.Helper()
	answer := make(chan *httptest.ResponseRecorder, 1)
	var rec *httptest.ResponseRecorder
	err := db.InTx(context.Background(), e.pool, func(q *sqlcgen.Queries) error {
		if _, err := q.GetOrchestratorForShare(e.t.Context()); err != nil {
			return err
		}
		go func() { answer <- request() }()
		select {
		case rec = <-answer:
			return nil
		case <-time.After(10 * time.Second):
			return errors.New("the request waits for the row of the orchestrator")
		}
	})
	if err != nil {
		e.t.Fatalf("transaction: %v", err)
	}
	return rec
}

func TestRenameAccountRefused(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	e.newAccount("claude")
	e.newAccount("taken")
	e.exec("INSERT INTO account_budgets (account, monthly_cost_micros) VALUES ('gone', 1)")
	for _, c := range []struct {
		name string
		code gen.FieldErrorCode
	}{{"taken", gen.NotUnique}, {"gone", gen.NameInHistory}, {"Not Valid", gen.InvalidFormat}} {
		p := expectProblem(t, e.patchAccount("claude", map[string]any{"name": c.name, "reserve_percent": 50}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "name", c.code)
	}
	if got := e.account("claude").ReservePercent; got != 10 {
		t.Errorf("a refused rename changed the reserve to %d", got)
	}
	expectProblem(t, e.patchAccount("nobody", map[string]any{"name": "new"}), http.StatusNotFound, gen.NotFound)
	// The same name is no rename, and the way back is free.
	decode[gen.ProviderAccount](t, e.patchAccount("claude", map[string]any{"name": "claude"}), http.StatusOK)
	got := decode[gen.ProviderAccount](t, e.patchAccount("claude", map[string]any{"name": "ultra", "reserve_percent": 30}), http.StatusOK)
	if got.Name != "ultra" || got.ReservePercent != 30 {
		t.Errorf("account = %+v", got)
	}
	decode[gen.ProviderAccount](t, e.patchAccount("ultra", map[string]any{"name": "claude"}), http.StatusOK)
}

// A name that only an old run still uses is not given to another account.
func TestRenameAccountRefusesANameOfOldRuns(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	_, start := e.running(project.Id)
	e.finishRun(start.RunID, okResult("done"))
	// The account is removed, and only its run is left with the name.
	e.exec("UPDATE runner_capacities SET account = NULL")
	e.exec("UPDATE sessions SET account = ''")
	e.exec("DELETE FROM provider_accounts WHERE name = 'personal'")
	e.newAccount("claude")
	p := expectProblem(t, e.patchAccount("claude", map[string]any{"name": "personal"}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "name", gen.NameInHistory)
}

// A rename that committed is announced, also when the answer cannot be read,
// for example because the client went away.
func TestRenameAccountIsAnnouncedWhenTheAnswerFails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.newAccount("claude")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The clock is read first when the answer is read: the client is gone from then on.
	h := provideraccounts.NewHandlers(e.pool, e.bus, func() time.Time {
		cancel()
		return time.Now()
	})
	stream := e.bus.Subscribe(t.Context())
	name := "ultra"
	_, err := h.UpdateProviderAccount(ctx, gen.UpdateProviderAccountRequestObject{Name: "claude", Body: &gen.ProviderAccountPatch{Name: &name}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("UpdateProviderAccount = %v, want the answer to fail", err)
	}
	if n := e.countRows("SELECT count(*) FROM provider_accounts WHERE name = 'ultra'"); n != 1 {
		t.Fatal("the rename is not stored")
	}
	if ev := recv(t, stream, "an event"); ev.Kind != events.KindResync {
		t.Errorf("event = %s", ev.Kind)
	}
}

func TestRenameAccountWhileItRuns(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	decode[gen.ProviderAccount](t, e.patchAccount("personal", map[string]any{"name": "ultra"}), http.StatusOK)

	until := e.clock.Now().Add(time.Hour)
	if err := e.run(engine.RunFinished{UsageLimit: true, UsageLimitUntil: &until}, start.RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	if got := e.text("SELECT account FROM limit_pauses"); got != "ultra" {
		t.Errorf("the pause names %s", got)
	}
	e.clock.Advance(2 * time.Hour)
	e.tick()
	next := e.hub.lastStart(t)
	if next.TaskID != task.Id || next.Account != "ultra" || next.SessionID != start.SessionID {
		t.Errorf("the next run = task %s, account %s, session %s, want session %s", next.TaskID, next.Account, next.SessionID, start.SessionID)
	}
	e.finishRun(next.RunID, okResult("done"))
	if n := e.countRows("SELECT count(*) FROM runs WHERE account = 'ultra'"); n != 2 {
		t.Errorf("%d runs count under the new name", n)
	}
}

func TestRenameAccountKeepsTheLoginOnTheHost(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	runner := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", map[string]any{
		"name": "r1", "enabled": true, "read_access": true, "capacity": []map[string]any{},
	}), http.StatusCreated).Runner.Id
	long := strings.Repeat("a", 60)
	attach := func(name string) {
		t.Helper()
		decode[gen.ProviderAccountRunner](t, e.do(http.MethodPut, "/provider-accounts/"+name+"/runners/"+runner.String(), nil), http.StatusOK)
	}
	login := func(name string) string {
		t.Helper()
		return e.text("SELECT login FROM runner_capacities WHERE account = $1", name)
	}
	e.newAccount("first")
	e.newAccount(long)
	attach("first")
	attach(long)
	decode[gen.ProviderAccount](t, e.patchAccount(long, map[string]any{"name": "renamed"}), http.StatusOK)
	if got := login("renamed"); got != long {
		t.Errorf("login of the renamed account = %s", got)
	}
	if cmd := e.account("renamed").Runners[0].SignInCommand; cmd == nil || !strings.Contains(*cmd, long) {
		t.Errorf("sign-in command = %v", cmd)
	}
	// Off the runner, the renamed account still holds its directory: the freed name gets another one.
	if rec := e.do(http.MethodDelete, "/provider-accounts/renamed/runners/"+runner.String(), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("detach = %d %s", rec.Code, rec.Body.String())
	}
	e.newAccount(long)
	want := strings.Repeat("a", 58) + "-2"
	attach(long)
	if got := login(long); got != want {
		t.Errorf("login of the new account = %s, want %s", got, want)
	}
}

// waiting polls until a transaction waits for an advisory lock of this database.
// It returns an error: a test that stops inside a transaction would never end it.
func (e *env) waiting() error {
	deadline := time.After(10 * time.Second)
	for {
		var n int
		if err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		select {
		case <-deadline:
			return errors.New("nothing waits for the lock")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// behind sends a request while a transaction holds a lock, and returns the answer
// that comes after the transaction did its work and committed.
func (e *env) behind(lock func(*sqlcgen.Queries) error, request func() *httptest.ResponseRecorder, work string) *httptest.ResponseRecorder {
	e.t.Helper()
	answer := make(chan *httptest.ResponseRecorder, 1)
	err := db.InTx(context.Background(), e.pool, func(q *sqlcgen.Queries) error {
		if err := lock(q); err != nil {
			return err
		}
		go func() { answer <- request() }()
		if err := e.waiting(); err != nil {
			return err
		}
		if work != "" {
			return q.RenameProviderAccount(e.t.Context(), sqlcgen.RenameProviderAccountParams{OldName: "claude", NewName: work})
		}
		return nil
	})
	if err != nil {
		e.t.Fatalf("transaction: %v", err)
	}
	return recv(e.t, answer, "the answer")
}

func TestRenameAccountAndTheScheduler(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	tick := func(q *sqlcgen.Queries) error { return engine.LockTick(t.Context(), q) }
	rec := e.behind(tick, func() *httptest.ResponseRecorder {
		return e.patchAccount("personal", map[string]any{"name": "ultra"})
	}, "")
	decode[gen.ProviderAccount](t, rec, http.StatusOK)

	e.started(project.Id)
	if err := db.InTx(t.Context(), e.pool, func(q *sqlcgen.Queries) error {
		if err := tick(q); err != nil {
			return err
		}
		return e.svc.Tick(t.Context())
	}); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if n := len(e.hub.starts); n != 0 {
		t.Errorf("a tick during a rename started %d runs", n)
	}
}

func TestSavesWaitForARename(t *testing.T) {
	t.Parallel()
	accounts := func(q *sqlcgen.Queries) error { return q.LockProviderAccounts(context.Background()) }
	for _, c := range []struct {
		name, method, path, field string
		body                      any
		code                      gen.FieldErrorCode
	}{
		{"workflow", http.MethodPost, "/workflows", "steps[0].agent.run.account", flowOf("flow", "claude", "claude"), gen.UnknownProviderAccount},
		{"settings", http.MethodPut, "/settings", "default_run.account", accountSettings("claude"), gen.UnknownProviderAccount},
		{
			"small model of the orchestrator", http.MethodPatch, "/orchestrator", "sort_run.account",
			map[string]any{"sort_run": map[string]any{"provider": "claude", "account": "claude"}},
			gen.UnknownProviderAccount,
		},
		{
			"strong model of the orchestrator", http.MethodPatch, "/orchestrator", "decide_run.account",
			map[string]any{"decide_run": map[string]any{"provider": "claude", "account": "claude"}},
			gen.UnknownProviderAccount,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.newAccount("claude")
			rec := e.behind(accounts, func() *httptest.ResponseRecorder { return e.do(c.method, c.path, c.body) }, "ultra")
			expectField(t, expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed), c.field, c.code)
		})
	}
	t.Run("copy", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.newAccount("claude")
		source := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", flowOf("flow", "claude", "claude")), http.StatusCreated)
		rename := func(q *sqlcgen.Queries) error {
			if err := accounts(q); err != nil {
				return err
			}
			if err := q.RenameProviderAccount(context.Background(), sqlcgen.RenameProviderAccountParams{OldName: "claude", NewName: "ultra"}); err != nil {
				return err
			}
			return workflow.RenameAccount(context.Background(), q, "claude", "ultra")
		}
		rec := e.behind(rename, func() *httptest.ResponseRecorder {
			return e.do(http.MethodPost, "/workflows/"+source.Id.String()+"/copy", nil)
		}, "")
		copied := decode[gen.Workflow](t, rec, http.StatusCreated)
		if got := *copied.Steps[0].Agent.Run.Account; got != "ultra" {
			t.Errorf("the copy names %s", got)
		}
	})
	t.Run("budgets", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		rec := e.behind(accounts, func() *httptest.ResponseRecorder {
			return e.do(http.MethodPut, "/budgets", []map[string]any{{"account": "claude", "monthly_usd": 1}})
		}, "")
		decode[[]gen.Budget](t, rec, http.StatusOK)
	})
}
