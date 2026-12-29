// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"reflect"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/opinion"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/task"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// The operations the orchestrator may call, by their operationId.
const (
	opCreateTask       = "createTask"
	opCreateComment    = "createComment"
	opUpdateTask       = "updateTask"
	opSetTargetRelease = "setTargetRelease"
	opRespondToTask    = "respondToTask"
	opPassOnTask       = "passOnTask"
	opHoldTask         = "holdTask"
	opEndTaskHold      = "endTaskHold"
	opSetTaskLevel     = "setTaskLevel"
	opCancelTask       = "cancelTask"
	opRetryTask        = "retryTask"
	opMoveTask         = "moveTask"
	opRebindTask       = "rebindTask"
	opStartTaskAnyway  = "startTaskAnyway"
	opStopRun          = "stopRun"
	opDeferTask        = "deferTask"
	opActivateTask     = "activateTask"
	opRequestOpinions  = "requestTaskOpinions"
	opReplaceWorkflow  = "replaceWorkflow"
	opReplaceBudgets   = "replaceBudgets"
	opUpdateProject    = "updateProject"
	opSetPriorityGroup = "setProjectPriorityGroup"
	opReplaceRunner    = "replaceRunner"
	opCreateRule       = "createOrchestratorRule"
	opUpdateRule       = "updateOrchestratorRule"
)

// plan is an action that passed the checks of its fields, with its target
// locked.
type plan struct {
	key    gen.OrchestratorKey
	taskID *uuid.UUID
	// before holds the values from before, for the way back and for the person
	// who reads a proposal.
	before any
	// request replaces the body of the action in the log, when the plan
	// completed it. Accepting then performs what the person saw.
	request any
	// ask leaves the action to a person also when the authority says alone.
	ask     bool
	perform func(ctx context.Context, tx *engine.Tx, actor engine.Actor) (performed, error)
}

// performed is what a performed action gives.
type performed struct {
	status int
	body   any
	// result holds the values after the action.
	result any
	// taskID is the task the action created, ruleID the rule.
	taskID *uuid.UUID
	ruleID *uuid.UUID
	// send sends what follows the commit.
	send func(context.Context) error
	// read reads the body after the commit, when the transaction cannot.
	read func(context.Context) (any, error)
}

type operation struct {
	decode func([]byte) (any, error)
	strict func([]byte) error
	plan   func(g *Gate, ctx context.Context, tx *engine.Tx, a Action) (plan, error)
	// restore reads the request of the log, when the plan stores another form
	// of it than the body. Nil reads it with decode.
	restore func([]byte) (any, error)
}

func decodeAs[T any](raw []byte) (any, error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return v, nil
}

// strictAs reads the body like decodeAs and refuses an unknown field. Only a new
// result is read with it: a stored body stays readable.
func strictAs[T any](raw []byte) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(new(T))
}

func noBody([]byte) (any, error) { return nil, nil }

var operations map[string]operation

// The map is filled here because the plan functions read it through stored.
func init() { //nolint:gochecknoinits // Breaks an initialization cycle; no side effect outside the package.
	operations = map[string]operation{
		opCreateTask:       {decodeAs[gen.TaskCreate], strictAs[gen.TaskCreate], (*Gate).planCreate, nil},
		opCreateComment:    {decodeAs[gen.CommentCreate], strictAs[gen.CommentCreate], (*Gate).planComment, nil},
		opUpdateTask:       {decodeAs[gen.TaskUpdate], strictAs[gen.TaskUpdate], (*Gate).planUpdate, nil},
		opSetTargetRelease: {decodeAs[gen.SetTargetRelease], strictAs[gen.SetTargetRelease], (*Gate).planRelease, nil},
		opRespondToTask:    {decodeAs[gen.HumanResponse], strictAs[gen.HumanResponse], (*Gate).planRespond, nil},
		opPassOnTask:       {decodeAs[gen.TaskPassOn], strictAs[gen.TaskPassOn], (*Gate).planTask, nil},
		opHoldTask:         {decodeAs[gen.TaskHoldCreate], strictAs[gen.TaskHoldCreate], (*Gate).planHold, nil},
		opEndTaskHold:      {noBody, strictAs[struct{}], (*Gate).planEndHold, nil},
		opSetTaskLevel:     {decodeAs[gen.TaskLevelSet], strictAs[gen.TaskLevelSet], (*Gate).planTask, nil},
		opCancelTask:       {decodeAs[gen.TaskCancel], strictAs[gen.TaskCancel], (*Gate).planTask, nil},
		opRetryTask:        {noBody, strictAs[struct{}], (*Gate).planTask, nil},
		opMoveTask:         {decodeAs[gen.TaskMove], strictAs[gen.TaskMove], (*Gate).planTask, nil},
		opRebindTask:       {decodeAs[gen.TaskRebind], strictAs[gen.TaskRebind], (*Gate).planTask, nil},
		opStartTaskAnyway:  {noBody, strictAs[struct{}], (*Gate).planTask, nil},
		opStopRun:          {noBody, strictAs[struct{}], (*Gate).planStop, nil},
		opDeferTask:        {noBody, strictAs[struct{}], (*Gate).planTask, nil},
		opActivateTask:     {noBody, strictAs[struct{}], (*Gate).planTask, nil},
		opRequestOpinions:  {decodeAs[gen.OpinionRoundRequest], strictAs[gen.OpinionRoundRequest], (*Gate).planOpinions, nil},
		opReplaceWorkflow:  {decodeAs[gen.WorkflowReplace], strictAs[gen.WorkflowReplace], (*Gate).planWorkflow, nil},
		opReplaceBudgets:   {decodeAs[[]gen.BudgetUpdate], strictAs[[]gen.BudgetUpdate], (*Gate).planBudgets, nil},
		opCreateRule:       {decodeAs[gen.OrchestratorRuleCreate], strictAs[gen.OrchestratorRuleCreate], (*Gate).planCreateRule, nil},
		opUpdateRule:       {decodeAs[gen.OrchestratorRuleUpdate], strictAs[gen.OrchestratorRuleUpdate], (*Gate).planUpdateRule, nil},
		opUpdateProject:    {decodeAs[gen.ProjectUpdate], strictAs[gen.ProjectUpdate], (*Gate).planProject, nil},
		opSetPriorityGroup: {decodeAs[gen.ProjectPriorityGroup], strictAs[gen.ProjectPriorityGroup], (*Gate).planPriorityGroup, nil},
		opReplaceRunner:    {decodeAs[gen.RunnerWrite], strictAs[gen.RunnerWrite], (*Gate).planRunner, decodeRunnerChange},
	}
}

