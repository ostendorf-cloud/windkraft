// SPDX-License-Identifier: Elastic-2.0

package activity_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// shipping is a custom workflow with a check and a review that send back.
const shipping = `{"shape":2,"steps":[
 {"key":"make","name":"Make","type":"agent","agent":{"instruction":"Do it.","timeout_seconds":600},"outcomes":[{"key":"made","to":"next"}]},
 {"key":"ci","name":"CI","type":"check","check":{"action":"wait_for_ci"},"outcomes":[{"key":"ok","to":"next"},{"key":"failed","to":"make"}]},
 {"key":"judge","name":"Judge","type":"agent","agent":{"instruction":"Do it.","timeout_seconds":600},"outcomes":[{"key":"approve","to":"done"},{"key":"changes","to":"make"}]}]}`

type statsWorld struct {
	*world
	runner  uuid.UUID
	numbers map[uuid.UUID]int64
}

// newStats is a world whose project walks the workflow shipping.
func newStats(t *testing.T) *statsWorld {
	t.Helper()
	w := &statsWorld{world: newWorld(t), numbers: map[uuid.UUID]int64{}}
	workflow := w.insert(`INSERT INTO workflows (name) VALUES ('ship') RETURNING id`)
	revision := w.insert(`INSERT INTO workflow_revisions (workflow_id, number, document) VALUES ($1, 1, $2) RETURNING id`, workflow, shipping)
	w.exec(`UPDATE workflows SET revision_id = $2 WHERE id = $1`, workflow, revision)
	w.project = w.insert(`INSERT INTO projects (name, repository_url, workflow_id) VALUES ('shop', 'https://github.com/o/shop', $1) RETURNING id`, workflow)
	// The task of newWorld belongs to another project.
	w.exec(`DELETE FROM tasks WHERE id = $1`, w.task)
	w.runner = w.insert(`INSERT INTO runners (name, enabled, token_hash) VALUES ('alpha', true, sha256('alpha')) RETURNING id`)
	return w
}

func (w *statsWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("seed %q: %v", sql, err)
	}
}

func (w *statsWorld) newTask(createdBy string, created int) uuid.UUID {
	w.t.Helper()
	var user *uuid.UUID
	if createdBy == "user" {
		user = &w.user
	}
	return w.insert(`INSERT INTO tasks (project_id, title, state, created_by, created_by_user_id, created_at)
		VALUES ($1, 'Sell it', 'new', $2, $3, $4) RETURNING id`, w.project, createdBy, user, at(created))
}

func (w *statsWorld) finish(task uuid.UUID, state string, minute int, cancelReason string) {
	w.t.Helper()
	w.exec(`UPDATE tasks SET state = $2, state_changed_at = $3, cancel_reason = nullif($4, '') WHERE id = $1`, task, state, at(minute), cancelReason)
}

type agentRun struct {
	step, model, account, state, outcome, failure string
	minute, seconds                               int
	// cost is in millionths of a dollar. A negative one is a run without usage.
	cost int64
}

func (w *statsWorld) agent(task uuid.UUID, r agentRun) uuid.UUID {
	w.t.Helper()
	if r.state == "" {
		r.state = "succeeded"
	}
	if r.seconds == 0 {
		r.seconds = 30
	}
	w.exec(`UPDATE sessions SET ended = true WHERE task_id = $1`, task)
	session := w.insert(`INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
		VALUES ($1, $2, initcap($2::text), $3, 'a', 'claude', $4) RETURNING id`, task, r.step, w.runner, r.model)
	start := at(r.minute)
	id := w.insert(`INSERT INTO runs (session_id, attempt, state, account, outcome, failure, created_at, started_at, ended_at)
		VALUES ($1, 1, $2, nullif($3, ''), nullif($4, ''), nullif($5, ''), $6, $6, $7) RETURNING id`,
		session, r.state, r.account, r.outcome, r.failure, start, start.Add(time.Duration(r.seconds)*time.Second))
	if r.cost >= 0 {
		w.exec(`UPDATE runs SET usage_requests = 1, usage_costed_requests = 1, usage_input_tokens = 1, usage_output_tokens = 1,
			usage_cache_read_tokens = 0, usage_cache_creation_tokens = 0, usage_cost_micros = $2, usage_models = '{}' WHERE id = $1`, id, r.cost)
	}
	return id
}

