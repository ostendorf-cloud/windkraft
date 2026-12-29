// SPDX-License-Identifier: Elastic-2.0

// The statistics of returns, rounds, failures, repeats and findings. Both the
// report and the list of the tasks behind a number read the same cases, so a
// number and its list cannot differ.

package activity

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

const (
	// fewCases is the number of cases a share, a median and a slowest tenth
	// need. With fewer they are null and only the counts are shown.
	fewCases = 10
	// maxStatisticsChecks bounds the checks of the report.
	maxStatisticsChecks = 20
	// maxStatisticsTasks bounds the tasks of a list.
	maxStatisticsTasks = 200
	// noKey is the group of a case that has no value of the split.
	noKey = "@none"
)

// The reasons a list takes beside the values of the contract.
const (
	repeatAnotherRound = "another_round"
	repeatAfterFailure = "after_failure"
	roundsFirstPass    = "first_pass"
	findingOpen        = "open"
	findingDone        = "done"
	findingRejected    = "rejected"
	notRecorded        = "not_recorded"
)

// caseKind is what a case is one of.
type caseKind int

const (
	caseReturn caseKind = iota
	caseAutomatic
	caseFirstResult
	caseRounds
	caseRun
	caseCheckFailed
	caseCheckRepeated
	caseFinding
)

// taskRef is what a list shows of a task.
type taskRef struct {
	id          uuid.UUID
	number      int64
	title       string
	state       string
	projectID   uuid.UUID
	projectName string
	// cancelReason is why a canceled task was canceled, empty without one.
	cancelReason string
}

// dims are what a case can be split and filtered by. All but the project come
// from a run and are empty without one.
type dims struct {
	stepKey, stepName string
	agentType, model  string
	account           string
	runnerID          uuid.UUID
	runnerName        string
}

// dimsOf are the dimensions of a run, with the step of the run.
func dimsOf(r *taskRun) dims {
	if r == nil {
		return dims{}
	}
	return dims{
		stepKey: r.stepKey, stepName: r.stepName, agentType: r.agentType, model: r.model,
		account: r.account, runnerID: r.runnerID, runnerName: r.runnerName,
	}
}

// statisticsCase is one thing the statistics count.
type statisticsCase struct {
	kind caseKind
	task *taskRef
	at   time.Time
	dims dims
	// reason is the reason of a return, the failure of a run, the reason of a
	// rejection, or the name of a check.
	reason string
	// passed marks a first result that was no return.
	passed bool
	// rounds are those of a done task.
	rounds int
	// repeat says after what a run repeated, empty for the first run of a step.
	repeat   string
	seconds  float64
	hasUsage bool
	cost     int64
	tokens   Tokens
	// blocked marks a run with the outcome blocked.
	blocked bool
}

// group returns the key and the label of a case in the split.
func (c statisticsCase) group(by gen.StatisticsGroupBy) (key, label string) {
	switch by {
	case gen.StatisticsGroupByProject:
		return c.task.projectID.String(), c.task.projectName
	case gen.StatisticsGroupByAgentType:
		key = c.dims.agentType
		label = key
	case gen.StatisticsGroupByModel:
		key = c.dims.model
		label = key
	case gen.StatisticsGroupByStep:
		key, label = c.dims.stepKey, c.dims.stepName
	}
	if key == "" {
		return noKey, ""
	}
	return key, label
}

// statisticsQuery is what both operations of the statistics take.
type statisticsQuery struct {
	from, to time.Time
	groupBy  gen.StatisticsGroupBy
	filter   Filter
}

// checkRange applies the bounds of the reports to a range without buckets.
func checkRange(from, to time.Time) error {
	switch {
	case !from.Before(to):
		return fmt.Errorf("%w: from is not before to", errInvalid)
	case to.Sub(from) > maxRange:
		return fmt.Errorf("%w: the range is longer than %d days", errInvalid, int(maxRange/(24*time.Hour)))
	}
	return nil
}

func (q statisticsQuery) in(at time.Time) bool { return !at.Before(q.from) && at.Before(q.to) }

// matches applies the account and the runner filter. The project filter is
// part of the queries.
func (q statisticsQuery) matches(d dims) bool {
	return (q.filter.Account == nil || d.account == *q.filter.Account) &&
		(q.filter.RunnerID == nil || d.runnerID == *q.filter.RunnerID)
}