func (g *Gate) plan(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	op, ok := operations[a.Operation]
	if !ok {
		return plan{}, closed("The orchestrator has no such action.")
	}
	return op.plan(g, ctx, tx, a)
}

func bodyOf[T any](a Action) (T, error) {
	v, ok := a.Body.(T)
	if !ok {
		var zero T
		return zero, problem.Invalid(problem.Field("body", gen.Required))
	}
	return v, nil
}

func lockTask(ctx context.Context, q *sqlcgen.Queries, id *uuid.UUID) (sqlcgen.Task, error) {
	if id == nil {
		return sqlcgen.Task{}, problem.ErrNotFound
	}
	row, err := q.GetTaskForUpdate(ctx, *id)
	if db.IsNoRows(err) {
		return row, problem.ErrNotFound
	}
	if err != nil {
		return row, fmt.Errorf("lock task: %w", err)
	}
	return row, nil
}

type createdResult struct {
	TaskID uuid.UUID `json:"task_id"`
	Number int       `json:"number"`
}

var errCreateFields = closed("A task of the orchestrator takes no ask_level, branch or entry_step_key, and no workflow_id but the one of Concept.")

func (g *Gate) planCreate(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.TaskCreate](a)
	if err != nil {
		return plan{}, err
	}
	// An entry step or another workflow could skip triage and plan.
	if body.AskLevel != nil || body.Branch != nil || body.EntryStepKey != nil {
		return plan{}, errCreateFields
	}
	// The one workflow it may name: a concept, which only a person approves.
	if body.WorkflowId != nil {
		row, err := tx.Queries().GetWorkflow(ctx, *body.WorkflowId)
		if db.IsNoRows(err) {
			return plan{}, errCreateFields
		}
		if err != nil {
			return plan{}, fmt.Errorf("read the workflow: %w", err)
		}
		if row.Builtin == nil || *row.Builtin != workflow.BuiltinConcept {
			return plan{}, errCreateFields
		}
	}
	return plan{key: gen.KeyTasks, perform: func(ctx context.Context, tx *engine.Tx, actor engine.Actor) (performed, error) {
		out, err := task.CreateAndLoad(ctx, tx, actor, body)
		if err != nil {
			return performed{}, err
		}
		id := out.Id
		return performed{status: http.StatusCreated, body: out, result: createdResult{TaskID: id, Number: out.Number}, taskID: &id}, nil
	}}, nil
}

func (g *Gate) planComment(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.CommentCreate](a)
	if err != nil {
		return plan{}, err
	}
	row, err := lockTask(ctx, tx.Queries(), a.TaskID)
	if err != nil {
		return plan{}, err
	}
	return plan{key: gen.KeyTasks, taskID: &row.ID, perform: func(ctx context.Context, tx *engine.Tx, actor engine.Actor) (performed, error) {
		out, err := task.Comment(ctx, tx, actor, row.ID, body.Body)
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusCreated, body: out}, nil
	}}, nil
}