// say writes the result of an agent step.
func (w *statsWorld) say(task uuid.UUID, step, outcome, reason string, minute int, run uuid.UUID) {
	w.t.Helper()
	w.exec(`INSERT INTO comments (task_id, kind, step_key, step_name, outcome, run_id, body, return_reason, created_at)
		VALUES ($1, 'result', $2, initcap($2::text), $3, $4, 'Checks failed: not of a check', nullif($5, ''), $6)`,
		task, step, outcome, run, reason, at(minute))
}

// check stores a finished check and the result it wrote.
func (w *statsWorld) check(task uuid.UUID, outcome, detail string, minute int) {
	w.t.Helper()
	w.exec(`INSERT INTO checks (task_id, runner_id, step_key, action, state, timeout_seconds, outcome, detail, finished_at)
		VALUES ($1, $2, 'ci', 'wait_for_ci', 'finished', 60, $3, $4, $5)`, task, w.runner, outcome, detail, at(minute))
	w.exec(`INSERT INTO comments (task_id, kind, step_key, step_name, outcome, body, created_at)
		VALUES ($1, 'result', 'ci', 'CI', $2, $3, $4)`, task, outcome, detail, at(minute))
}

type query struct {
	from, to int
	groupBy  gen.StatisticsGroupBy
	account  string
}

func (w *statsWorld) statistics(q query) gen.RunStatistics {
	w.t.Helper()
	if q.to == 0 {
		q.to = 1000
	}
	p := gen.GetRunStatisticsParams{From: at(q.from), To: at(q.to)}
	if q.groupBy != "" {
		p.GroupBy = &q.groupBy
	}
	if q.account != "" {
		p.Account = &q.account
	}
	res, err := w.handlers(at(10_000)).GetRunStatistics(w.t.Context(), gen.GetRunStatisticsRequestObject{Params: p})
	if err != nil {
		w.t.Fatalf("statistics: %v", err)
	}
	return gen.RunStatistics(res.(gen.GetRunStatistics200JSONResponse))
}

func (w *statsWorld) list(p gen.ListStatisticsTasksParams) gen.StatisticsTaskList {
	w.t.Helper()
	if p.To.IsZero() {
		p.From, p.To = at(0), at(1000)
	}
	res, err := w.handlers(at(10_000)).ListStatisticsTasks(w.t.Context(), gen.ListStatisticsTasksRequestObject{Params: p})
	if err != nil {
		w.t.Fatalf("list %s: %v", p.Metric, err)
	}
	return gen.StatisticsTaskList(res.(gen.ListStatisticsTasks200JSONResponse))
}

// seedMix fills a task of each kind of return, a failure and repeats.
func (w *statsWorld) seedMix() (done uuid.UUID) {
	w.t.Helper()
	done = w.newTask("user", 0)
	r := w.agent(done, agentRun{step: "make", model: "big", account: "a", outcome: "made", minute: 1, cost: 1_000_000})
	w.say(done, "make", "made", "", 2, r)
	w.check(done, "failed", "Checks failed: build, test (a, b). They were repeated once for this commit. Passed on the repeat: lint.", 3)
	w.agent(done, agentRun{step: "make", model: "big", account: "a", state: "failed", failure: "exit_code", minute: 4, cost: -1})
	r = w.agent(done, agentRun{step: "make", model: "small", account: "b", outcome: "made", minute: 5, cost: 3_000_000})
	w.say(done, "make", "made", "", 6, r)
	w.check(done, "ok", "Failed first and passed on the repeat: build.", 7)
	r = w.agent(done, agentRun{step: "judge", model: "judge", account: "a", outcome: "changes", minute: 8, cost: -1})
	w.say(done, "judge", "changes", "finding", 9, r)
	r = w.agent(done, agentRun{step: "make", model: "big", account: "a", outcome: "made", minute: 10, cost: -1})
	w.say(done, "make", "made", "", 11, r)
	w.check(done, "ok", "", 12)
	r = w.agent(done, agentRun{step: "judge", model: "judge", account: "a", outcome: "approve", minute: 13, cost: -1})
	w.say(done, "judge", "approve", "", 14, r)
	w.finish(done, "done", 15, "")

	open := w.newTask("agent", 20)
	r = w.agent(open, agentRun{step: "make", model: "", account: "a", outcome: "blocked", minute: 21, cost: -1})
	w.say(open, "make", "blocked", "", 22, r)
	w.agent(open, agentRun{step: "make", account: "a", outcome: "made", minute: 23, cost: -1})
	w.check(open, "ok", "", 24)
	w.agent(open, agentRun{step: "judge", account: "a", state: "lost", minute: 25, cost: -1})
	r = w.agent(open, agentRun{step: "judge", account: "a", outcome: "changes", minute: 26, cost: -1})
	w.say(open, "judge", "changes", "conflict", 27, r)
	// From before the reason was recorded.
	r = w.agent(open, agentRun{step: "judge", account: "a", outcome: "changes", minute: 28, cost: -1})
	w.say(open, "judge", "changes", "", 29, r)
	return done
}

