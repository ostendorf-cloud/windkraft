// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/push"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
)

// reviewEnv is a server with a runner and one ended run of a task with usage.
type reviewEnv struct {
	*schedEnv
	project gen.Project
	runner  uuid.UUID
}

const reviewMarker = "MARKER-only-in-the-description"

func newReviewEnv(t *testing.T) *reviewEnv {
	t.Helper()
	e := &reviewEnv{schedEnv: newSchedEnv(t)}
	e.project = e.schedEnv.project("shop", e.workflow("flow", "build").Id)
	e.runner = e.runnerOf("r1", "personal", 1, true)
	return e
}

// work runs one task to its end and gives the run a usage.
func (e *reviewEnv) work() gen.Task {
	e.t.Helper()
	task := decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": e.project.Id, "title": "Add >> > invoices", "description": reviewMarker,
	}), http.StatusCreated)
	e.tick()
	start := e.hub.lastStart(e.t)
	e.finishRun(start.RunID, `{"outcome":"ok","comment":"`+reviewMarker+`"}`)
	e.exec(`UPDATE runs SET usage_requests = 2, usage_costed_requests = 1, usage_input_tokens = 100, usage_output_tokens = 20,
		usage_cache_read_tokens = 3, usage_cache_creation_tokens = 4, usage_cost_micros = 500000 WHERE id = $1`, start.RunID)
	return task
}

func (e *reviewEnv) request() gen.UsageReview {
	e.t.Helper()
	return decode[gen.UsageReview](e.t, e.do(http.MethodPost, "/usage/reviews", map[string]any{}), http.StatusCreated)
}

func (e *reviewEnv) reviews() []gen.UsageReview {
	e.t.Helper()
	return decode[gen.UsageReviewList](e.t, e.do(http.MethodGet, "/usage/reviews", nil), http.StatusOK).Items
}

func (e *reviewEnv) review(id uuid.UUID) gen.UsageReview {
	e.t.Helper()
	return decode[gen.UsageReview](e.t, e.do(http.MethodGet, "/usage/reviews/"+id.String(), nil), http.StatusOK)
}

// startsOfReviews are the start frames of reviews the hub got.
func (e *reviewEnv) startsOfReviews() []engine.RunStart {
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	var out []engine.RunStart
	for _, s := range e.hub.starts {
		if s.UsageReviewID != uuid.Nil {
			out = append(out, s)
		}
	}
	return out
}

// next ticks and returns the run of the review that started.
func (e *reviewEnv) next() engine.RunStart {
	e.t.Helper()
	before := len(e.startsOfReviews())
	e.tick()
	got := e.startsOfReviews()
	if len(got) != before+1 {
		e.t.Fatalf("%d runs of a review started, want 1: %+v", len(got)-before, e.reviews())
	}
	return got[len(got)-1]
}

func report(refs ...[]string) string {
	findings := []any{}
	for _, r := range refs {
		findings = append(findings, map[string]any{
			"refs": r, "title": "Waste " + r[0], "cause": "A cause.",
			"proposal": map[string]any{"kind": "skill_rule", "title": "Rule for " + r[0], "text": "Do less."},
		})
	}
	raw, _ := json.Marshal(map[string]any{"outcome": "report", "comment": "Two wastes.", "findings": findings})
	return string(raw)
}