// fieldValues are the fields of a task an update changes. A field that stays is
// nil.
type fieldValues struct {
	Title           *string         `json:"title,omitempty"`
	Description     *string         `json:"description,omitempty"`
	Priority        *gen.Priority   `json:"priority,omitempty"`
	BlockedBy       *[]uuid.UUID    `json:"blocked_by,omitempty"`
	EffectiveTokens *int64          `json:"effective_tokens,omitempty"`
	Limits          *gen.TaskLimits `json:"limits,omitempty"`
}

// valuesOf reads the current values of the fields the update names.
func valuesOf(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, b gen.TaskUpdate) (fieldValues, error) {
	var out fieldValues
	if b.Title != nil {
		out.Title = &row.Title
	}
	if b.Description != nil {
		out.Description = &row.Description
	}
	if b.Priority != nil {
		p := gen.Priority(row.Priority)
		out.Priority = &p
	}
	if b.BlockedBy != nil {
		ids, err := q.ListDependencyIDs(ctx, row.ID)
		if err != nil {
			return out, fmt.Errorf("list dependencies: %w", err)
		}
		ids = task.SortedIDs(ids)
		out.BlockedBy = &ids
	}
	if b.Limits != nil {
		l := usagestore.LimitsToAPI(ownLimits(row))
		defaults, err := q.GetSettings(ctx)
		if err != nil {
			return out, fmt.Errorf("read token defaults: %w", err)
		}
		out.EffectiveTokens, err = workflow.TaskAllowance(ctx, q, row, defaults)
		if err != nil {
			return out, err
		}
		if l.Tokens == nil {
			l.Tokens = json.RawMessage("null")
		}
		out.Limits = &l
	}
	return out, nil
}

func ownLimits(row sqlcgen.Task) usagestore.Limits {
	return usagestore.Limits{Tokens: row.LimitTokens, CostMicros: row.LimitCostMicros, Runs: row.LimitRuns, RunSeconds: row.LimitRunSeconds}
}

func finished(state string) bool { return state == engine.StateDone || state == engine.StateCanceled }

func (g *Gate) planUpdate(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.TaskUpdate](a)
	if err != nil {
		return plan{}, err
	}
	if body.AskLevel != nil || body.Branch != nil {
		return plan{}, closed("The orchestrator changes no ask_level and no branch.")
	}
	q := tx.Queries()
	row, err := lockTask(ctx, q, a.TaskID)
	if err != nil {
		return plan{}, err
	}
	if finished(row.State) {
		return plan{}, problem.InvalidState("A finished task cannot change")
	}
	key := gen.KeyTasks
	if body.Limits != nil {
		if body.Title != nil || body.Description != nil || body.Priority != nil || body.BlockedBy != nil {
			return plan{}, closed("Send limits alone: one request is one action.")
		}
		key = gen.KeyLimits
		if err := checkRaise(ctx, q, row, *body.Limits); err != nil {
			return plan{}, err
		}
	}
	before, err := valuesOf(ctx, q, row, body)
	if err != nil {
		return plan{}, err
	}
	return plan{key: key, taskID: &row.ID, before: before, perform: func(ctx context.Context, tx *engine.Tx, actor engine.Actor) (performed, error) {
		out, err := task.Update(ctx, tx, actor, row.ID, body)
		if err != nil {
			return performed{}, err
		}
		after, err := tx.Queries().GetTask(ctx, row.ID)
		if err != nil {
			return performed{}, fmt.Errorf("read task: %w", err)
		}
		result, err := valuesOf(ctx, tx.Queries(), after, body)
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusOK, body: out, result: result}, nil
	}}, nil
}

// compare says how a limit changes: 1 when it gets higher or disappears, -1
// when it gets lower or appears, 0 when it stays. Nil is no limit.
func compare[T int32 | int64](from, to *T) int {
	switch {
	case from == nil && to == nil:
		return 0
	case from == nil:
		return -1
	case to == nil || *to > *from:
		return 1
	case *to < *from:
		return -1
	}
	return 0
}

// raises reports whether at least one value is raised and none is lowered.
func raises(changes ...int) bool {
	return slices.Contains(changes, 1) && !slices.Contains(changes, -1)
}

// checkRaise refuses a change of limits that is no raise of the limits in
// effect, the default of the settings counted in.
func checkRaise(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task, to gen.TaskLimits) error {
	if fields := usagestore.ValidateLimits("limits", to); len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	s, err := q.GetSettings(ctx)
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	def := usagestore.Limits{CostMicros: s.TaskLimitCostMicros, Runs: s.TaskLimitRuns, RunSeconds: s.TaskLimitRunSeconds}
	old := usagestore.Effective(ownLimits(row), def)
	next := usagestore.Effective(usagestore.LimitsFromAPI(to), def)
	old.Tokens, err = workflow.TaskAllowance(ctx, q, row, s)
	if err != nil {
		return err
	}
	if len(to.Tokens) > 0 {
		row.LimitTokens = next.Tokens
	}
	next.Tokens, err = workflow.TaskAllowance(ctx, q, row, s)
	if err != nil {
		return err
	}
	if old.Tokens != nil && *old.Tokens == 0 {
		old.Tokens = nil
	}
	if next.Tokens != nil && *next.Tokens == 0 {
		next.Tokens = nil
	}
	if !raises(compare(old.Tokens, next.Tokens), compare(old.CostMicros, next.CostMicros), compare(old.Runs, next.Runs), compare(old.RunSeconds, next.RunSeconds)) {
		return closed("The orchestrator only raises or removes a limit.")
	}
	return nil
}