func TestReturnsByReason(t *testing.T) {
	w := newStats(t)
	w.seedMix()
	got := w.statistics(query{})
	want := gen.ReturnCounts{Total: 4, RedCheck: 1, Finding: 1, Conflict: 1, NotRecorded: 1}
	if diff := cmp.Diff(want, got.Totals.Returns); diff != "" {
		t.Errorf("returns (-want +got):\n%s", diff)
	}
	byStep := map[string]int64{}
	for _, g := range got.Groups {
		byStep[g.Label] = g.Returns.Total
		if g.Rounds != nil {
			t.Errorf("the group %s of the split by step has rounds", g.Label)
		}
	}
	if diff := cmp.Diff(map[string]int64{"CI": 1, "Judge": 3, "Make": 0}, byStep); diff != "" {
		t.Errorf("by the step that sent back (-want +got):\n%s", diff)
	}

	// A return counts for the model whose work was sent back, not the judge.
	byModel := map[string]int64{}
	for _, g := range w.statistics(query{groupBy: gen.StatisticsGroupByModel}).Groups {
		byModel[g.Key] = g.Returns.Total
	}
	if byModel["judge"] != 0 || byModel["big"] != 1 || byModel["small"] != 1 || byModel["@none"] != 2 {
		t.Errorf("returns by model: %v", byModel)
	}

	checks := []gen.CheckCount{
		{Name: "build", Failed: 1, PassedOnRepeat: 1}, {Name: "lint", PassedOnRepeat: 1}, {Name: "test (a, b)", Failed: 1},
	}
	slicesByName := map[string]gen.CheckCount{}
	for _, c := range got.Checks {
		slicesByName[c.Name] = c
	}
	for _, c := range checks {
		if slicesByName[c.Name] != c {
			t.Errorf("check %s: got %+v", c.Name, slicesByName[c.Name])
		}
	}
}

func TestRoundsAndFirstPass(t *testing.T) {
	w := newStats(t)
	done := w.seedMix()
	got := w.statistics(query{}).Totals
	// Done: CI sent back at first and the judge too. Open: the check passed
	// and the judge sent back.
	if got.FirstPass.Cases != 4 || got.FirstPass.Passed != 1 {
		t.Errorf("first pass of the steps: %+v", got.FirstPass)
	}
	if got.Rounds.Tasks != 1 || got.Rounds.FirstPass != 0 {
		t.Errorf("rounds: %+v", got.Rounds)
	}
	// The returns before the range count for the rounds, not as returns, and
	// the first results are not in it.
	later := w.statistics(query{from: 15})
	items := w.list(gen.ListStatisticsTasksParams{From: at(15), To: at(1000), Metric: gen.StatisticsMetricRounds})
	if later.Totals.Rounds.Tasks != 1 || len(items.Items) != 1 || items.Items[0].Id != done || items.Items[0].Count != 3 {
		t.Errorf("rounds of the task done in the range: %+v, %+v", later.Totals.Rounds, items)
	}
	if later.Totals.FirstPass.Cases != 2 {
		t.Errorf("first results in the range: %+v", later.Totals.FirstPass)
	}

	rounds, err := w.handlers(at(0)).GetTaskRounds(t.Context(), gen.GetTaskRoundsRequestObject{TaskId: done})
	if err != nil {
		t.Fatal(err)
	}
	res := gen.TaskRounds(rounds.(gen.GetTaskRounds200JSONResponse))
	var lines []string
	for _, r := range res.Returns {
		lines = append(lines, fmt.Sprintf("%s>%s %s %v", r.StepName, r.TargetStepName, r.Reason, r.RedChecks))
	}
	if diff := cmp.Diff([]string{"CI>Make red_check [build test (a, b)]", "Judge>Make finding []"}, lines); diff != "" || res.Rounds != 3 {
		t.Errorf("rounds %d (-want +got):\n%s", res.Rounds, diff)
	}
	_, err = w.handlers(at(0)).GetTaskRounds(t.Context(), gen.GetTaskRoundsRequestObject{TaskId: uuid.New()})
	if !errors.Is(err, problem.ErrNotFound) {
		t.Errorf("an unknown task: %v", err)
	}
}