func TestUsageReviewFromTheRequestToATask(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	worked := e.work()

	asked := e.request()
	if asked.State != gen.ReviewWaiting || asked.RequestedBy == nil || *asked.RequestedBy != "tester" || asked.ScheduledFor != nil ||
		asked.To.Sub(asked.From) != 7*24*time.Hour {
		t.Fatalf("asked = %+v", asked)
	}
	expectProblem(t, e.do(http.MethodPost, "/usage/reviews", map[string]any{}), http.StatusConflict, gen.Conflict)

	start := e.next()
	if start.TaskID != uuid.Nil || start.RepositoryURL != "" || start.ReadToken != "" || start.TimeoutSeconds != 900 || start.StepKey != "usage_review" {
		t.Fatalf("start = %+v", start)
	}
	if strings.Contains(start.Brief, reviewMarker) {
		t.Error("the brief holds a comment or a description")
	}
	if !strings.Contains(start.Brief, "step:build") || strings.Count(start.Brief, "\n>>>") != 1 || !strings.Contains(start.Brief, "Add >> > invoices") {
		t.Errorf("the numbers are not fenced: %s", start.Brief)
	}

	number := "task:" + jsonNumber(worked.Number)
	e.finishRun(start.RunID, report([]string{number}, []string{"step:build", "totals"}))
	got := e.review(asked.Id)
	if got.State != gen.ReviewDone || len(got.Findings) != 2 || got.Numbers == nil || got.SessionId == nil || got.FailureDetail != nil {
		t.Fatalf("review = %+v", got)
	}
	totals := got.Numbers.Totals
	if *totals.Runs != 1 || *totals.TotalTokens != 127 || *totals.CostUsd != 0.5 || *got.Findings[0].Refs[0].TotalTokens != 127 {
		t.Errorf("totals = %+v", totals)
	}
	usage := decode[gen.UsageReport](t, e.do(http.MethodGet, "/usage", nil), http.StatusOK)
	// The page Usage counts the run of the review too by now.
	if usage.Totals.Runs != *totals.Runs+1 {
		t.Errorf("the usage report has %d runs", usage.Totals.Runs)
	}
	if got.Usage.Runs != 1 || got.Usage.RunsWithoutUsage != 1 {
		t.Errorf("own usage = %+v", got.Usage)
	}
	session := decode[gen.Session](t, e.do(http.MethodGet, "/sessions/"+got.SessionId.String(), nil), http.StatusOK)
	if session.UsageReviewId == nil || *session.UsageReviewId != asked.Id || session.TaskId != nil || !session.Ended || session.StepName != "Usage review" {
		t.Errorf("session = %+v", session)
	}
	var notified int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM notifications WHERE kind = 'usage_review'").Scan(&notified); err != nil || notified != 1 {
		t.Errorf("notifications = %d, %v", notified, err)
	}

	// Two requests at once make one task.
	path := "/usage/reviews/" + asked.Id.String() + "/findings/1/task"
	var before int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM tasks").Scan(&before); err != nil {
		t.Fatal(err)
	}
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			codes[i] = e.do(http.MethodPost, path, map[string]any{"project_id": e.project.Id, "state": "backlog"}).Code
		})
	}
	wg.Wait()
	if codes[0]+codes[1] != http.StatusCreated+http.StatusConflict {
		t.Fatalf("codes = %v", codes)
	}
	var after int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM tasks").Scan(&after); err != nil || after != before+1 {
		t.Fatalf("tasks went from %d to %d, %v", before, after, err)
	}
	made := e.review(asked.Id).Findings[0].Task
	if made == nil {
		t.Fatal("the finding does not name its task")
	}
	task := e.getTask(made.Id)
	if task.State != gen.TaskStateBacklog || task.Title != got.Findings[0].Proposal.Title ||
		!strings.Contains(task.Description, "127 tokens") || !strings.Contains(task.Description, "## Proposal\n\nDo less.") {
		t.Errorf("task = %+v", task)
	}
	expectProblem(t, e.do(http.MethodPost, "/usage/reviews/"+asked.Id.String()+"/findings/3/task", map[string]any{"project_id": e.project.Id}), http.StatusNotFound, gen.NotFound)
}