type releaseValue struct {
	ID            uuid.UUID `json:"id"`
	TargetRelease *string   `json:"target_release"`
}

type releaseValues struct {
	Tasks []releaseValue `json:"tasks"`
}

func releasesOf(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (releaseValues, error) {
	rows, err := q.ListTasksByIDs(ctx, ids)
	if err != nil {
		return releaseValues{}, fmt.Errorf("list tasks: %w", err)
	}
	var out releaseValues
	for _, r := range rows {
		out.Tasks = append(out.Tasks, releaseValue{ID: r.ID, TargetRelease: r.TargetRelease})
	}
	return out, nil
}

func (g *Gate) planRelease(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.SetTargetRelease](a)
	if err != nil {
		return plan{}, err
	}
	ids := task.SortedIDs(body.TaskIds)
	q := tx.Queries()
	locked, err := q.LockTasksForRelease(ctx, ids)
	if err != nil {
		return plan{}, fmt.Errorf("lock tasks: %w", err)
	}
	if len(locked) != len(ids) {
		return plan{}, problem.ErrNotFound
	}
	before, err := releasesOf(ctx, q, ids)
	if err != nil {
		return plan{}, err
	}
	var target *uuid.UUID
	if len(ids) == 1 {
		target = &ids[0]
	}
	var reason *string
	if a.Reason != "" {
		reason = &a.Reason
	}
	return plan{key: gen.KeyTasks, taskID: target, before: before, perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
		// The move is the orchestrator's, also when a person accepted the proposal.
		items, err := task.SetRelease(ctx, tx, engine.Orchestrator(), ids, body.TargetRelease, reason)
		if err != nil {
			return performed{}, err
		}
		after, err := releasesOf(ctx, tx.Queries(), ids)
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusOK, body: gen.TargetReleaseResult{Items: items}, result: after}, nil
	}}, nil
}

// waitValue is the human step an answer of the orchestrator ended.
type waitValue struct {
	StepKey  string        `json:"step_key"`
	StepName string        `json:"step_name"`
	Kind     gen.HumanKind `json:"kind"`
	// Target is the step the way back leads to. Empty when the outcome names
	// none.
	Target string `json:"target"`
}

type answerResult struct {
	Outcome string        `json:"outcome"`
	State   gen.TaskState `json:"state"`
}

// targetOf returns the step the way back of an answer leads to: the one reject
// names for an approval, the one answered leads to for answers.
func targetOf(steps []gen.Step, idx int, createdBy string) string {
	s := steps[idx]
	want := "reject"
	if s.Human != nil && s.Human.Kind == gen.Answers {
		want = "answered"
	}
	for _, o := range s.Outcomes {
		if o.Key == want {
			if next, ok := engine.EffectiveNext(steps, idx, o.To, createdBy); ok && next >= 0 {
				return steps[next].Key
			}
		}
	}
	return ""
}

func (g *Gate) planRespond(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.HumanResponse](a)
	if err != nil {
		return plan{}, err
	}
	if a.TaskID == nil {
		return plan{}, problem.ErrNotFound
	}
	// The key comes from the current step, read under the lock of the task.
	row, snap, steps, err := tx.Snapshot(ctx, *a.TaskID, true)
	if err != nil {
		return plan{}, err
	}
	if snap.State != engine.StateActive || snap.StepStatus == nil || *snap.StepStatus != engine.StatusWaitingForPerson ||
		snap.OpenRequestID == nil || snap.StepKey == nil {
		return plan{}, problem.InvalidState("The task does not wait on a human step")
	}
	if *snap.OpenRequestID != body.RequestId {
		return plan{}, problem.Conflict("The request is not the pending request of the task")
	}
	idx := slices.IndexFunc(steps, func(s gen.Step) bool { return s.Key == *snap.StepKey })
	if idx < 0 {
		return plan{}, problem.InvalidState("The step does not exist any more")
	}
	// No authority reaches a step that only a person answers (decisions/0010).
	if workflow.PersonOnly(steps[idx]) {
		return plan{}, problem.ErrSessionRequired
	}
	key, ok := engine.KeyOfStep(steps[idx])
	if !ok {
		return plan{}, problem.InvalidState("The task does not wait on a human step")
	}
	before := waitValue{StepKey: steps[idx].Key, StepName: steps[idx].Name, Kind: steps[idx].Human.Kind, Target: targetOf(steps, idx, row.CreatedBy)}
	return plan{key: key, taskID: &row.ID, before: before, perform: func(ctx context.Context, tx *engine.Tx, actor engine.Actor) (performed, error) {
		out, err := task.Act(ctx, tx, actor, row.ID, task.PrepareRespond(ctx, body))
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusOK, body: out, result: answerResult{Outcome: body.Outcome, State: out.State}}, nil
	}}, nil
}