// A task keeps the revision it is pinned to, and a task without one that names
// no workflow takes the newest one of the workflow of its project.
func TestReturnsFollowTheRevisionOfTheTask(t *testing.T) {
	w := newStats(t)
	pinned, loose := w.newTask("user", 0), w.newTask("user", 0)
	w.exec(`UPDATE tasks SET workflow_revision_id = (SELECT w.revision_id FROM projects p JOIN workflows w ON w.id = p.workflow_id WHERE p.id = $1) WHERE id = $2`, w.project, pinned)
	forward := `{"shape":2,"steps":[{"key":"judge","name":"Judge","type":"agent","agent":{"instruction":"Do it.","timeout_seconds":600},"outcomes":[{"key":"changes","to":"done"}]}]}`
	w.exec(`WITH r AS (INSERT INTO workflow_revisions (workflow_id, number, document)
		SELECT workflow_id, 2, $2 FROM projects WHERE id = $1 RETURNING id, workflow_id)
		UPDATE workflows w SET revision_id = r.id FROM r WHERE w.id = r.workflow_id`, w.project, forward)
	for _, task := range []uuid.UUID{pinned, loose} {
		w.say(task, "judge", "changes", "", 1, w.agent(task, agentRun{step: "judge", outcome: "changes", minute: 0}))
	}
	items := w.list(gen.ListStatisticsTasksParams{Metric: gen.StatisticsMetricReturned})
	if items.Total != 1 || items.Items[0].Id != pinned {
		t.Errorf("returns: %+v", items)
	}
}

func TestReturnsFollowTheWorkflowOfTheTask(t *testing.T) {
	w := newStats(t)
	own := w.newTask("user", 0)
	forward := `{"shape":2,"steps":[{"key":"judge","name":"Judge","type":"agent","agent":{"instruction":"Do it.","timeout_seconds":600},"outcomes":[{"key":"changes","to":"done"}]}]}`
	// The task names a workflow in which the outcome leads forward. That of its
	// project leads back.
	w.exec(`INSERT INTO workflows (name) VALUES ('own')`)
	w.exec(`WITH r AS (INSERT INTO workflow_revisions (workflow_id, number, document)
		SELECT id, 1, $1 FROM workflows WHERE name = 'own' RETURNING id, workflow_id)
		UPDATE workflows w SET revision_id = r.id FROM r WHERE w.id = r.workflow_id`, forward)
	w.exec(`UPDATE tasks SET workflow_id = (SELECT id FROM workflows WHERE name = 'own') WHERE id = $1`, own)
	w.say(own, "judge", "changes", "", 1, w.agent(own, agentRun{step: "judge", outcome: "changes", minute: 0}))
	if items := w.list(gen.ListStatisticsTasksParams{Metric: gen.StatisticsMetricReturned}); items.Total != 0 {
		t.Errorf("returns: %+v", items)
	}
}

func TestRepeatedRuns(t *testing.T) {
	w := newStats(t)
	w.seedMix()
	got := w.statistics(query{}).Totals
	if got.Runs != 11 || got.FailedRuns != 2 {
		t.Errorf("runs %d, failed %d", got.Runs, got.FailedRuns)
	}
	r := got.Repeated
	// After a failure: the run after the failed one, after the blocked one and
	// after the lost one. Another round: the rest.
	if r.AfterFailure.Runs != 3 || r.AnotherRound.Runs != 4 || r.Total.Runs != 7 {
		t.Errorf("repeats: %+v", r)
	}
	// Only the first two runs with usage carry a cost: the others are left out.
	if r.Total.RunsWithUsage != 1 || r.Total.CostUsd != 3 {
		t.Errorf("usage of repeats: %+v", r.Total)
	}
	if r.Total.RunSecondsShare == nil || *r.Total.RunSecondsShare != 210.0/330 || r.Total.CostShare != nil {
		t.Errorf("shares of 11 runs, 2 with usage: %+v", r.Total)
	}
}