func jsonNumber[T int | int64](n T) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func TestUsageReviewRefusesARange(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	to := time.Now().UTC().Truncate(time.Second)
	expectField(t, expectProblem(t, e.do(http.MethodPost, "/usage/reviews", map[string]any{"from": to.AddDate(0, 0, -32), "to": to}), http.StatusBadRequest, gen.ValidationFailed), "to", gen.TooLong)
	expectField(t, expectProblem(t, e.do(http.MethodPost, "/usage/reviews", map[string]any{"from": to}), http.StatusBadRequest, gen.ValidationFailed), "to", gen.Required)
	expectProblem(t, e.do(http.MethodGet, "/usage/reviews/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
}

func TestUsageReviewOfAnEmptyRangeStartsNoRun(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	asked := e.request()
	e.tick()
	got := e.review(asked.Id)
	if got.State != gen.ReviewDone || len(got.Findings) != 0 || got.SessionId != nil || len(e.startsOfReviews()) != 0 {
		t.Fatalf("review = %+v", got)
	}
}

func TestUsageReviewRuns(t *testing.T) {
	t.Parallel()
	type testCase struct {
		name string
		// run does something with the first run and returns the state wanted then.
		run func(e *reviewEnv, start engine.RunStart)
		// repeats says that a second run follows.
		repeats bool
		detail  string
	}
	finish := func(f engine.RunFinished) func(*reviewEnv, engine.RunStart) {
		return func(e *reviewEnv, start engine.RunStart) {
			e.t.Helper()
			if err := e.run(f, start.RunID); err != nil {
				e.t.Fatalf("RunFinished: %v", err)
			}
		}
	}
	result := func(raw string) func(*reviewEnv, engine.RunStart) {
		return func(e *reviewEnv, start engine.RunStart) { e.finishRun(start.RunID, raw) }
	}
	until := time.Now().Add(time.Hour)
	one := 1
	cases := []testCase{
		{name: "failed", run: finish(engine.RunFinished{ExitCode: &one}), repeats: true},
		{name: "usage limit", run: finish(engine.RunFinished{UsageLimit: true, UsageLimitUntil: &until})},
		{name: "stopped", run: finish(engine.RunFinished{Stopped: true}), detail: "stopped"},
		{name: "blocked", run: result(`{"outcome":"blocked","comment":"No numbers."}`), detail: "Blocked: No numbers."},
		{name: "unknown id", run: result(report([]string{"step:nothing"})), detail: "not in the input"},
		{name: "main id without tokens", run: result(report([]string{"filed_by_agents"})), detail: "no tokens"},
		{name: "main id twice", run: result(report([]string{"totals"}, []string{"totals"})), detail: "another finding"},
		{name: "six findings", run: result(report([]string{"totals"}, []string{"totals"}, []string{"totals"}, []string{"totals"}, []string{"totals"}, []string{"totals"})), detail: "contract"},
		{name: "unknown kind", run: result(strings.Replace(report([]string{"totals"}), "skill_rule", "magic", 1)), detail: "contract"},
		{name: "placeholder comment", run: result(`{"outcome":"blocked","comment":"TODO"}`), detail: "placeholder"},
		{name: "runner away", run: func(e *reviewEnv, start engine.RunStart) {
			e.clock.Advance(engine.RunnerGoneAfter + time.Minute)
			if err := e.svc.LoseRun(e.t.Context(), start.RunID, "away", engine.LossRunnerAway); err != nil {
				e.t.Fatal(err)
			}
		}, detail: "away"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newReviewEnv(t)
			e.work()
			asked := e.request()
			tc.run(e, e.next())
			got := e.review(asked.Id)
			switch {
			case tc.name == "usage limit":
				if got.State != gen.ReviewWaiting {
					t.Fatalf("state = %s", got.State)
				}
				// The account is paused, so no run follows until the pause ends.
				e.tick()
				if n := len(e.startsOfReviews()); n != 1 {
					t.Fatalf("%d runs", n)
				}
			case tc.repeats:
				if got.State != gen.ReviewWaiting {
					t.Fatalf("state = %s", got.State)
				}
				// The second failure ends it.
				one := 1
				if err := e.run(engine.RunFinished{ExitCode: &one}, e.next().RunID); err != nil {
					t.Fatal(err)
				}
				if got := e.review(asked.Id); got.State != gen.ReviewFailed || got.Usage.Runs != 2 {
					t.Fatalf("after the repeat: %+v", got)
				}
			default:
				if got.State != gen.ReviewFailed || got.FailureDetail == nil || !strings.Contains(*got.FailureDetail, tc.detail) {
					t.Fatalf("state = %s, detail = %v", got.State, got.FailureDetail)
				}
			}
			var notified int
			if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM notifications WHERE kind = 'usage_review'").Scan(&notified); err != nil || notified != 0 {
				t.Errorf("notifications = %d, %v", notified, err)
			}
		})
	}
}

// A restart of the runner is no failure: the run repeats without using an
// attempt, and the third interruption in a row ends the review.
func TestAnInterruptedUsageReview(t *testing.T) {
	t.Parallel()
	shutdown := "The runner shut down."
	for name, interrupt := range map[string]func(*reviewEnv, engine.RunStart) error{
		"restart": func(e *reviewEnv, start engine.RunStart) error {
			return e.run(engine.RunFinished{Interrupted: true, Error: &shutdown}, start.RunID)
		},
		"not listed": func(e *reviewEnv, start engine.RunStart) error {
			return e.svc.LoseRun(e.t.Context(), start.RunID, "gone", engine.LossNotReported)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newReviewEnv(t)
			e.work()
			asked := e.request()
			for range 2 {
				if err := interrupt(e, e.next()); err != nil {
					t.Fatal(err)
				}
				var attempts int
				if err := e.pool.QueryRow(t.Context(), "SELECT attempts FROM usage_reviews WHERE id = $1", asked.Id).Scan(&attempts); err != nil || attempts != 0 {
					t.Fatalf("attempts = %d, %v", attempts, err)
				}
				if got := e.review(asked.Id); got.State != gen.ReviewWaiting {
					t.Fatalf("state = %s", got.State)
				}
			}
			if err := interrupt(e, e.next()); err != nil {
				t.Fatal(err)
			}
			got := e.review(asked.Id)
			if got.State != gen.ReviewFailed || got.FailureDetail == nil || !strings.Contains(*got.FailureDetail, "3 times in a row") {
				t.Errorf("state = %s, detail = %v", got.State, got.FailureDetail)
			}
		})
	}
}