// holdValue is the hold an action set or ended.
type holdValue struct {
	Title  string     `json:"title,omitempty"`
	HoldID *uuid.UUID `json:"hold_id,omitempty"`
}

func (g *Gate) planHold(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.TaskHoldCreate](a)
	if err != nil {
		return plan{}, err
	}
	if a.TaskID == nil {
		return plan{}, problem.ErrNotFound
	}
	// A proposal of a hold that cannot be set would only wait to fail.
	row, _, err := tx.CheckHold(ctx, *a.TaskID, body.Reason, body.UntilTaskId)
	if err != nil {
		return plan{}, err
	}
	return plan{key: gen.KeyHold, taskID: &row.ID, before: holdValue{Title: row.Title}, perform: func(ctx context.Context, tx *engine.Tx, actor engine.Actor) (performed, error) {
		out, hold, err := task.Hold(ctx, tx, actor, row.ID, body)
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusOK, body: out, result: holdValue{HoldID: &hold}}, nil
	}}, nil
}

func (g *Gate) planEndHold(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	if a.TaskID == nil {
		return plan{}, problem.ErrNotFound
	}
	hold, err := tx.OpenHold(ctx, *a.TaskID)
	if err != nil {
		return plan{}, err
	}
	row, err := lockTask(ctx, tx.Queries(), a.TaskID)
	if err != nil {
		return plan{}, err
	}
	if err := checkPersonHold(ctx, tx.Queries(), row.ID); err != nil {
		return plan{}, err
	}
	return plan{key: gen.KeyHold, taskID: &row.ID, before: holdValue{Title: row.Title, HoldID: &hold}, perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
		out, err := task.EndHold(ctx, tx, row.ID, engine.HoldEnded)
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusOK, body: out}, nil
	}}, nil
}

type titleValue struct {
	Title string `json:"title"`
}

// levelValue is the level of the item of a task before an action.
type levelValue struct {
	Title string  `json:"title"`
	Level *string `json:"level"`
}

type levelResult struct {
	State gen.TaskState          `json:"state"`
	Level *gen.NotificationLevel `json:"level"`
}

// errPassesPerson refuses a move that would do what a person decides, under the
// key of the runs.
var errPassesPerson = closed("The move passes a step that a person decides on. Answer that step, or a person moves the task.")

// checkMove refuses a move past a human step: it would be a second action under
// the key of the first.
func checkMove(ctx context.Context, tx *engine.Tx, row sqlcgen.Task, to string) error {
	// Elsewhere the engine refuses every move.
	if row.State != engine.StateNeedsAttention {
		return nil
	}
	_, snap, steps, err := tx.Snapshot(ctx, row.ID, false)
	if err != nil {
		return err
	}
	m := engine.Move{CreatedBy: snap.CreatedBy, Questions: snap.QuestionCount, From: snap.StepKey, To: to}
	if m.PassesPersonOnly(steps) {
		return problem.ErrSessionRequired
	}
	if m.PassesPerson(steps) {
		return errPassesPerson
	}
	return nil
}

// errParkWaiting keeps an item of a person with the person: a park and a start
// would work out anew who acts next.
var errParkWaiting = problem.InvalidState("The item waits for a person, so the orchestrator cannot park it")

// errPersonHold keeps a hold of a person: ending it, or an action that would end
// it, is not the orchestrator's.
var errPersonHold = problem.InvalidState("A person holds this task, so the orchestrator cannot do this until the hold ends")

// errStartOfSource keeps what came from outside text for a person.
var errStartOfSource = problem.InvalidState("Only a person starts this task: it came from a source")

// checkPersonHold refuses while an open hold of a person stands on the locked
// task.
func checkPersonHold(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	held, err := q.HeldByPerson(ctx, id)
	if err != nil {
		return fmt.Errorf("read the hold: %w", err)
	}
	if held {
		return errPersonHold
	}
	return nil
}

// startKey returns the key that decides about a start: what the orchestrator put
// into the backlog is its own work, everything else is a task of others.
func startKey(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Task) (gen.OrchestratorKey, error) {
	if row.BacklogByOrchestrator {
		return gen.KeyTasks, nil
	}
	fromSource, err := q.TaskFromSource(ctx, row.ID)
	if err != nil {
		return "", fmt.Errorf("read where the task came from: %w", err)
	}
	if fromSource {
		return "", errStartOfSource
	}
	return gen.KeyStartOthers, nil
}