func TestFewCases(t *testing.T) {
	w := newStats(t)
	add := func(minute int) {
		task := w.newTask("user", 0)
		w.say(task, "judge", "approve", "", minute, w.agent(task, agentRun{step: "judge", outcome: "approve", minute: minute - 1, cost: 1}))
		w.finish(task, "done", minute, "")
	}
	for i := range 9 {
		add(10 + i*2)
	}
	nine := w.statistics(query{}).Totals
	if nine.FirstPass.Cases != 9 || nine.FirstPass.Share != nil || nine.Rounds.FirstPassShare != nil || nine.Rounds.Median != nil ||
		nine.Rounds.SlowestTenth != nil || nine.FailedShare != nil || nine.Repeated.Total.RunSecondsShare != nil {
		t.Errorf("9 cases have a share: %+v %+v", nine, nine.Rounds)
	}
	add(100)
	ten := w.statistics(query{}).Totals
	if ten.FirstPass.Share == nil || *ten.FirstPass.Share != 1 || ten.Rounds.Median == nil || *ten.Rounds.Median != 1 ||
		ten.Rounds.SlowestTenth == nil || ten.FailedShare == nil || *ten.FailedShare != 0 {
		t.Errorf("10 cases lack a share: %+v %+v", ten, ten.Rounds)
	}
}

func TestFindings(t *testing.T) {
	w := newStats(t)
	for i, f := range []struct{ by, state, reason string }{
		{"agent", "canceled", "duplicate"},
		{"agent", "canceled", "not_wanted"},
		{"agent", "canceled", ""},
		{"agent", "done", ""},
		{"agent", "new", ""},
		{"user", "canceled", "duplicate"},
	} {
		if task := w.newTask(f.by, i); f.state != "new" {
			w.finish(task, f.state, i+1, f.reason)
		}
	}
	got := w.statistics(query{}).Findings
	if got.Filed != 5 || got.Open != 1 || got.Done != 1 || got.Rejected.Total != 3 || got.Rejected.Duplicate != 1 ||
		got.Rejected.NotWanted != 1 || got.Rejected.NotRecorded != 1 || got.RejectedShare != nil {
		t.Errorf("findings: %+v", got)
	}
	for reason, want := range map[string]int64{"": 5, "open": 1, "done": 1, "rejected": 3, "duplicate": 1, "not_wanted": 1, "not_recorded": 1} {
		p := gen.ListStatisticsTasksParams{Metric: gen.StatisticsMetricFinding}
		if reason != "" {
			p.Reason = &reason
		}
		if total := w.list(p).Total; total != want {
			t.Errorf("findings %q: %d, want %d", reason, total, want)
		}
	}
	filtered := w.statistics(query{account: "a"})
	if filtered.Findings != nil {
		t.Errorf("findings with an account filter: %+v", filtered.Findings)
	}
}