// findingsFilterable says whether findings can be shown: a filed task has no
// account and no runner.
func (q statisticsQuery) findingsFilterable() bool {
	return q.filter.Account == nil && q.filter.RunnerID == nil
}

// taskHistory is a task with its past.
type taskHistory struct {
	automatic []statisticsCase
	taskRef
	history
	createdBy string
	doneAt    *time.Time
}

// histories loads tasks with their whole results and runs.
func (s *Store) histories(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]*taskHistory, error) {
	out := map[uuid.UUID]*taskHistory{}
	if len(ids) == 0 {
		return out, nil
	}
	facts, err := s.q.ListStatisticsTaskFacts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the tasks of the statistics: %w", err)
	}
	cache := map[uuid.UUID][]gen.Step{}
	for _, f := range facts {
		t := &taskHistory{
			taskRef:   taskRef{id: f.ID, number: f.Number, title: f.Title, state: f.State, projectID: f.ProjectID, projectName: f.ProjectName},
			createdBy: f.CreatedBy,
		}
		if f.CancelReason != nil {
			t.cancelReason = *f.CancelReason
		}
		if f.State == engine.StateDone {
			t.doneAt = &f.StateChangedAt
		}
		if f.RevisionID != nil {
			if t.steps, err = s.steps(ctx, cache, *f.RevisionID); err != nil {
				return nil, err
			}
		}
		out[f.ID] = t
	}
	results, err := s.q.ListStatisticsResults(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the results: %w", err)
	}
	for _, r := range results {
		if t := out[r.TaskID]; t != nil {
			if r.Automatic {
				t.automatic = append(t.automatic, statisticsCase{kind: caseAutomatic, at: r.CreatedAt, dims: dims{stepKey: r.StepKey, stepName: r.StepName}})
				continue
			}
			t.results = append(t.results, result{
				id: r.ID, stepKey: r.StepKey, stepName: r.StepName, outcome: r.Outcome, reason: r.ReturnReason, at: r.CreatedAt, body: r.Body,
			})
		}
	}
	runs, err := s.q.ListStatisticsRuns(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the runs: %w", err)
	}
	for _, r := range runs {
		if t := out[r.TaskID]; t != nil {
			t.runs = append(t.runs, taskRun{
				stepKey: r.StepKey, stepName: r.StepName, agentType: r.AgentType, model: r.Model, account: r.Account,
				runnerID: r.RunnerID, runnerName: r.RunnerName, state: r.State, outcome: r.Outcome, failure: r.Failure,
				createdAt: r.CreatedAt, startedAt: r.StartedAt, endedAt: r.EndedAt, hasUsage: r.HasUsage, costMicros: r.CostMicros,
				tokens: Tokens{Input: r.InputTokens, Output: r.OutputTokens, CacheRead: r.CacheReadTokens, CacheCreation: r.CacheCreationTokens},
			})
		}
	}
	return out, nil
}

// cases collects everything the statistics of a query count.
func (s *Store) cases(ctx context.Context, q statisticsQuery) ([]statisticsCase, error) {
	out, _, err := s.collect(ctx, q)
	return out, err
}