// planPark checks that the orchestrator may park the task and returns the key
// that decides. A park that stops a run is no way around the key of the runs.
func planPark(ctx context.Context, tx *engine.Tx, row sqlcgen.Task) (gen.OrchestratorKey, error) {
	_, snap, _, err := tx.Snapshot(ctx, row.ID, false)
	if err != nil {
		return "", err
	}
	if snap.WaitsForPerson() {
		return "", errParkWaiting
	}
	if snap.CurrentRunID == nil {
		return gen.KeyTasks, nil
	}
	stored, err := storedAuthority(ctx, tx.Queries())
	if err != nil {
		return "", err
	}
	return stricterKey(gen.KeyTasks, gen.KeyRuns, stored), nil
}

// backlogResult is what the log keeps of a park or a start: the stay in the
// backlog the action opened or ended, for the way back.
type backlogResult struct {
	State         gen.TaskState `json:"state"`
	BacklogStayID *uuid.UUID    `json:"backlog_stay_id"`
}

// planTask plans the actions on one task that change its place.
func (g *Gate) planTask(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	row, err := lockTask(ctx, tx.Queries(), a.TaskID)
	if err != nil {
		return plan{}, err
	}
	// Each of these would end the hold.
	if a.Operation == opActivateTask || a.Operation == opDeferTask || a.Operation == opCancelTask {
		if err := checkPersonHold(ctx, tx.Queries(), row.ID); err != nil {
			return plan{}, err
		}
	}
	key := gen.KeyRuns
	var prepare task.Prepare
	switch a.Operation {
	case opPassOnTask:
		body, err := bodyOf[gen.TaskPassOn](a)
		if err != nil {
			return plan{}, err
		}
		key = gen.KeyPassOn
		if prepare, err = task.PreparePassOn(ctx, &body); err != nil {
			return plan{}, err
		}
	case opSetTaskLevel:
		body, err := bodyOf[gen.TaskLevelSet](a)
		if err != nil {
			return plan{}, err
		}
		key = gen.KeyPassOn
		if prepare, err = task.PrepareSetLevel(ctx, body); err != nil {
			return plan{}, err
		}
	case opCancelTask:
		// The body is optional.
		body, _ := a.Body.(gen.TaskCancel)
		key = gen.KeyCancel
		if prepare, err = task.PrepareCancel(body.Reason); err != nil {
			return plan{}, err
		}
	case opRetryTask:
		prepare = task.PrepareRetry(ctx)
	case opMoveTask:
		body, err := bodyOf[gen.TaskMove](a)
		if err != nil {
			return plan{}, err
		}
		if err := checkMove(ctx, tx, row, body.StepKey); err != nil {
			return plan{}, err
		}
		prepare = task.PrepareMove(ctx, body)
	case opRebindTask:
		// The body is optional: without it the scheduler chooses the runner.
		body, _ := a.Body.(gen.TaskRebind)
		prepare = task.PrepareRebind(ctx, body.RunnerId)
	case opStartTaskAnyway:
		prepare = task.PrepareStartAnyway(brief.OrchestratorName)
	case opDeferTask:
		if key, err = planPark(ctx, tx, row); err != nil {
			return plan{}, err
		}
		prepare = task.PrepareDefer()
	case opActivateTask:
		if row.State != engine.StateBacklog {
			return plan{}, problem.InvalidState("The task is not in the backlog")
		}
		if key, err = startKey(ctx, tx.Queries(), row); err != nil {
			return plan{}, err
		}
		prepare = task.PrepareActivate()
	}
	// The log shows the level from before and after of the actions that set one.
	levels := a.Operation == opPassOnTask || a.Operation == opSetTaskLevel
	var before any = titleValue{Title: row.Title}
	if levels {
		before = levelValue{Title: row.Title, Level: row.AttentionLevel}
	}
	return plan{key: key, taskID: &row.ID, before: before, perform: func(ctx context.Context, tx *engine.Tx, actor engine.Actor) (performed, error) {
		out, err := task.Act(ctx, tx, actor, row.ID, prepare)
		if err != nil {
			return performed{}, err
		}
		var result any = map[string]gen.TaskState{"state": out.State}
		if levels {
			result = levelResult{State: out.State, Level: out.AttentionLevel}
		}
		if a.Operation == opDeferTask || a.Operation == opActivateTask {
			stay, err := tx.Queries().GetNewestBacklogStay(ctx, row.ID)
			if err != nil {
				return performed{}, fmt.Errorf("read the stay in the backlog: %w", err)
			}
			result = backlogResult{State: out.State, BacklogStayID: &stay.ID}
		}
		return performed{status: http.StatusOK, body: out, result: result}, nil
	}}, nil
}

