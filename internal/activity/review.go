// SPDX-License-Identifier: Elastic-2.0

// The signals and counts of a range for the usage review. They come from the
// cases of the statistics, so the review and the page Activity cannot differ.

package activity

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// Tokens are the four kinds of tokens.
type Tokens struct {
	Input, Output, CacheRead, CacheCreation int64
}

// Total is the sum of the four kinds.
func (t Tokens) Total() int64 { return t.Input + t.Output + t.CacheRead + t.CacheCreation }

func (t *Tokens) add(o Tokens) {
	t.Input += o.Input
	t.Output += o.Output
	t.CacheRead += o.CacheRead
	t.CacheCreation += o.CacheCreation
}

// ReviewTask is a task of a range.
type ReviewTask struct {
	ID           uuid.UUID
	Number       int64
	Title, State string
	// Rounds is 1 plus the returns of the task.
	Rounds int
}

// Signal sums the runs of tasks that show one kind of waste.
type Signal struct {
	Runs       int64
	Tokens     Tokens
	CostMicros int64
	// Accounts and Tasks are the tokens by account and by task.
	Accounts map[string]int64
	Tasks    map[uuid.UUID]int64
}

// CheckTotals are the results of one red check of a range.
type CheckTotals struct{ Failed, PassedOnRepeat int64 }

// Review is what the usage review reads of a range beside the usage report.
type Review struct {
	// Signals are keyed by their id. One run can be in several of them.
	Signals map[string]*Signal
	// Returns counts the returns by reason.
	Returns map[string]int64
	Checks  map[string]*CheckTotals
	// Filed counts the tasks agents filed, FiledBacklog those still in the backlog.
	Filed        gen.FindingCounts
	FiledBacklog int64
	Tasks        map[uuid.UUID]ReviewTask
	// StepTasks counts the tasks that had a run on a step.
	StepTasks map[string]int64
}

// Review returns the signals and counts of the range [from, to). extra names
// further tasks to describe, for example those whose only runs are of a round
// of opinions.
func (s *Store) Review(ctx context.Context, from, to time.Time, extra []uuid.UUID) (Review, error) {
	cases, tasks, err := s.collect(ctx, statisticsQuery{from: from, to: to})
	if err != nil {
		return Review{}, err
	}
	stopped, err := s.q.ListTasksStoppedAtVisitLimit(ctx, sqlcgen.ListTasksStoppedAtVisitLimitParams{
		Code: engine.CodeAttentionPrefix + engine.ReasonVisitLimit, RangeStart: from, RangeEnd: to,
	})
	if err != nil {
		return Review{}, fmt.Errorf("list the tasks stopped at the visit limit: %w", err)
	}
	atLimit := map[uuid.UUID]bool{}
	for _, id := range stopped {
		atLimit[id] = true
	}
	var missing []uuid.UUID
	for _, id := range extra {
		if tasks[id] == nil {
			missing = append(missing, id)
		}
	}
	further, err := s.histories(ctx, missing)
	if err != nil {
		return Review{}, err
	}

	out := Review{
		Signals: map[string]*Signal{}, Returns: map[string]int64{}, Checks: map[string]*CheckTotals{},
		Tasks: map[uuid.UUID]ReviewTask{}, StepTasks: map[string]int64{},
	}
	for _, all := range []map[uuid.UUID]*taskHistory{tasks, further} {
		for id, t := range all {
			out.Tasks[id] = ReviewTask{ID: id, Number: t.number, Title: t.title, State: t.state, Rounds: 1 + len(t.returns())}
		}
	}
	onStep := map[string]map[uuid.UUID]bool{}
	for _, c := range cases {
		switch c.kind {
		case caseReturn:
			out.Returns[c.reason]++
		case caseCheckFailed, caseCheckRepeated:
			n := out.Checks[c.reason]
			if n == nil {
				n = &CheckTotals{}
				out.Checks[c.reason] = n
			}
			if c.kind == caseCheckFailed {
				n.Failed++
			} else {
				n.PassedOnRepeat++
			}
		case caseFinding:
			out.countFiled(c)
		case caseRun:
			step := c.dims.stepKey
			if onStep[step] == nil {
				onStep[step] = map[uuid.UUID]bool{}
			}
			onStep[step][c.task.id] = true
			for _, id := range signalsOf(c, atLimit[c.task.id]) {
				out.signal(id, c)
			}
		case caseAutomatic, caseFirstResult, caseRounds:
		}
	}
	for step, ids := range onStep {
		out.StepTasks[step] = int64(len(ids))
	}
	return out, nil
}

// DoneWait is a task done in a range with the time it waited for a person.
type DoneWait struct {
	ID     uuid.UUID
	Number int64
	Title  string
	// Seconds is the sum of all waits of the task. It means nothing when Known
	// is false: then the waits are not recorded in full.
	Seconds float64
	Known   bool
}

// DoneWaits returns the tasks done in the range [from, to), in the order of
// their numbers, with how long each waited for an answer or an approval.
func (s *Store) DoneWaits(ctx context.Context, from, to, now time.Time) ([]DoneWait, error) {
	recorded, err := s.recordedFrom(ctx, now)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListDoneTaskWaits(ctx, sqlcgen.ListDoneTaskWaitsParams{RecordedFrom: recorded, RangeStart: from, RangeEnd: to})
	if err != nil {
		return nil, fmt.Errorf("list the waits of the done tasks: %w", err)
	}
	out := make([]DoneWait, 0, len(rows))
	for _, r := range rows {
		out = append(out, DoneWait{ID: r.ID, Number: r.Number, Title: r.Title, Seconds: r.Seconds, Known: r.Known})
	}
	return out, nil
}

// signalsOf are the ids of the signals a run of a task is in.
func signalsOf(c statisticsCase, atVisitLimit bool) []string {
	var out []string
	if c.reason != "" {
		out = append(out, "failed:"+c.reason)
	}
	if c.repeat != "" {
		out = append(out, c.repeat+":"+c.dims.stepKey)
	}
	if c.blocked {
		out = append(out, "blocked:"+c.dims.stepKey)
	}
	if c.task.state == engine.StateCanceled {
		out = append(out, "canceled:"+cmp.Or(c.task.cancelReason, notRecorded))
	}
	if atVisitLimit {
		out = append(out, "visit_limit")
	}
	return out
}

func (r *Review) signal(id string, c statisticsCase) {
	n := r.Signals[id]
	if n == nil {
		n = &Signal{Accounts: map[string]int64{}, Tasks: map[uuid.UUID]int64{}}
		r.Signals[id] = n
	}
	n.Runs++
	n.Tokens.add(c.tokens)
	n.CostMicros += c.cost
	if c.dims.account != "" {
		n.Accounts[c.dims.account] += c.tokens.Total()
	}
	n.Tasks[c.task.id] += c.tokens.Total()
}

// countFiled counts a task an agent filed.
func (r *Review) countFiled(c statisticsCase) {
	r.Filed.Filed++
	switch {
	case c.task.state == engine.StateDone:
		r.Filed.Done++
	case c.task.state != engine.StateCanceled:
		r.Filed.Open++
		if c.task.state == engine.StateBacklog {
			r.FiledBacklog++
		}
	default:
		r.Filed.Rejected.Total++
		switch c.reason {
		case string(gen.CancelReasonDuplicate):
			r.Filed.Rejected.Duplicate++
		case string(gen.CancelReasonNotWanted):
			r.Filed.Rejected.NotWanted++
		default:
			r.Filed.Rejected.NotRecorded++
		}
	}
}
