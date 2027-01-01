// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/common/expfmt"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/config"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/httpserver"
	"github.com/ostendorf-cloud/windkraft/internal/usagereview"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// externalEnv is a server with the computers that report usage switched on.
type externalEnv struct {
	*schedEnv
	// person answers as the signed-in person and reporter checks the tokens of
	// computers.
	person http.Handler
}

func newExternalEnv(t *testing.T, allowed ...string) *externalEnv {
	t.Helper()
	e := newSchedEnv(t)
	svc, err := auth.New(auth.Options{Config: config.Auth{AllowedLogins: allowed}, Origin: origin, DB: e.pool, Now: e.clock.Now})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	logger := slog.New(slog.DiscardHandler)
	api, err := httpserver.NewAPI(e.pool, svc, logger, e.svc, httpserver.WithClock(e.clock.Now))
	if err != nil {
		t.Fatalf("NewAPI: %v", err)
	}
	h, err := httpserver.New(httpserver.Options{
		Logger: logger, Metrics: httpserver.NewMetrics(), Database: e.pool,
		AllowedOrigins: []string{origin}, AllowedHosts: []string{host},
		API: api, Sessions: allowAll{user: e.user}, UsageReporters: svc, Orchestrator: api.Orchestrator(),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	e.h = h
	e.exec(`INSERT INTO provider_accounts (name, family) VALUES ('claude-a', 'anthropic') ON CONFLICT (name) DO NOTHING`)
	return &externalEnv{schedEnv: e, person: h}
}

func (e *externalEnv) computer() gen.UsageReporterCreated {
	e.t.Helper()
	return decode[gen.UsageReporterCreated](e.t, e.do(http.MethodPost, "/usage/reporters",
		map[string]any{"name": "laptop", "account": "claude-a"}), http.StatusCreated)
}

// asToken sends a request with a bearer token and nothing else.
func (e *externalEnv) asToken(tok, method, path string, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequestWithContext(e.t.Context(), method, "/v1"+path, strings.NewReader(body))
	req.Host = host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	} else {
		// A browser with a session sends its origin.
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	e.person.ServeHTTP(rec, req)
	return rec
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// sonnet is one request of 2 input, 104610 read, 280 output and 4733 tokens
// written for 1 hour: 32197 millionths of a dollar.
func sonnet(id string, at time.Time) gen.ExternalUsageRequest {
	return gen.ExternalUsageRequest{
		RequestHash: hash(id), SessionHash: hash("one"), Model: "claude-sonnet-5-6", OccurredAt: at,
		InputTokens: 2, CacheReadTokens: 104610, OutputTokens: 280, CacheWriteLongTokens: 4733,
	}
}

func (e *externalEnv) report(tok string, requests ...gen.ExternalUsageRequest) gen.ExternalUsageReceipt {
	e.t.Helper()
	if requests == nil {
		requests = []gen.ExternalUsageRequest{}
	}
	raw, err := json.Marshal(gen.ExternalUsageSubmission{Requests: requests})
	if err != nil {
		e.t.Fatal(err)
	}
	return decode[gen.ExternalUsageReceipt](e.t, e.asToken(tok, http.MethodPost, "/usage/external-requests", string(raw)), http.StatusOK)
}

func (e *externalEnv) usage(query string) gen.UsageReport {
	e.t.Helper()
	return decode[gen.UsageReport](e.t, e.do(http.MethodGet, "/usage?"+query, nil), http.StatusOK)
}

func TestExternalUsage(t *testing.T) {
	t.Parallel()
	e := newExternalEnv(t, "tester")
	w := e.workflow("flow", "build")
	project := e.project("shop", w.Id)
	runner := e.runnerOf("api", "claude-a", 2, true)
	task := e.doneTask(project.Id)

	now := e.clock.Now().UTC()
	midnight := usagestore.DayStart(now)
	e.endedRunWithCost(runner, task, midnight.Add(time.Minute), 5_000_000)
	// A request of the run, which a person resumes by hand.
	e.exec(`INSERT INTO usage_events (run_id, request_id, model, input_tokens, cache_read_tokens, cache_creation_tokens, output_tokens, occurred_at)
		SELECT id, 'req_of_run', 'm', 1, 1, 1, 1, $1 FROM runs`, midnight.Add(time.Minute))
	e.exec(`INSERT INTO account_budgets (account, monthly_cost_micros) VALUES ('claude-a', 100000000)`)

	before := map[string]gen.UsageReport{}
	groups := []string{"", "project", "account", "model", "task", "step", "provider", "agent_type"}
	// query names a group, or none.
	query := func(group, sessions string) string {
		if group == "" {
			return "sessions=" + sessions
		}
		return "group_by=" + group + "&sessions=" + sessions
	}
	for _, g := range groups {
		before[g] = e.usage(query(g, "runs"))
	}
	budgetsBefore := decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK)
	metricsBefore := e.metrics()
	if !strings.Contains(metricsBefore, "windkraft_run_tokens_total{") {
		t.Fatalf("no metrics of the runs: %s", metricsBefore)
	}
	limitsBefore := e.taskLimits(task)
	// The range of the review holds every request of the batch below.
	input := usagereview.NewInput(e.pool, 0)
	reviewed := func() gen.UsageReviewNumbers {
		n, err := input.Numbers(t.Context(), midnight.AddDate(0, 0, -2), midnight.AddDate(0, 0, 1))
		if err != nil {
			t.Fatalf("Numbers: %v", err)
		}
		// Waits that still go on grow with the real clock.
		n.PersonWait = nil
		return n
	}
	reviewBefore := reviewed()

	first := e.computer()
	sum := sha256.Sum256([]byte(first.Token))
	var matches bool
	if err := e.pool.QueryRow(t.Context(), "SELECT token_hash=$1 FROM usage_reporters WHERE id=$2", sum[:], first.Reporter.Id).Scan(&matches); err != nil || !matches {
		t.Fatalf("reporter hash matches = %v, %v", matches, err)
	}
	if len(first.Token) != 47 || !strings.HasPrefix(first.Token, "wku_") || first.Reporter.LastReportAt != nil {
		t.Fatalf("new computer: %+v", first.Reporter)
	}
	second := e.computer()

	batch := []gen.ExternalUsageRequest{
		sonnet("a", midnight.Add(-time.Minute)),
		sonnet("b", midnight.Add(2*time.Minute)),
		{
			RequestHash: hash("c"), SessionHash: hash("two"), Model: "no-price", OccurredAt: midnight.Add(3 * time.Minute),
			InputTokens: 10, OutputTokens: 20,
		},
		sonnet("req_of_run", midnight.Add(time.Minute)),
		sonnet("too-old", now.AddDate(0, 0, -367)),
		sonnet("ahead", now.Add(25*time.Hour)),
		{RequestHash: hash("huge"), SessionHash: hash("one"), Model: "m", OccurredAt: now, InputTokens: 10_000_001},
	}
	got := e.report(first.Token, batch...)
	if diff := cmp.Diff(gen.ExternalUsageReceipt{Name: "laptop", Account: "claude-a", Added: 3, Known: 1, Refused: 3}, got); diff != "" {
		t.Errorf("first report (-want +got):\n%s", diff)
	}
	for _, tok := range []string{first.Token, second.Token} {
		if got := e.report(tok, batch[:4]...); got.Added != 0 || got.Known != 4 {
			t.Errorf("the batch again: %+v", got)
		}
	}

	t.Run("runs alone are as before", func(t *testing.T) {
		for _, g := range groups {
			after := e.usage(query(g, "runs"))
			if diff := cmp.Diff(before[g], after); diff != "" {
				t.Errorf("group %q (-before +after):\n%s", g, diff)
			}
		}
		if diff := cmp.Diff(budgetsBefore, decode[[]gen.Budget](t, e.do(http.MethodGet, "/budgets", nil), http.StatusOK)); diff != "" {
			t.Errorf("budgets (-before +after):\n%s", diff)
		}
		if diff := cmp.Diff(metricsBefore, e.metrics()); diff != "" {
			t.Errorf("metrics (-before +after):\n%s", diff)
		}
		if diff := cmp.Diff(limitsBefore, e.taskLimits(task)); diff != "" {
			t.Errorf("task limits (-before +after):\n%s", diff)
		}
		if diff := cmp.Diff(reviewBefore, reviewed()); diff != "" {
			t.Errorf("input of the usage review (-before +after):\n%s", diff)
		}
		over, err := usagestore.New(e.pool).OverBudget(t.Context(), now)
		if err != nil || len(over) != 0 {
			t.Errorf("over budget: %v %v", over, err)
		}
		rep, err := usagestore.New(e.pool).Report(t.Context(), midnight.AddDate(0, 0, -2), midnight.AddDate(0, 0, 1), usagestore.GroupNone, usagestore.Filter{})
		if err != nil || rep.Totals.InputTokens != 100 {
			t.Errorf("the zero filter counts runs only: %+v %v", rep.Totals, err)
		}
	})

	t.Run("totals equal the groups", func(t *testing.T) {
		for _, g := range groups {
			for _, sessions := range []string{"all", "external"} {
				rep := e.usage(query(g, sessions))
				var rows, grouped gen.UsageSums
				for _, r := range rep.Rows {
					rows.InputTokens, rows.Requests, rows.Runs = rows.InputTokens+r.InputTokens, rows.Requests+r.Requests, rows.Runs+r.Runs
				}
				for _, r := range rep.Groups {
					grouped.InputTokens, grouped.Requests, grouped.Runs = grouped.InputTokens+r.InputTokens, grouped.Requests+r.Requests, grouped.Runs+r.Runs
				}
				tot := rep.Totals
				if rows.InputTokens != tot.InputTokens || rows.Requests != tot.Requests || rows.Runs != tot.Runs {
					t.Errorf("group %q %s: rows %+v, totals %+v", g, sessions, rows, tot)
				}
				if g != "" && (grouped.InputTokens != tot.InputTokens || grouped.Requests != tot.Requests) {
					t.Errorf("group %q %s: groups %+v, totals %+v", g, sessions, grouped, tot)
				}
			}
		}
		series := decode[gen.UsageSeries](t, e.do(http.MethodGet, fmt.Sprintf("/usage/series?from=%s&to=%s&bucket=1h&group_by=model",
			midnight.Add(-time.Hour).Format(time.RFC3339), midnight.Add(time.Hour).Format(time.RFC3339)), nil), http.StatusOK)
		var input int64
		for _, p := range series.Points {
			input += p.InputTokens
		}
		if input != series.Totals.InputTokens || input != 100+2+2+10 {
			t.Errorf("series: points %d, totals %d", input, series.Totals.InputTokens)
		}
	})

	t.Run("days, keys and cost", func(t *testing.T) {
		all := e.usage("sessions=external")
		if len(all.Rows) != 2 || all.Rows[0].Requests != 1 || all.Rows[1].Requests != 2 {
			t.Fatalf("a session over midnight counts on both days: %+v", all.Rows)
		}
		if all.Totals.CostUsd != 2*0.032197 || all.Totals.CostedRequests != 2 || all.Totals.EstimatedRequests != 2 || all.Totals.Requests != 3 || all.Totals.Runs != 0 {
			t.Errorf("totals: %+v", all.Totals)
		}
		for _, g := range []string{"project", "task", "step"} {
			rep := e.usage("sessions=external&group_by=" + g)
			if len(rep.Groups) != 1 || rep.Groups[0].Key != "@external" || rep.Groups[0].Label != "" {
				t.Errorf("group %s: %+v", g, rep.Groups)
			}
		}
		if rep := e.usage("group_by=account"); len(rep.Groups) != 1 || rep.Groups[0].Key != "claude-a" || rep.Groups[0].Requests != 6 {
			t.Errorf("the account has one key for runs and sessions: %+v", rep.Groups)
		}
		if rep := e.usage("project=" + project.Id.String()); rep.Totals.InputTokens != 100 {
			t.Errorf("a project has no external usage: %+v", rep.Totals)
		}
	})

	t.Run("averages stay those of the runs", func(t *testing.T) {
		all := e.usage("")
		if diff := cmp.Diff(before[""].Averages, all.Averages); diff != "" {
			t.Errorf("averages (-before +after):\n%s", diff)
		}
		if diff := cmp.Diff(before[""].FailedOrRepeated, all.FailedOrRepeated); diff != "" {
			t.Errorf("failed (-before +after):\n%s", diff)
		}
	})

	t.Run("the external report", func(t *testing.T) {
		rep := decode[gen.ExternalUsageReport](t, e.do(http.MethodGet, "/usage/external?account=claude-a", nil), http.StatusOK)
		if len(rep.Rows) != 2 || rep.Rows[0].Model != "claude-sonnet-5-6" || rep.Rows[0].Name != "laptop" || rep.Rows[0].Sessions != 1 ||
			rep.Rows[0].Requests != 2 || rep.Totals.Sessions != 2 || rep.Totals.Requests != 3 {
			t.Errorf("report: %+v", rep)
		}
		if !rep.Rows[0].LastRequestAt.Equal(midnight.Add(2 * time.Minute)) {
			t.Errorf("last request: %v", rep.Rows[0].LastRequestAt)
		}
		if rep := decode[gen.ExternalUsageReport](t, e.do(http.MethodGet, "/usage/external?account=other", nil), http.StatusOK); len(rep.Rows) != 0 || rep.Totals.Sessions != 0 {
			t.Errorf("another account: %+v", rep)
		}
		expectProblem(t, e.do(http.MethodGet, "/usage/external?from=2024-01-01&to=2026-01-01", nil), http.StatusBadRequest, gen.ValidationFailed)
	})

	t.Run("revoking keeps the numbers", func(t *testing.T) {
		list := decode[gen.UsageReporterList](t, e.do(http.MethodGet, "/usage/reporters", nil), http.StatusOK)
		if len(list.Items) != 2 || list.Items[1].LastReportAt == nil {
			t.Fatalf("list: %+v", list.Items)
		}
		path := "/usage/reporters/" + first.Reporter.Id.String()
		if rec := e.do(http.MethodDelete, path, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("revoke: %d %s", rec.Code, rec.Body)
		}
		expectProblem(t, e.do(http.MethodDelete, path, nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodDelete, "/usage/reporters/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.asToken(first.Token, http.MethodPost, "/usage/external-requests", `{"requests":[]}`), http.StatusUnauthorized, gen.Unauthenticated)
		if got := e.usage("sessions=external").Totals.Requests; got != 3 {
			t.Errorf("requests after revoking: %d", got)
		}
		if list := decode[gen.UsageReporterList](t, e.do(http.MethodGet, "/usage/reporters", nil), http.StatusOK); len(list.Items) != 1 {
			t.Errorf("list after revoking: %+v", list.Items)
		}
	})
}

// metrics is what a scrape reads of the usage.
func (e *externalEnv) metrics() string {
	e.t.Helper()
	raw, err := testutil.CollectAndFormat(usagestore.NewCollector(e.pool, slog.New(slog.DiscardHandler)), expfmt.TypeTextPlain,
		"windkraft_run_tokens_total", "windkraft_run_cost_usd_total", "windkraft_run_seconds_total", "windkraft_runs_total",
		"windkraft_runs_live", "windkraft_account_budget_spent_usd", "windkraft_account_budget_spent_today_usd",
		"windkraft_tasks_limit_reached", "windkraft_usage_metrics_scrape_error")
	if err != nil {
		e.t.Fatalf("collect the metrics: %v", err)
	}
	return string(raw)
}

// taskLimits is what counts against the limits of a task.
func (e *externalEnv) taskLimits(id uuid.UUID) usagestore.LimitState {
	e.t.Helper()
	st, err := usagestore.New(e.pool).TaskLimitState(e.t.Context(), id, usagestore.Limits{})
	if err != nil {
		e.t.Fatalf("TaskLimitState: %v", err)
	}
	if st.Used.Runs == 0 {
		e.t.Fatal("the task has no run")
	}
	return st
}

// A count above the cap of external requests is refused, so that no report can
// make the sums of the usage overflow.
func TestExternalUsageCap(t *testing.T) {
	t.Parallel()
	e := newExternalEnv(t, "tester")
	tok := e.computer().Token
	now := e.clock.Now().UTC()
	const top = 10_000_000
	request := func(id string, set func(*gen.ExternalUsageRequest, int64), n int64) gen.ExternalUsageRequest {
		r := gen.ExternalUsageRequest{RequestHash: hash(id), SessionHash: hash("one"), Model: "claude-sonnet-5-6", OccurredAt: now}
		set(&r, n)
		return r
	}
	for name, set := range map[string]func(*gen.ExternalUsageRequest, int64){
		"input":       func(r *gen.ExternalUsageRequest, n int64) { r.InputTokens = n },
		"output":      func(r *gen.ExternalUsageRequest, n int64) { r.OutputTokens = n },
		"cache read":  func(r *gen.ExternalUsageRequest, n int64) { r.CacheReadTokens = n },
		"short write": func(r *gen.ExternalUsageRequest, n int64) { r.CacheWriteShortTokens = n },
		"long write":  func(r *gen.ExternalUsageRequest, n int64) { r.CacheWriteLongTokens = n },
	} {
		got := e.report(tok, request(name+" at", set, top), request(name+" above", set, top+1))
		if got.Added != 1 || got.Refused != 1 {
			t.Errorf("%s: %+v, want the one at the cap added and the one above refused", name, got)
		}
	}
}

// ofModels is one request of each of the models from to until-1, with an ID of
// its own for each prefix.
func ofModels(prefix string, from, until int, at time.Time) []gen.ExternalUsageRequest {
	var out []gen.ExternalUsageRequest
	for i := from; i < until; i++ {
		r := sonnet(fmt.Sprintf("%s-%d", prefix, i), at)
		r.Model = fmt.Sprintf("model-%02d", i)
		out = append(out, r)
	}
	return out
}

// A computer reports a limited number of models, so that no report of the usage
// gets too large to read.
func TestExternalUsageModelLimit(t *testing.T) {
	t.Parallel()
	e := newExternalEnv(t, "tester")
	tok := e.computer().Token
	now := e.clock.Now().UTC()
	check := func(step string, got gen.ExternalUsageReceipt, added, known, refused int64) {
		t.Helper()
		if got.Added != added || got.Known != known || got.Refused != refused {
			t.Errorf("%s: %+v, want %d added, %d known and %d refused", step, got, added, known, refused)
		}
	}
	check("below the limit", e.report(tok, ofModels("first", 0, 49, now)...), 49, 0, 0)
	check("the last one and one above", e.report(tok, ofModels("second", 49, 51, now)...), 1, 0, 1)
	check("one above", e.report(tok, ofModels("third", 50, 51, now)...), 0, 0, 1)
	check("known models after it", e.report(tok, append(ofModels("fourth", 0, 1, now), ofModels("fourth", 49, 50, now)...)...), 2, 0, 0)
	check("a stored request again", e.report(tok, ofModels("first", 0, 1, now)...), 0, 1, 0)
	// Another computer has a limit of its own.
	check("another computer", e.report(e.computer().Token, ofModels("other", 50, 51, now)...), 1, 0, 0)
}

// Two reports of one computer at the same time do not pass the limit together.
func TestExternalUsageModelLimitAtOnce(t *testing.T) {
	t.Parallel()
	e := newExternalEnv(t, "tester")
	created := e.computer()
	now := e.clock.Now().UTC()

	// Holding the row of the computer makes both reports run into each other.
	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM usage_reporters WHERE id = $1 FOR UPDATE`, created.Reporter.Id); err != nil {
		t.Fatal(err)
	}
	answers := make(chan *httptest.ResponseRecorder, 2)
	for i := range 2 {
		raw, err := json.Marshal(gen.ExternalUsageSubmission{Requests: ofModels(fmt.Sprint(i), i*30, (i+1)*30, now)})
		if err != nil {
			t.Fatal(err)
		}
		go func() { answers <- e.asToken(created.Token, http.MethodPost, "/usage/external-requests", string(raw)) }()
	}
	dbtest.WaitForLocks(t, e.pool, tx, 30*time.Second, 2, true)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	var added, refused int64
	for range 2 {
		got := decode[gen.ExternalUsageReceipt](t, <-answers, http.StatusOK)
		added, refused = added+got.Added, refused+got.Refused
	}
	if added != 50 || refused != 10 {
		t.Errorf("added %d and refused %d, want 50 and 10", added, refused)
	}
}

// The token of a computer adds usage and nothing else, and nothing else adds
// usage.
func TestExternalUsageAccess(t *testing.T) {
	t.Parallel()
	e := newExternalEnv(t, "tester")
	tok := e.computer().Token

	spec, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec: %v", err)
	}
	param := regexp.MustCompile(`\{[^}]+\}`)
	var opened []string
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			if op.Security != nil && slices.ContainsFunc(*op.Security, func(r openapi3.SecurityRequirement) bool { _, ok := r["usage_reporter"]; return ok }) {
				opened = append(opened, method+" "+path)
				continue
			}
			// The routes without a sign-in ignore every token, the websocket of a
			// runner and the webhooks check their own.
			if op.OperationID == "connectRunner" || op.OperationID == "watchEvents" || op.OperationID == "watchRunTerminal" ||
				strings.HasPrefix(path, "/hooks/") || (op.Security != nil && len(*op.Security) == 0) || path == "/host-enrollments" {
				continue
			}
			rec := e.asToken(tok, method, param.ReplaceAllString(path, uuid.NewString()), "")
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s with the token of a computer = %d, want 403", method, path, rec.Code)
			}
		}
	}
	if diff := cmp.Diff([]string{"POST /usage/external-requests"}, opened); diff != "" {
		t.Errorf("routes the contract opens to the token (-want +got):\n%s", diff)
	}

	body := `{"requests":[]}`
	for name, other := range map[string]string{
		"a session": "", "a personal token": "wkp_" + strings.Repeat("a", 43), "a run": "wkt_" + strings.Repeat("a", 43),
		"the orchestrator": "wko_" + strings.Repeat("a", 43), "an unknown computer": "wku_" + strings.Repeat("a", 43), "a short value": "wku_a",
		"invalid character": "wku_" + strings.Repeat("a", 42) + "!",
	} {
		rec := e.asToken(other, http.MethodPost, "/usage/external-requests", body)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s on the report route = %d, want 401", name, rec.Code)
		}
	}

	expectField(t, expectProblem(t, e.do(http.MethodPost, "/usage/reporters", map[string]any{"name": "x", "account": "nobody"}),
		http.StatusBadRequest, gen.ValidationFailed), "account", gen.UnknownProviderAccount)
	for _, bad := range []string{
		`{"requests":[{"model":"m"}]}`,
		`{"requests":[],"account":"other"}`,
		fmt.Sprintf(`{"requests":[{"request_hash":%q,"session_hash":%q,"model":"m","occurred_at":"2026-12-25T00:00:00Z","input_tokens":1,"output_tokens":1,"cache_read_tokens":1,"cache_write_short_tokens":0,"cache_write_long_tokens":0,"prompt":"hello"}]}`, hash("a"), hash("b")),
	} {
		expectProblem(t, e.asToken(tok, http.MethodPost, "/usage/external-requests", bad), http.StatusBadRequest, gen.ValidationFailed)
	}

	// An owner who may no longer sign in.
	gone := newExternalEnv(t, "someone-else")
	tok = gone.computer().Token
	expectProblem(t, gone.asToken(tok, http.MethodPost, "/usage/external-requests", body), http.StatusUnauthorized, gen.Unauthenticated)
}