func (g *Gate) planStop(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	q := tx.Queries()
	if a.RunID == nil {
		return plan{}, problem.ErrNotFound
	}
	run, err := q.GetRunTask(ctx, *a.RunID)
	if db.IsNoRows(err) {
		return plan{}, problem.ErrNotFound
	}
	if err != nil {
		return plan{}, fmt.Errorf("look up run: %w", err)
	}
	// A run that sorts a message has no task.
	if run.TaskID == nil {
		return plan{}, closed("The orchestrator stops the runs of tasks only.")
	}
	if _, err := lockTask(ctx, q, run.TaskID); err != nil {
		return plan{}, err
	}
	send, err := tx.StopRun(ctx, *a.RunID)
	if err != nil {
		return plan{}, err
	}
	return plan{key: gen.KeyRuns, taskID: run.TaskID, perform: func(context.Context, *engine.Tx, engine.Actor) (performed, error) {
		runID := *a.RunID
		return performed{status: http.StatusOK, send: send, read: func(ctx context.Context) (any, error) {
			return g.runs.Run(ctx, runID)
		}}, nil
	}}, nil
}

// roundResult is what the log keeps of a started round.
type roundResult struct {
	RoundID uuid.UUID `json:"round_id"`
}

// planOpinions plans a round of opinions. Without models it takes those of the
// setting now, and the log keeps them: a person accepts what they saw.
func (g *Gate) planOpinions(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	// The body is optional.
	body, _ := a.Body.(gen.OpinionRoundRequest)
	q := tx.Queries()
	if err := lockAccounts(ctx, q); err != nil {
		return plan{}, err
	}
	row, err := lockTask(ctx, q, a.TaskID)
	if err != nil {
		return plan{}, err
	}
	models, err := opinion.Models(ctx, q, body.Models)
	if err != nil {
		return plan{}, err
	}
	request := gen.OpinionRoundRequest{Models: &models}
	return plan{key: gen.KeyOpinions, taskID: &row.ID, request: request, perform: func(ctx context.Context, tx *engine.Tx, actor engine.Actor) (performed, error) {
		id, err := g.svc.StartOpinionRound(ctx, tx, row.ID, models, actor)
		if err != nil {
			return performed{}, err
		}
		round, err := opinion.Newest(ctx, tx.Queries(), row.ID, id)
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusCreated, body: round, result: roundResult{RoundID: id}}, nil
	}}, nil
}

// stepValue is what the orchestrator may change of an agent step.
type stepValue struct {
	Key            string  `json:"key"`
	TimeoutSeconds *int    `json:"timeout_seconds"`
	Account        *string `json:"account"`
}

type stepValues struct {
	Steps []stepValue `json:"steps"`
}

func stepValueOf(s gen.Step) stepValue {
	v := stepValue{Key: s.Key}
	if s.Agent != nil {
		v.TimeoutSeconds = s.Agent.TimeoutSeconds
		if s.Agent.Run != nil {
			v.Account = s.Agent.Run.Account
		}
	}
	return v
}

// withStepValue returns the step with the time limit and account of v. A step
// without a run choice gets no account.
func withStepValue(s gen.Step, v stepValue) gen.Step {
	if s.Agent == nil {
		return s
	}
	a := *s.Agent
	a.TimeoutSeconds = v.TimeoutSeconds
	if a.Run != nil {
		run := *a.Run
		run.Account = v.Account
		a.Run = &run
	}
	s.Agent = &a
	return s
}

// stepChanges compares a replacement with the stored workflow. It refuses every
// difference but the time limit and account of agent steps, and returns those.
func stepChanges(current gen.Workflow, body gen.WorkflowReplace) (before, after stepValues, err error) {
	refuse := closed("Of a workflow the orchestrator changes only timeout_seconds and run.account of agent steps.")
	if body.Name != current.Name || (body.Rules != nil && *body.Rules != current.Rules) || len(body.Steps) != len(current.Steps) {
		return before, after, refuse
	}
	old, next := workflow.Normalize(current.Steps), workflow.Normalize(body.Steps)
	for i := range old {
		from, to := stepValueOf(old[i]), stepValueOf(next[i])
		allowed := old[i]
		if old[i].Key == next[i].Key {
			allowed = withStepValue(old[i], to)
		}
		if !reflect.DeepEqual(allowed, next[i]) {
			return before, after, refuse
		}
		if !reflect.DeepEqual(from, to) {
			before.Steps, after.Steps = append(before.Steps, from), append(after.Steps, to)
		}
	}
	return before, after, nil
}

// lockAccounts holds off a rename of an account. A rename takes this lock before
// the rows of budgets and workflows, so it comes first here too.
func lockAccounts(ctx context.Context, q *sqlcgen.Queries) error {
	if err := q.LockProviderAccounts(ctx); err != nil {
		return fmt.Errorf("lock provider accounts: %w", err)
	}
	return nil
}

// lockWorkflow locks a workflow and reads it.
func (g *Gate) lockWorkflow(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.Workflow, error) {
	if err := lockAccounts(ctx, q); err != nil {
		return gen.Workflow{}, err
	}
	if _, err := q.LockWorkflow(ctx, id); db.IsNoRows(err) {
		return gen.Workflow{}, problem.ErrNotFound
	} else if err != nil {
		return gen.Workflow{}, fmt.Errorf("lock workflow: %w", err)
	}
	return g.workflows.Read(ctx, q, id)
}