func TestAUsageReviewRunThatNeverStartedRepeats(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	e.work()
	asked := e.request()
	before := len(e.startsOfReviews())
	// No started frame.
	if err := e.svc.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	start := e.startsOfReviews()[before]
	if err := e.svc.LoseRun(t.Context(), start.RunID, "gone", engine.LossNotStarted); err != nil {
		t.Fatal(err)
	}
	var attempts int
	if err := e.pool.QueryRow(t.Context(), "SELECT attempts FROM usage_reviews WHERE id = $1", asked.Id).Scan(&attempts); err != nil || attempts != 1 {
		t.Errorf("attempts = %d, %v", attempts, err)
	}
	if got := e.review(asked.Id); got.State != gen.ReviewWaiting {
		t.Errorf("state = %s", got.State)
	}
}

func TestARefusedUsageReviewKeepsItsAttempt(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	e.work()
	asked := e.request()
	before := len(e.startsOfReviews())
	// No started frame: a refusal comes before it.
	if err := e.svc.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := len(e.startsOfReviews()); n != before+1 {
		t.Fatalf("%d runs, reviews %+v, logs %s", n, e.reviews(), e.logs.String())
	}
	start := e.startsOfReviews()[before]
	if ok, err := e.svc.Reports().RunRefused(t.Context(), e.runner, start.RunID, engine.Refusal{Reason: "no"}); err != nil || !ok {
		t.Fatalf("RunRefused: %v, %v", ok, err)
	}
	var attempts int
	if err := e.pool.QueryRow(t.Context(), "SELECT attempts FROM usage_reviews WHERE id = $1", asked.Id).Scan(&attempts); err != nil || attempts != 0 {
		t.Errorf("attempts = %d, %v", attempts, err)
	}
	if got := e.review(asked.Id); got.State != gen.ReviewWaiting {
		t.Errorf("state = %s", got.State)
	}
}

func TestAUsageReviewRunThatWasNotSentIsMarked(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	e.work()
	asked := e.request()
	e.hub.failStart = engine.ErrRunnerGone
	e.tick()

	var marked, attempts int
	if err := e.pool.QueryRow(t.Context(),
		`SELECT count(*) FILTER (WHERE r.not_sent), max(u.attempts) FROM usage_reviews u
			JOIN sessions s ON s.usage_review_id = u.id JOIN runs r ON r.session_id = s.id WHERE u.id = $1`,
		asked.Id).Scan(&marked, &attempts); err != nil || marked != 1 || attempts != 0 {
		t.Errorf("marked = %d, attempts = %d, %v", marked, attempts, err)
	}
	if got := e.review(asked.Id); got.State != gen.ReviewWaiting {
		t.Errorf("state = %s", got.State)
	}
}

func TestUsageReviewWaitsAndGivesUp(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	e.work()
	// A waiting task gets the only slot before the review.
	task := e.newTask(e.project.Id, "another")
	asked := e.request()
	e.tick()
	if got := e.hub.lastStart(t); got.TaskID != task.Id {
		t.Fatalf("the slot went to %+v", got)
	}
	// A paused scheduler counts no waiting time.
	e.clock.Advance(23 * time.Hour)
	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": true}), http.StatusOK)
	e.hub.connect(e.runner)
	e.tick()
	e.clock.Advance(48 * time.Hour)
	e.tick()
	decode[gen.Scheduler](t, e.do(http.MethodPatch, "/scheduler", map[string]any{"paused": false}), http.StatusOK)
	e.clock.Advance(23 * time.Hour)
	e.tick()
	if got := e.review(asked.Id); got.State != gen.ReviewWaiting {
		t.Fatalf("state = %s, %v", got.State, got.FailureDetail)
	}
	e.clock.Advance(2 * time.Hour)
	e.tick()
	if got := e.review(asked.Id); got.State != gen.ReviewFailed || !strings.Contains(*got.FailureDetail, "24 hours") {
		t.Fatalf("review = %+v", got)
	}
}