// collect is cases with the tasks it read.
func (s *Store) collect(ctx context.Context, q statisticsQuery) ([]statisticsCase, map[uuid.UUID]*taskHistory, error) {
	ids, err := s.q.ListStatisticsTaskIDs(ctx, sqlcgen.ListStatisticsTaskIDsParams{ProjectID: q.filter.ProjectID, RangeStart: q.from, RangeEnd: q.to})
	if err != nil {
		return nil, nil, fmt.Errorf("list the tasks of the range: %w", err)
	}
	tasks, err := s.histories(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	var out []statisticsCase
	for _, t := range tasks {
		out = append(out, t.cases(q)...)
	}

	checks, err := s.q.ListStatisticsChecks(ctx, sqlcgen.ListStatisticsChecksParams{RangeStart: q.from, RangeEnd: q.to, ProjectID: q.filter.ProjectID})
	if err != nil {
		return nil, nil, fmt.Errorf("list the finished checks: %w", err)
	}
	for _, c := range checks {
		t := tasks[c.TaskID]
		if t == nil {
			continue
		}
		// A check looks at the work of the newest run before it.
		steps := make([]string, 0, len(t.runs))
		for _, r := range t.runs {
			steps = append(steps, r.stepKey)
		}
		d := dimsOf(workRun(t.runs, steps, c.FinishedAt))
		d.stepKey, d.stepName = c.StepKey, c.StepKey
		if !q.matches(d) {
			continue
		}
		detail := wire.ParseCheckDetail(c.Detail)
		for _, name := range detail.Red {
			out = append(out, statisticsCase{kind: caseCheckFailed, task: &t.taskRef, at: c.FinishedAt, dims: d, reason: name})
		}
		for _, name := range detail.Repeated {
			out = append(out, statisticsCase{kind: caseCheckRepeated, task: &t.taskRef, at: c.FinishedAt, dims: d, reason: name})
		}
	}

	if !q.findingsFilterable() {
		return out, tasks, nil
	}
	findings, err := s.q.ListStatisticsFindings(ctx, sqlcgen.ListStatisticsFindingsParams{RangeStart: q.from, RangeEnd: q.to, ProjectID: q.filter.ProjectID})
	if err != nil {
		return nil, nil, fmt.Errorf("list the filed tasks: %w", err)
	}
	for _, f := range findings {
		reason := ""
		if f.State == engine.StateCanceled {
			reason = notRecorded
			if f.CancelReason != nil {
				reason = *f.CancelReason
			}
		}
		out = append(out, statisticsCase{
			kind: caseFinding, at: f.CreatedAt, reason: reason,
			task: &taskRef{id: f.ID, number: f.Number, title: f.Title, state: f.State, projectID: f.ProjectID, projectName: f.ProjectName},
		})
	}
	return out, tasks, nil
}

// cases are the returns, first results, rounds and runs of one task.
func (t *taskHistory) cases(q statisticsQuery) []statisticsCase {
	var out []statisticsCase
	add := func(c statisticsCase) {
		if q.in(c.at) && q.matches(c.dims) {
			c.task = &t.taskRef
			out = append(out, c)
		}
	}
	for _, c := range t.automatic {
		add(c)
	}
	returns := t.returns()
	for _, r := range returns {
		// The split by step names the step that sent the task back.
		d := dimsOf(r.work)
		d.stepKey, d.stepName = r.stepKey, r.stepName
		add(statisticsCase{kind: caseReturn, at: r.at, dims: d, reason: string(r.why)})
	}
	first := t.firstResults()
	for _, r := range first {
		d := dimsOf(r.work)
		d.stepKey, d.stepName = r.stepKey, r.stepName
		add(statisticsCase{kind: caseFirstResult, at: r.at, dims: d, passed: r.passed})
	}
	if t.doneAt != nil && len(first) > 0 {
		d := dimsOf(first[0].work)
		d.stepKey, d.stepName = "", ""
		add(statisticsCase{kind: caseRounds, at: *t.doneAt, dims: d, rounds: 1 + len(returns)})
	}
	// The usage reports count failed or repeated runs by the same rule: see the
	// query FailedOrRepeatedRuns in internal/db/queries/usage.sql and change
	// one only with the other.
	previous := map[string]taskRun{}
	for _, r := range t.runs {
		before, repeated := previous[r.stepKey]
		previous[r.stepKey] = r
		if r.endedAt == nil {
			continue
		}
		c := statisticsCase{
			kind: caseRun, at: *r.endedAt, dims: dimsOf(&r), hasUsage: r.hasUsage, cost: r.costMicros,
			tokens: r.tokens, blocked: r.outcome == workflow.BlockedOutcome,
		}
		if r.startedAt != nil {
			c.seconds = r.endedAt.Sub(*r.startedAt).Seconds()
		}
		switch r.state {
		case "succeeded":
		case "failed":
			c.reason = cmp.Or(r.failure, string(gen.FailureReasonUnknown))
		default:
			c.reason = r.state // stopped or lost
		}
		if repeated {
			c.repeat = repeatAnotherRound
			if before.state != "succeeded" || before.outcome == workflow.BlockedOutcome {
				c.repeat = repeatAfterFailure
			}
		}
		add(c)
	}
	return out
}

// share is n of the cases, or nil when there are too few.
func share(n, of float64, cases int64) *float64 {
	if cases < fewCases || of <= 0 {
		return nil
	}
	v := n / of
	return &v
}

// repeatSums adds up repeated runs.
type repeatSums struct {
	runs, withUsage, cost int64
	seconds               float64
}

func (r *repeatSums) add(c statisticsCase) {
	r.runs++
	r.seconds += c.seconds
	if c.hasUsage {
		r.withUsage++
		r.cost += c.cost
	}
}

// of puts the sums in relation to all runs.
func (r repeatSums) of(all repeatSums) gen.RepeatCost {
	return gen.RepeatCost{
		Runs: r.runs, RunSeconds: r.seconds, RunSecondsShare: share(r.seconds, all.seconds, all.runs),
		RunsWithUsage: r.withUsage, CostUsd: float64(r.cost) / 1e6, CostShare: share(float64(r.cost), float64(all.cost), all.withUsage),
	}
}

// numbers sums up cases into one set of numbers. withRounds is false for a
// group of the split by step, which has none.
func numbers(cases []statisticsCase, withRounds bool) gen.StatisticsNumbers {
	out := gen.StatisticsNumbers{AutomaticReturns: new(int)}
	var all, another, failure, repeated repeatSums
	var rounds []int
	var single int64
	for _, c := range cases {
		switch c.kind {
		case caseAutomatic:
			*out.AutomaticReturns++
		case caseReturn:
			out.Returns.Total++
			switch gen.ReturnReason(c.reason) {
			case gen.ReturnReasonFinding:
				out.Returns.Finding++
			case gen.ReturnReasonRedCheck:
				out.Returns.RedCheck++
			case gen.ReturnReasonConflict:
				out.Returns.Conflict++
			case gen.ReturnReasonNotRecorded:
				out.Returns.NotRecorded++
			case gen.ReturnReasonOther:
				out.Returns.Other++
			}
		case caseFirstResult:
			out.FirstPass.Cases++
			if c.passed {
				out.FirstPass.Passed++
			}
		case caseRounds:
			rounds = append(rounds, c.rounds)
			if c.rounds == 1 {
				single++
			}
		case caseRun:
			all.add(c)
			if c.reason != "" {
				out.FailedRuns++
			}
			if c.repeat != "" {
				repeated.add(c)
			}
			switch c.repeat {
			case repeatAnotherRound:
				another.add(c)
			case repeatAfterFailure:
				failure.add(c)
			}
		case caseCheckFailed, caseCheckRepeated, caseFinding:
		}
	}
	out.FirstPass.Share = share(float64(out.FirstPass.Passed), float64(out.FirstPass.Cases), out.FirstPass.Cases)
	out.Runs, out.RunsWithUsage = all.runs, all.withUsage
	out.FailedShare = share(float64(out.FailedRuns), float64(all.runs), all.runs)
	out.Repeated = gen.RepeatCosts{Total: repeated.of(all), AnotherRound: another.of(all), AfterFailure: failure.of(all)}
	if withRounds {
		tasks := int64(len(rounds))
		sum := gen.TaskRoundSummary{Tasks: tasks, FirstPass: single, FirstPassShare: share(float64(single), float64(tasks), tasks)}
		if tasks >= fewCases {
			slices.Sort(rounds)
			m, p := medianRounds(rounds), slowestRounds(rounds)
			sum.Median, sum.SlowestTenth = &m, &p
		}
		out.Rounds = &sum
	}
	return out
}

// Statistics reports the returns, rounds, failures, repeats and findings of a
// range.
func (s *Store) Statistics(ctx context.Context, q statisticsQuery) (gen.RunStatistics, error) {
	cases, err := s.cases(ctx, q)
	if err != nil {
		return gen.RunStatistics{}, err
	}
	out := gen.RunStatistics{
		From: q.from, To: q.to, GroupBy: q.groupBy, Totals: numbers(cases, true),
		Checks: []gen.CheckCount{},
	}
	out.Failures.ByReason, out.Failures.ByRunner = []gen.FailureReasonCount{}, []gen.FailureRunnerCount{}
	out.Groups = groups(cases, q.groupBy)

	reasons := map[string]int64{}
	runners := map[uuid.UUID]*gen.FailureRunnerCount{}
	checks := map[string]*gen.CheckCount{}
	var findings gen.FindingCounts
	for _, c := range cases {
		switch c.kind {
		case caseRun:
			if c.reason == "" {
				continue
			}
			reasons[c.reason]++
			r := runners[c.dims.runnerID]
			if r == nil {
				r = &gen.FailureRunnerCount{RunnerId: c.dims.runnerID, Name: c.dims.runnerName}
				runners[c.dims.runnerID] = r
			}
			r.Runs++
		case caseCheckFailed, caseCheckRepeated:
			n := checks[c.reason]
			if n == nil {
				n = &gen.CheckCount{Name: c.reason}
				checks[c.reason] = n
			}
			if c.kind == caseCheckFailed {
				n.Failed++
			} else {
				n.PassedOnRepeat++
			}
		case caseFinding:
			findings.Filed++
			switch {
			case c.task.state == engine.StateDone:
				findings.Done++
			case c.task.state != engine.StateCanceled:
				findings.Open++
			default:
				findings.Rejected.Total++
				switch c.reason {
				case string(gen.CancelReasonDuplicate):
					findings.Rejected.Duplicate++
				case string(gen.CancelReasonNotWanted):
					findings.Rejected.NotWanted++
				default:
					findings.Rejected.NotRecorded++
				}
			}
		case caseAutomatic, caseReturn, caseFirstResult, caseRounds:
		}
	}
	for reason, n := range reasons {
		out.Failures.ByReason = append(out.Failures.ByReason, gen.FailureReasonCount{Reason: gen.FailureReason(reason), Runs: n})
	}
	slices.SortFunc(out.Failures.ByReason, func(a, b gen.FailureReasonCount) int {
		return cmp.Or(cmp.Compare(b.Runs, a.Runs), cmp.Compare(a.Reason, b.Reason))
	})
	for _, r := range runners {
		out.Failures.ByRunner = append(out.Failures.ByRunner, *r)
	}
	slices.SortFunc(out.Failures.ByRunner, func(a, b gen.FailureRunnerCount) int {
		return cmp.Or(cmp.Compare(b.Runs, a.Runs), cmp.Compare(a.Name, b.Name), cmp.Compare(a.RunnerId.String(), b.RunnerId.String()))
	})
	for _, c := range checks {
		out.Checks = append(out.Checks, *c)
	}
	slices.SortFunc(out.Checks, func(a, b gen.CheckCount) int {
		return cmp.Or(cmp.Compare(b.Failed+b.PassedOnRepeat, a.Failed+a.PassedOnRepeat), cmp.Compare(b.Failed, a.Failed), cmp.Compare(a.Name, b.Name))
	})
	out.Checks = out.Checks[:min(len(out.Checks), maxStatisticsChecks)]
	if q.findingsFilterable() {
		findings.RejectedShare = share(float64(findings.Rejected.Total), float64(findings.Done+findings.Rejected.Total), findings.Done+findings.Rejected.Total)
		out.Findings = &findings
	}
	return out, nil
}

// groups splits the cases of returns, first results, rounds and runs, in the
// order of the labels.
func groups(cases []statisticsCase, by gen.StatisticsGroupBy) []gen.StatisticsGroup {
	byKey := map[string][]statisticsCase{}
	labels, labeled := map[string]string{}, map[string]time.Time{}
	for _, c := range cases {
		switch c.kind {
		case caseAutomatic:
			// No model or agent was involved.
			if by != gen.StatisticsGroupByProject && by != gen.StatisticsGroupByStep {
				continue
			}
		case caseReturn, caseFirstResult, caseRun:
		case caseRounds:
			// A task has no single step.
			if by == gen.StatisticsGroupByStep {
				continue
			}
		case caseCheckFailed, caseCheckRepeated, caseFinding:
			continue
		}
		key, label := c.group(by)
		byKey[key] = append(byKey[key], c)
		// A step or a project can be renamed: the newest name counts.
		if at, ok := labeled[key]; !ok || c.at.After(at) {
			labels[key], labeled[key] = label, c.at
		}
	}
	out := []gen.StatisticsGroup{}
	for key, own := range byKey {
		n := numbers(own, by != gen.StatisticsGroupByStep)
		out = append(out, gen.StatisticsGroup{
			Key: key, Label: labels[key], AutomaticReturns: n.AutomaticReturns, Returns: n.Returns, FirstPass: n.FirstPass, Rounds: n.Rounds, Runs: n.Runs,
			RunsWithUsage: n.RunsWithUsage, FailedRuns: n.FailedRuns, FailedShare: n.FailedShare, Repeated: n.Repeated,
		})
	}
	slices.SortFunc(out, func(a, b gen.StatisticsGroup) int {
		return cmp.Or(cmp.Compare(a.Label, b.Label), cmp.Compare(a.Key, b.Key))
	})
	return out
}

// behind reports whether a case is one of the number a list asks for.
func behind(c statisticsCase, metric gen.StatisticsMetric, reason, check string) bool {
	switch metric {
	case gen.StatisticsMetricReturned:
		return c.kind == caseReturn && (reason == "" || c.reason == reason)
	case gen.StatisticsMetricNotFirstPass:
		return c.kind == caseFirstResult && !c.passed
	case gen.StatisticsMetricRounds:
		return c.kind == caseRounds && (reason == "" || c.rounds == 1)
	case gen.StatisticsMetricFailed:
		return c.kind == caseRun && c.reason != "" && (reason == "" || c.reason == reason)
	case gen.StatisticsMetricRepeated:
		return c.kind == caseRun && c.repeat != "" && (reason == "" || c.repeat == reason)
	case gen.StatisticsMetricCheckFailed:
		return c.kind == caseCheckFailed && (check == "" || c.reason == check)
	case gen.StatisticsMetricCheckRepeated:
		return c.kind == caseCheckRepeated && (check == "" || c.reason == check)
	case gen.StatisticsMetricFinding:
		if c.kind != caseFinding {
			return false
		}
		switch reason {
		case "":
			return true
		case findingOpen:
			return c.task.state != engine.StateDone && c.task.state != engine.StateCanceled
		case findingDone:
			return c.task.state == engine.StateDone
		case findingRejected:
			return c.task.state == engine.StateCanceled
		}
		return c.reason == reason
	}
	return false
}

// StatisticsTasks lists the tasks behind one number of the statistics. key and
// reason and check narrow the number, empty ones do not.
func (s *Store) StatisticsTasks(ctx context.Context, q statisticsQuery, metric gen.StatisticsMetric, key, reason, check string) (gen.StatisticsTaskList, error) {
	cases, err := s.cases(ctx, q)
	if err != nil {
		return gen.StatisticsTaskList{}, err
	}
	out := gen.StatisticsTaskList{Items: []gen.StatisticsTask{}}
	items := map[uuid.UUID]*gen.StatisticsTask{}
	for _, c := range cases {
		if !behind(c, metric, reason, check) {
			continue
		}
		if key != "" {
			if own, _ := c.group(q.groupBy); own != key {
				continue
			}
		}
		out.Total++
		item := items[c.task.id]
		if item == nil {
			item = &gen.StatisticsTask{
				Id: c.task.id, Number: c.task.number, Title: c.task.title, State: gen.TaskState(c.task.state),
				ProjectId: c.task.projectID, ProjectName: c.task.projectName, LastAt: c.at.UTC(),
			}
			items[c.task.id] = item
		}
		if metric == gen.StatisticsMetricRounds {
			item.Count = int64(c.rounds)
		} else {
			item.Count++
		}
		if c.at.After(item.LastAt) {
			item.LastAt = c.at.UTC()
		}
	}
	for _, item := range items {
		out.Items = append(out.Items, *item)
	}
	out.Tasks = int64(len(out.Items))
	slices.SortFunc(out.Items, func(a, b gen.StatisticsTask) int {
		return cmp.Or(b.LastAt.Compare(a.LastAt), cmp.Compare(b.Number, a.Number))
	})
	out.Items = out.Items[:min(len(out.Items), maxStatisticsTasks)]
	return out, nil
}

// Rounds reports the rounds of a task. ok is false for a task that does not
// exist.
func (s *Store) Rounds(ctx context.Context, taskID uuid.UUID) (out gen.TaskRounds, ok bool, err error) {
	tasks, err := s.histories(ctx, []uuid.UUID{taskID})
	if err != nil {
		return out, false, err
	}
	t := tasks[taskID]
	if t == nil {
		return out, false, nil
	}
	out.Returns = []gen.TaskReturn{}
	for _, r := range t.returns() {
		target := r.target
		if i := slices.IndexFunc(t.steps, func(s gen.Step) bool { return s.Key == r.target }); i >= 0 {
			target = t.steps[i].Name
		}
		red := r.redChecks
		if red == nil {
			red = []string{}
		}
		out.Returns = append(out.Returns, gen.TaskReturn{
			At: r.at.UTC(), StepKey: r.stepKey, StepName: r.stepName, TargetStepKey: r.target, TargetStepName: target,
			Reason: r.why, RedChecks: red, CommentId: r.id,
		})
	}
	out.Rounds = int64(1 + len(out.Returns))
	return out, true, nil
}