func (g *Gate) planWorkflow(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.WorkflowReplace](a)
	if err != nil {
		return plan{}, err
	}
	if a.WorkflowID == nil {
		return plan{}, problem.ErrNotFound
	}
	id := *a.WorkflowID
	current, err := g.lockWorkflow(ctx, tx.Queries(), id)
	if err != nil {
		return plan{}, err
	}
	if current.Version != body.Version {
		return plan{}, problem.Conflict("The workflow changed since you read it")
	}
	before, after, err := stepChanges(current, body)
	if err != nil {
		return plan{}, err
	}
	return plan{key: gen.KeyStepSettings, before: before, perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
		out, err := g.workflows.ReplaceIn(ctx, tx.Queries(), id, body)
		if err != nil {
			return performed{}, err
		}
		tx.After(func(ctx context.Context) { g.workflows.Replaced(ctx, id) })
		return performed{status: http.StatusOK, body: out, result: after}, nil
	}}, nil
}

type budgetValues struct {
	Budgets []gen.BudgetUpdate `json:"budgets"`
}

func micros(v *float64) *int64 {
	if v == nil {
		return nil
	}
	m := int64(math.Round(*v * 1e6))
	return &m
}

func usd(m *int64) *float64 {
	if m == nil {
		return nil
	}
	v := float64(*m) / 1e6
	return &v
}

// lockBudgets holds the budgets until the transaction ends and reads them.
func lockBudgets(ctx context.Context, q *sqlcgen.Queries) (budgetValues, error) {
	if err := lockAccounts(ctx, q); err != nil {
		return budgetValues{}, err
	}
	if err := q.LockAccountBudgets(ctx); err != nil {
		return budgetValues{}, fmt.Errorf("lock the budgets: %w", err)
	}
	rows, err := q.ListAccountBudgets(ctx)
	if err != nil {
		return budgetValues{}, fmt.Errorf("list the budgets: %w", err)
	}
	out := budgetValues{Budgets: []gen.BudgetUpdate{}}
	for _, r := range rows {
		out.Budgets = append(out.Budgets, gen.BudgetUpdate{Account: r.Account, MonthlyUsd: usd(r.MonthlyCostMicros), DailyUsd: usd(r.DailyCostMicros)})
	}
	return out, nil
}

func storedBudgets(list []gen.BudgetUpdate) []usagestore.Budget {
	out := make([]usagestore.Budget, 0, len(list))
	for _, b := range list {
		out = append(out, usagestore.Budget{Account: b.Account, MonthlyMicros: micros(b.MonthlyUsd), DailyMicros: micros(b.DailyUsd)})
	}
	return out
}

func budgetOf(list []gen.BudgetUpdate, account string) *gen.BudgetUpdate {
	i := slices.IndexFunc(list, func(b gen.BudgetUpdate) bool { return b.Account == account })
	if i < 0 {
		return nil
	}
	return &list[i]
}

// checkBudgetRaise refuses a list that adds or lowers a budget, or raises none.
func checkBudgetRaise(old, next []gen.BudgetUpdate) error {
	refuse := closed("The orchestrator only raises or removes a budget.")
	seen := map[string]bool{}
	for _, b := range next {
		if seen[b.Account] || budgetOf(old, b.Account) == nil {
			return refuse
		}
		seen[b.Account] = true
	}
	var changes []int
	for _, b := range old {
		to := budgetOf(next, b.Account)
		if to == nil {
			changes = append(changes, 1)
			continue
		}
		changes = append(changes, compare(micros(b.MonthlyUsd), micros(to.MonthlyUsd)), compare(micros(b.DailyUsd), micros(to.DailyUsd)))
	}
	if !raises(changes...) {
		return refuse
	}
	return nil
}

func replaceBudgets(ctx context.Context, q *sqlcgen.Queries, list []gen.BudgetUpdate) error {
	if err := usagestore.ReplaceBudgetsIn(ctx, q, storedBudgets(list)); err != nil {
		return budgetError(err)
	}
	return nil
}

func (g *Gate) planBudgets(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[[]gen.BudgetUpdate](a)
	if err != nil {
		return plan{}, err
	}
	before, err := lockBudgets(ctx, tx.Queries())
	if err != nil {
		return plan{}, err
	}
	if err := checkBudgetRaise(before.Budgets, body); err != nil {
		return plan{}, err
	}
	return plan{key: gen.KeyLimits, before: before, perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
		if err := replaceBudgets(ctx, tx.Queries(), body); err != nil {
			return performed{}, err
		}
		after, err := lockBudgets(ctx, tx.Queries())
		if err != nil {
			return performed{}, err
		}
		// The answer of the operation has the spend as well.
		return performed{status: http.StatusOK, result: after, read: g.budgets}, nil
	}}, nil
}