func TestWeeklyUsageReview(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	at := func(s string) time.Time {
		t.Helper()
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	set := func(s string) {
		e.clock.mu.Lock()
		e.clock.t = at(s)
		e.clock.mu.Unlock()
	}
	// 2026-12-09 is a Wednesday.
	set("2026-12-09T12:00:00Z")
	e.tick()
	if n := len(e.reviews()); n != 0 {
		t.Fatalf("off created %d reviews", n)
	}
	e.exec("UPDATE settings SET usage_review_since = $1", at("2026-12-09T12:00:00Z"))
	set("2026-12-14T05:59:00Z")
	e.tick()
	if n := len(e.reviews()); n != 0 {
		t.Fatalf("before Monday 06:00 there are %d reviews", n)
	}
	set("2026-12-14T06:00:00Z")
	e.tick()
	e.tick()
	got := e.reviews()
	if len(got) != 1 || got[0].ScheduledFor == nil || !got[0].ScheduledFor.Equal(at("2026-12-14T06:00:00Z")) ||
		!got[0].From.Equal(at("2026-12-07T06:00:00Z")) || got[0].State != gen.ReviewDone || got[0].RequestedBy != nil {
		t.Fatalf("reviews = %+v", got)
	}
	// After an outage of three weeks only the latest due time is caught up.
	set("2027-01-06T08:00:00Z")
	e.tick()
	e.tick()
	got = e.reviews()
	if len(got) != 2 || !got[0].ScheduledFor.Equal(at("2027-01-04T06:00:00Z")) {
		t.Fatalf("after the outage: %+v", got)
	}
	// An open requested review delays the weekly one. It cannot start: the runner is gone.
	e.hub.disconnect(e.runner)
	set("2027-01-11T05:00:00Z")
	asked := e.request()
	set("2027-01-11T07:00:00Z")
	e.tick()
	if n := len(e.reviews()); n != 3 {
		t.Fatalf("while one is open there are %d reviews", n)
	}
	e.hub.connect(e.runner)
	e.tick()
	if got := e.review(asked.Id); got.State != gen.ReviewDone {
		t.Fatalf("the requested one is %s", got.State)
	}
	e.tick()
	if got := e.reviews(); len(got) != 4 || !got[0].ScheduledFor.Equal(at("2027-01-11T07:00:00Z").Add(-time.Hour)) {
		t.Fatalf("after it: %+v", got)
	}
}

func TestUsageReviewSettings(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	put := func(review any) gen.Settings {
		t.Helper()
		body := settingsBody(nil, nil, nil)
		if review != nil {
			body["usage_review"] = review
		}
		return decode[gen.Settings](t, e.do(http.MethodPut, "/settings", body), http.StatusOK)
	}
	since := func() time.Time {
		t.Helper()
		var v *time.Time
		if err := e.pool.QueryRow(t.Context(), "SELECT usage_review_since FROM settings").Scan(&v); err != nil {
			t.Fatal(err)
		}
		if v == nil {
			return time.Time{}
		}
		return *v
	}
	if got := put(nil); got.UsageReview == nil || got.UsageReview.Weekly || got.UsageReview.Run != nil {
		t.Fatalf("default = %+v", got.UsageReview)
	}
	run := map[string]any{"provider": "claude", "account": "personal", "model": "haiku"}
	put(map[string]any{"weekly": true, "run": run})
	first := since()
	if first.IsZero() {
		t.Fatal("switching on stored no time")
	}
	put(map[string]any{"weekly": true, "run": run})
	if !since().Equal(first) {
		t.Error("saving again moved the time it was switched on")
	}
	if got := put(nil); !got.UsageReview.Weekly || got.UsageReview.Run == nil {
		t.Errorf("a missing field changed the setting: %+v", got.UsageReview)
	}
	body := settingsBody(nil, nil, nil)
	body["usage_review"] = map[string]any{"weekly": true, "run": map[string]any{"provider": "claude", "account": "nobody"}}
	expectField(t, expectProblem(t, e.do(http.MethodPut, "/settings", body), http.StatusBadRequest, gen.ValidationFailed), "usage_review.run.account", gen.UnknownProviderAccount)

	// An account that no runner has, so only the setting names it.
	e.exec("INSERT INTO provider_accounts (name, family) VALUES ('spare', 'anthropic')")
	put(map[string]any{"weekly": true, "run": map[string]any{"provider": "claude", "account": "spare"}})
	problem := decode[gen.Problem](t, e.do(http.MethodDelete, "/provider-accounts/spare", nil), http.StatusConflict)
	if !strings.Contains(deref(problem.Detail), "usage_review.run") {
		t.Errorf("an account in use: %s", deref(problem.Detail))
	}
	decode[gen.ProviderAccount](t, e.do(http.MethodPatch, "/provider-accounts/spare", map[string]any{"name": "work"}), http.StatusOK)
	got := decode[gen.Settings](t, e.do(http.MethodGet, "/settings", nil), http.StatusOK)
	if got.UsageReview.Run == nil || *got.UsageReview.Run.Account != "work" {
		t.Errorf("a rename left %+v", got.UsageReview.Run)
	}
	if got := put(map[string]any{"weekly": false}); got.UsageReview.Weekly || got.UsageReview.Run != nil || !since().IsZero() {
		t.Errorf("off = %+v", got.UsageReview)
	}
}

// Each signal has the tokens of its runs, and a run can be in two of them.
func TestUsageReviewSignals(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	// Two steps, so the task is still open after its first one.
	project := e.schedEnv.project("api", e.workflow("two", "build", "check").Id)
	task := e.newTask(project.Id, "Flaky")
	e.tick()
	first := e.hub.lastStart(t)
	one := 1
	if err := e.run(engine.RunFinished{ExitCode: &one}, first.RunID); err != nil {
		t.Fatal(err)
	}
	e.usedInput(first.RunID, 300)
	e.tick()
	second := e.hub.lastStart(t)
	e.finishRun(second.RunID, okResult("ok"))
	e.usedInput(second.RunID, 40)
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", map[string]any{"reason": "not_wanted"}), http.StatusOK)

	asked := e.request()
	e.next()
	n := e.review(asked.Id).Numbers
	got := e.signalTokens(asked.Id)
	// The failed run is in the signal of its failure and in the one of the canceled task.
	want := map[string]int64{"canceled:not_wanted": 340, "failed:exit_code": 300, "after_failure:build": 40}
	for id, tokens := range want {
		if got[id] != tokens {
			t.Errorf("%s = %d, want %d: %v", id, got[id], tokens, got)
		}
	}
	if *n.Totals.TotalTokens != 340 || len(n.Accounts) != 1 || *n.Accounts[0].TotalTokens != 340 || *n.Steps[0].Tasks != 1 {
		t.Errorf("numbers = %+v", n)
	}
}

// A task that stops at the visit limit puts its runs into that signal.
func TestUsageReviewSignalOfTheVisitLimit(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	step := agentStep("build")
	step["outcomes"] = []map[string]any{{"key": "ok", "to": "next"}, {"key": "again", "to": "build"}}
	step["max_visits"] = 1
	flow := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "loop", "steps": []any{step}}), http.StatusCreated)
	task := e.newTask(e.schedEnv.project("api", flow.Id).Id, "Loops")
	e.tick()
	start := e.hub.lastStart(t)
	e.finishRun(start.RunID, okResult("again"))
	e.usedInput(start.RunID, 70)
	if got := e.getTask(task.Id); got.AttentionReason == nil || *got.AttentionReason != engine.ReasonVisitLimit {
		t.Fatalf("task = %+v", got)
	}

	asked := e.request()
	e.next()
	got := e.signalTokens(asked.Id)
	if got["visit_limit"] != 70 {
		t.Errorf("visit_limit = %d, want 70: %v", got["visit_limit"], got)
	}
}