// Every number of the report has the same number in its list.
func TestListsAddUp(t *testing.T) {
	w := newStats(t)
	w.seedMix()
	rejected := w.newTask("agent", 30)
	w.finish(rejected, "canceled", 31, "duplicate")

	list := func(q query, metric gen.StatisticsMetric, key, reason, check string) int64 {
		p := gen.ListStatisticsTasksParams{From: at(q.from), To: at(1000), Metric: metric}
		if q.groupBy != "" {
			p.GroupBy = &q.groupBy
		}
		if q.account != "" {
			p.Account = &q.account
		}
		for v, field := range map[string]**string{key: &p.Key, reason: &p.Reason, check: &p.Check} {
			if v != "" {
				*field = &v
			}
		}
		l := w.list(p)
		if metric != gen.StatisticsMetricRounds {
			var sum int64
			for _, item := range l.Items {
				sum += item.Count
			}
			if sum != l.Total {
				t.Errorf("%s: the items add up to %d, total %d", metric, sum, l.Total)
			}
		}
		return l.Total
	}
	for _, q := range []query{
		{},
		{account: "a"},
		{account: "b"},
		{groupBy: gen.StatisticsGroupByModel},
		{groupBy: gen.StatisticsGroupByProject},
		{groupBy: gen.StatisticsGroupByAgentType},
	} {
		got := w.statistics(q)
		check := func(name string, want int64, metric gen.StatisticsMetric, key, reason, checkName string) {
			if n := list(q, metric, key, reason, checkName); n != want {
				t.Errorf("%+v %s: list %d, report %d", q, name, n, want)
			}
		}
		numbers := func(name, key string, n gen.StatisticsNumbers) {
			check(name+" returns", n.Returns.Total, gen.StatisticsMetricReturned, key, "", "")
			for reason, want := range map[string]int64{
				"finding": n.Returns.Finding, "red_check": n.Returns.RedCheck, "conflict": n.Returns.Conflict,
				"other": n.Returns.Other, "not_recorded": n.Returns.NotRecorded,
			} {
				check(name+" "+reason, want, gen.StatisticsMetricReturned, key, reason, "")
			}
			check(name+" not passed", n.FirstPass.Cases-n.FirstPass.Passed, gen.StatisticsMetricNotFirstPass, key, "", "")
			check(name+" failed", n.FailedRuns, gen.StatisticsMetricFailed, key, "", "")
			check(name+" repeated", n.Repeated.Total.Runs, gen.StatisticsMetricRepeated, key, "", "")
			check(name+" another round", n.Repeated.AnotherRound.Runs, gen.StatisticsMetricRepeated, key, "another_round", "")
			check(name+" after failure", n.Repeated.AfterFailure.Runs, gen.StatisticsMetricRepeated, key, "after_failure", "")
			if n.Rounds != nil {
				check(name+" rounds", n.Rounds.Tasks, gen.StatisticsMetricRounds, key, "", "")
				check(name+" one round", n.Rounds.FirstPass, gen.StatisticsMetricRounds, key, "first_pass", "")
			}
		}
		numbers("totals", "", got.Totals)
		for _, g := range got.Groups {
			numbers(g.Key, g.Key, gen.StatisticsNumbers{
				Returns: g.Returns, FirstPass: g.FirstPass, Rounds: g.Rounds, FailedRuns: g.FailedRuns, Repeated: g.Repeated,
			})
		}
		for _, f := range got.Failures.ByReason {
			check("failure "+string(f.Reason), f.Runs, gen.StatisticsMetricFailed, "", string(f.Reason), "")
		}
		for _, c := range got.Checks {
			if c.Failed > 0 {
				check("check failed "+c.Name, c.Failed, gen.StatisticsMetricCheckFailed, "", "", c.Name)
			}
			if c.PassedOnRepeat > 0 {
				check("check repeated "+c.Name, c.PassedOnRepeat, gen.StatisticsMetricCheckRepeated, "", "", c.Name)
			}
		}
		if got.Findings != nil {
			check("findings", got.Findings.Filed, gen.StatisticsMetricFinding, "", "", "")
			check("rejected", got.Findings.Rejected.Total, gen.StatisticsMetricFinding, "", "rejected", "")
		}
	}
}

func TestStatisticsErrors(t *testing.T) {
	w := newStats(t)
	field := func(err error) string {
		var pe *problem.Error
		if !errors.As(err, &pe) || len(pe.Fields) != 1 {
			t.Fatalf("got %v", err)
		}
		return pe.Fields[0].Field
	}
	_, err := w.handlers(at(0)).GetRunStatistics(t.Context(), gen.GetRunStatisticsRequestObject{
		Params: gen.GetRunStatisticsParams{From: t0, To: t0.AddDate(0, 0, 367)},
	})
	if got := field(err); got != "from" {
		t.Errorf("a long range: %s", got)
	}
	reason := "finding"
	_, err = w.handlers(at(0)).ListStatisticsTasks(t.Context(), gen.ListStatisticsTasksRequestObject{
		Params: gen.ListStatisticsTasksParams{From: at(0), To: at(1), Metric: gen.StatisticsMetricFailed, Reason: &reason},
	})
	if got := field(err); got != "reason" {
		t.Errorf("a reason of another metric: %s", got)
	}
	// An empty range answers with empty lists.
	got := w.statistics(query{})
	if got.Groups == nil || got.Checks == nil || got.Failures.ByReason == nil || got.Failures.ByRunner == nil || got.Totals.Rounds == nil {
		t.Errorf("an empty range: %+v", got)
	}
}