// usedInput gives an ended run a usage of input tokens only.
func (e *reviewEnv) usedInput(run uuid.UUID, tokens int) {
	e.t.Helper()
	e.exec(`UPDATE runs SET usage_requests = 1, usage_costed_requests = 0, usage_input_tokens = $2, usage_output_tokens = 0,
		usage_cache_read_tokens = 0, usage_cache_creation_tokens = 0 WHERE id = $1`, run, tokens)
}

// signalTokens are the tokens of the signals of a review.
func (e *reviewEnv) signalTokens(id uuid.UUID) map[string]int64 {
	e.t.Helper()
	out := map[string]int64{}
	for _, r := range e.review(id).Numbers.Signals {
		out[r.Id] = *r.TotalTokens
	}
	return out
}

// A canceled duplicate has its own signal. A run without usage counts in the
// signals and in runs_without_usage.
func TestUsageReviewOfADuplicateAndARunWithoutUsage(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	project := e.schedEnv.project("api", e.workflow("two", "build", "check").Id)
	task := e.newTask(project.Id, "Twice")
	e.tick()
	// The run of the first step reports no usage.
	e.finishRun(e.hub.lastStart(t).RunID, okResult("ok"))
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", map[string]any{"reason": "duplicate"}), http.StatusOK)

	asked := e.request()
	e.tick()
	n := e.review(asked.Id).Numbers
	if n == nil || len(n.Signals) != 1 || n.Signals[0].Id != "canceled:duplicate" || *n.Signals[0].Runs != 1 || *n.Signals[0].TotalTokens != 0 {
		t.Fatalf("numbers = %+v", n)
	}
	if *n.Totals.Runs != 1 || *n.Totals.RunsWithoutUsage != 1 {
		t.Errorf("totals = %+v", n.Totals)
	}
}

// The totals of a review are those of the usage report for the same range.
func TestUsageReviewTotalsAreThoseOfTheUsageReport(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	task := e.work()
	e.exec("UPDATE runs SET started_at = ended_at - interval '90 seconds'")
	// The task has a merged pull request with line counts.
	e.exec(`INSERT INTO checks (task_id, runner_id, step_key, action, state, timeout_seconds, outcome, finished_at,
			merged_pull_request_url, lines_added, lines_removed)
		VALUES ($1, $2, 'build', 'merge_pull_request', 'finished', 60, 'ok', now() - interval '1 minute',
			'https://github.com/example/shop/pull/1', 7, 3)`, task.Id, e.runner)

	asked := e.request()
	want, err := usagestore.New(e.pool).Report(t.Context(), asked.From, asked.To, usagestore.GroupNone, usagestore.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	e.next()
	got := e.review(asked.Id).Numbers.Totals
	s := want.Totals
	if s.Runs == 0 || s.RunSeconds == 0 || want.Merged == 0 {
		t.Fatalf("the report is empty: %+v", want)
	}
	tokens := s.InputTokens + s.OutputTokens + s.CacheReadTokens + s.CacheCreationTokens
	for name, v := range map[string][2]int64{
		"runs": {*got.Runs, s.Runs}, "requests": {*got.Requests, s.Requests}, "costed requests": {*got.CostedRequests, s.CostedRequests},
		"input": {*got.InputTokens, s.InputTokens}, "output": {*got.OutputTokens, s.OutputTokens},
		"cache read": {*got.CacheReadTokens, s.CacheReadTokens}, "cache creation": {*got.CacheCreationTokens, s.CacheCreationTokens},
		"total":  {*got.TotalTokens, tokens},
		"merged": {*got.MergedPullRequests, want.Merged}, "tokens per merge": {*got.TokensPerMergedPullRequest, tokens / want.Merged},
	} {
		if v[0] != v[1] {
			t.Errorf("%s = %d, the usage report has %d", name, v[0], v[1])
		}
	}
	if *got.RunSeconds != s.RunSeconds {
		t.Errorf("run seconds = %v, the usage report has %v", *got.RunSeconds, s.RunSeconds)
	}
	if *got.CostUsd != float64(s.CostMicros)/1e6 {
		t.Errorf("cost = %v, the usage report has %d millionths", *got.CostUsd, s.CostMicros)
	}
	c := want.Changes
	if c.Tasks != 1 || c.Tokens != tokens {
		t.Fatalf("changes of the report = %+v", c)
	}
	numbers := e.review(asked.Id).Numbers
	for _, row := range []gen.UsageReviewRow{numbers.Totals, numbers.Projects[0]} {
		for name, v := range map[string][2]any{
			"tasks": {row.MergedTasksWithLines, c.Tasks}, "added": {row.LinesAdded, c.LinesAdded}, "removed": {row.LinesRemoved, c.LinesRemoved},
			"tokens of the tasks": {row.TokensOfMergedTasks, c.Tokens}, "tokens per line": {row.TokensPerChangedLine, c.Tokens / 10},
		} {
			if p, ok := v[0].(*int64); !ok || p == nil || *p != v[1] {
				t.Errorf("%s of %s = %v, want %d", name, row.Id, v[0], v[1])
			}
		}
	}

	// A review stored before the lines were counted still opens.
	e.exec(`UPDATE usage_reviews SET numbers = jsonb_set(numbers, '{totals}', (numbers->'totals')
			- 'merged_tasks_with_lines' - 'lines_added' - 'lines_removed' - 'tokens_of_merged_tasks' - 'tokens_per_changed_line')
		WHERE id = $1`, asked.Id)
	if old := e.review(asked.Id).Numbers.Totals; old.TokensPerChangedLine != nil || old.MergedTasksWithLines != nil || old.TotalTokens == nil {
		t.Errorf("an old review = %+v", old)
	}
}

// The read token of a run and the orchestrator read reviews. They start none and
// make no task from one.
func TestWhoStartsAUsageReview(t *testing.T) {
	t.Parallel()
	e := newConversationEnv(t)
	e.say("Fix it")
	turn := e.turn()
	running := e.taskOfPriority(e.project.Id, "A task", "normal")
	e.tick()
	var read string
	for _, s := range e.hub.starts {
		if s.TaskID == running.Id {
			read = s.ReadToken
		}
	}
	if read == "" {
		t.Fatal("the run of the task has no read token")
	}
	tasks := e.taskCount()
	create := "/usage/reviews/" + uuid.NewString() + "/findings/1/task"
	body := `{"project_id":"` + e.project.Id.String() + `"}`
	send := func(token, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1"+path, strings.NewReader(body))
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.tokens.ServeHTTP(rec, req)
		return rec
	}
	for _, token := range []string{read, turn.ReadToken} {
		expectProblem(t, send(token, "/usage/reviews", "{}"), http.StatusForbidden, gen.Forbidden)
		expectProblem(t, send(token, create, body), http.StatusForbidden, gen.Forbidden)
	}
	e.mode("off")
	outside := e.orchestratorToken()
	if rec := e.asToken(outside, http.MethodGet, "/usage/reviews", "", nil); rec.Code != http.StatusOK {
		t.Errorf("the orchestrator reads the reviews: %d %s", rec.Code, rec.Body)
	}
	expectProblem(t, e.asToken(outside, http.MethodPost, "/usage/reviews", "why", map[string]any{}), http.StatusForbidden, gen.Forbidden)
	expectProblem(t, e.asToken(outside, http.MethodPost, create, "why", map[string]any{"project_id": e.project.Id}), http.StatusForbidden, gen.Forbidden)
	var reviews int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM usage_reviews").Scan(&reviews); err != nil || reviews != 0 {
		t.Errorf("reviews = %d, %v", reviews, err)
	}
	if n := e.taskCount(); n != tasks {
		t.Errorf("tasks went from %d to %d", tasks, n)
	}
}

// A finished review is one push and no webhook call.
func TestUsageReviewIsPushedAndNotSentToTheWebhook(t *testing.T) {
	t.Parallel()
	service := newPushService(t)
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	rcv := newHookReceiver(t, http.StatusOK)
	hub, clk := newFakeHub(), newClock()
	e := &reviewEnv{schedEnv: &schedEnv{
		env: newEnvNotify(t, hub, clk.Now, &push.Options{
			PublicKey: public, PrivateKey: private, Subject: "mailto:ops@example.com", Client: service.srv.Client(),
		}, nil, rcv.srv.Client()),
		hub: hub, clock: clk,
	}}
	e.project = e.schedEnv.project("shop", e.workflow("flow", "build").Id)
	e.runner = e.runnerOf("r1", "personal", 1, true)
	e.work()
	// The notification of the done task is expanded before anyone listens.
	e.pushNow()
	e.subscribe(service.srv.URL + "/endpoint")
	e.pointWebhook(rcv.srv.URL, true)

	e.request()
	e.finishRun(e.next().RunID, report([]string{"totals"}))
	e.pushNow()
	service.waitCount(t, 1)
	rcv.waitHits(t, 0)
	deliveries := func(channel string) int {
		return e.count(`SELECT count(*) FROM notification_deliveries d JOIN notifications n ON n.id = d.notification_id
			WHERE n.kind = 'usage_review' AND d.channel = $1`, channel)
	}
	if p, w := deliveries("push"), deliveries("webhook"); p != 1 || w != 0 {
		t.Errorf("deliveries: %d push, %d webhook", p, w)
	}
}

// The review holds how long its done tasks waited for a person. A review stored
// before windkraft counted it can still be read.
func TestUsageReviewHoldsTheWaitForAPerson(t *testing.T) {
	t.Parallel()
	e := newReviewEnv(t)
	task := e.work()
	e.exec(`UPDATE tasks SET state = 'done', step_key = NULL, step_status = NULL, state_changed_at = now() WHERE id = $1`, task.Id)
	e.exec(`INSERT INTO task_stays (task_id, state, step_key, step_status, audience, started_at, ended_at)
		VALUES ($1, 'active', 'build', 'waiting_for_person', 'person', now(), now() + interval '2 minutes')`, task.Id)

	asked := e.request()
	e.finishRun(e.next().RunID, report())
	got := e.review(asked.Id)
	if got.Numbers == nil || got.Numbers.PersonWait == nil {
		t.Fatalf("numbers = %+v", got.Numbers)
	}
	wait := got.Numbers.PersonWait
	if wait.DoneTasks != 1 || wait.UnknownTasks != 0 || wait.Seconds == nil || *wait.Seconds != 120 || len(wait.Tasks) != 1 || wait.Tasks[0].TaskId != task.Id {
		t.Errorf("person wait = %+v", wait)
	}

	e.exec(`UPDATE usage_reviews SET numbers = (numbers::jsonb - 'person_wait')::json WHERE id = $1`, asked.Id)
	if old := e.review(asked.Id); old.Numbers == nil || old.Numbers.PersonWait != nil {
		t.Errorf("an old review = %+v", old.Numbers)
	}
}
