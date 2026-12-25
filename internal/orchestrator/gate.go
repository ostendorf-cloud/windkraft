// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/project"
	"github.com/ostendorf-cloud/windkraft/internal/runners"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Runs reads one run, for the answer to a stopped one.
type Runs interface {
	Run(ctx context.Context, id uuid.UUID) (gen.Run, error)
}

// Budgets reads the budgets, for the answer to a change of them.
type Budgets interface {
	ListBudgets(ctx context.Context, req gen.ListBudgetsRequestObject) (gen.ListBudgetsResponseObject, error)
}

// Gate is the one way the orchestrator changes something.
type Gate struct {
	svc       *engine.Service
	workflows *workflow.Handlers
	projects  *project.Handlers
	runners   *runners.Handlers
	runs      Runs
	spent     Budgets
	logger    *slog.Logger
}

// NewGate returns the gate on the engine.
func NewGate(svc *engine.Service, workflows *workflow.Handlers, projects *project.Handlers, runnerHandlers *runners.Handlers,
	runs Runs, spent Budgets, logger *slog.Logger,
) *Gate {
	if logger == nil {
		logger = slog.Default()
	}
	return &Gate{svc: svc, workflows: workflows, projects: projects, runners: runnerHandlers, runs: runs, spent: spent, logger: logger}
}

func (g *Gate) budgets(ctx context.Context) (any, error) {
	return g.spent.ListBudgets(ctx, gen.ListBudgetsRequestObject{})
}

// Action is one request of the orchestrator. TaskID, WorkflowID, RunID,
// ProjectID and RunnerID are the target the path names; Body is the typed body of the operation.
type Action struct {
	// Operation is the operationId of the contract.
	Operation  string
	TaskID     *uuid.UUID
	WorkflowID *uuid.UUID
	RunID      *uuid.UUID
	RuleID     *uuid.UUID
	ProjectID  *uuid.UUID
	RunnerID   *uuid.UUID
	Body       any
	Reason     string
	// Source is how the orchestrator reached the server.
	Source gen.OrchestratorLogEntrySource
	// MessageID is the message a session outside says it answers. The action
	// shows under it.
	MessageID *uuid.UUID
	// StoredID is the stored action of a turn. Perform updates it in the
	// transaction of the log and skips one that is not pending any more.
	StoredID *uuid.UUID
}

// Result is what an action answers: the status and body of the operation when
// it was performed, or 202 with the entry of the proposal.
type Result struct {
	Status int
	Body   any
	// EntryID is the entry of the log.
	EntryID uuid.UUID
}

// Outcome is the result of one action of a list.
type Outcome struct {
	Result Result
	Err    error
}

// errRefused rolls back an action whose key is set to never.
var errRefused = errors.New("the authority refuses the action")

// closed refuses a request the table does not name. It writes no entry.
func closed(detail string) *problem.Error {
	e := *problem.ErrForbidden
	e.Title = "The orchestrator may not do this"
	e.Detail = detail
	return &e
}

var errNever = closed("The authority of the orchestrator is set to never for this.")

// CheckReason checks the reason of an action.
func CheckReason(reason string) error {
	if strings.TrimSpace(reason) == "" || !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > MaxReasonChars || strings.ContainsRune(reason, 0) {
		e := problem.Invalid(problem.FieldWithDetail("Windkraft-Log-Reason", gen.InvalidFormat, "The reason has 1 to 1000 characters of UTF-8."))
		e.Status = http.StatusUnprocessableEntity
		return e
	}
	return nil
}

// PerformAll performs at most MaxActions actions, each in its own transaction.
// A refused one does not stop the others.
func (g *Gate) PerformAll(ctx context.Context, actions []Action) ([]Outcome, error) {
	if len(actions) > MaxActions {
		return nil, problem.Invalid(problem.Field("actions", gen.TooLong))
	}
	out := make([]Outcome, len(actions))
	for i, a := range actions {
		out[i].Result, out[i].Err = g.Perform(ctx, a)
	}
	return out, nil
}

// entry is what Perform writes into the log.
type entry struct {
	action Action
	plan   plan
	state  gen.OrchestratorEntryState
	detail *string
	result any
	taskID *uuid.UUID
}

// Perform checks one action against the mode and the authority and then acts,
// stores a proposal or refuses it, in one transaction with the log.
func (g *Gate) Perform(ctx context.Context, a Action) (Result, error) {
	if err := CheckReason(a.Reason); err != nil {
		return Result{}, err
	}
	var res Result
	var after performed
	var refused *entry
	err := g.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		if err := checkMode(ctx, q, a.Source); err != nil {
			return err
		}
		// Before the plan: an action that was performed already may not fit its
		// target any more.
		if err := lockStored(ctx, q, a); err != nil {
			return err
		}
		// Before the plan: nothing is performed for a message that is none.
		delivery, err := deliveryOf(ctx, q, a.MessageID)
		if err != nil {
			return err
		}
		p, err := g.plan(ctx, tx, a)
		if err != nil {
			return err
		}
		stored, err := storedAuthority(ctx, q)
		if err != nil {
			return err
		}
		mode := modeOf(p.key, stored)
		if p.ask && mode == gen.AuthorityAlone {
			mode = gen.AuthorityAsk
		}
		switch mode {
		case gen.AuthorityNever:
			detail := errNever.Detail
			refused = &entry{action: a, plan: p, state: gen.EntryRefused, detail: &detail, taskID: p.taskID}
			return errRefused
		case gen.AuthorityAsk:
			id, err := write(ctx, tx, entry{action: a, plan: p, state: gen.EntryProposed, taskID: p.taskID})
			if err != nil {
				return err
			}
			got, err := g.read(ctx, q, id)
			if err != nil {
				return err
			}
			res = Result{Status: http.StatusAccepted, Body: got, EntryID: id}
			if err := underMessage(ctx, tx, delivery, a, gen.ActionProposed, "", id, p.taskID); err != nil {
				return err
			}
			return settleStored(ctx, tx, a, gen.ActionProposed, "", &id, p.taskID)
		case gen.AuthorityAlone:
		}
		done, err := p.perform(ctx, tx, engine.Orchestrator())
		if err != nil {
			return err
		}
		e := entry{action: a, plan: p, state: gen.EntryDone, result: done.result, taskID: p.taskID}
		if done.taskID != nil {
			e.taskID = done.taskID
		}
		id, err := write(ctx, tx, e)
		if err != nil {
			return err
		}
		after = done
		res = Result{Status: done.status, Body: done.body, EntryID: id}
		if err := underMessage(ctx, tx, delivery, a, gen.ActionDone, "", id, e.taskID); err != nil {
			return err
		}
		return settleStored(ctx, tx, a, gen.ActionDone, "", &id, e.taskID)
	})
	if errors.Is(err, errRefused) {
		if err := g.svc.Do(ctx, func(tx *engine.Tx) error {
			if err := lockStored(ctx, tx.Queries(), a); err != nil {
				return err
			}
			id, err := write(ctx, tx, *refused)
			if err != nil {
				return err
			}
			delivery, err := deliveryOf(ctx, tx.Queries(), a.MessageID)
			if err != nil {
				return err
			}
			if err := underMessage(ctx, tx, delivery, a, gen.ActionRefused, errNever.Detail, id, refused.taskID); err != nil {
				return err
			}
			return settleStored(ctx, tx, a, gen.ActionRefused, errNever.Detail, &id, refused.taskID)
		}); err != nil {
			return Result{}, err
		}
		return Result{}, errNever
	}
	if err != nil {
		return Result{}, err
	}
	if after.send != nil {
		if err := g.send(ctx, res.EntryID, after.send); err != nil {
			return Result{}, err
		}
	}
	if after.read != nil {
		if res.Body, err = after.read(context.WithoutCancel(ctx)); err != nil {
			return Result{}, err
		}
	}
	return res, nil
}

// messageHeader names the message a session outside answers.
const messageHeader = "Windkraft-Message"

// errNotDelivered refuses a message header that names no message a session
// outside got.
func errNotDelivered() error {
	return problem.Invalid(problem.FieldWithDetail(messageHeader, gen.InvalidFormat,
		"Name a message of a person that was delivered to a session outside."))
}

// deliveryOf returns the turn from outside that delivered the message last, or
// nil without a message.
func deliveryOf(ctx context.Context, q *sqlcgen.Queries, message *uuid.UUID) (*uuid.UUID, error) {
	if message == nil {
		return nil, nil
	}
	turn, err := q.GetDeliveryOfMessage(ctx, message)
	if db.IsNoRows(err) {
		return nil, errNotDelivered()
	}
	if err != nil {
		return nil, fmt.Errorf("find the delivery of the message: %w", err)
	}
	return &turn, nil
}

// underMessage stores the action of a session outside under the message it
// named, in the transaction of the entry of the log.
func underMessage(ctx context.Context, tx *engine.Tx, turn *uuid.UUID, a Action, state gen.OrchestratorActionState,
	detail string, entry uuid.UUID, taskID *uuid.UUID,
) error {
	if turn == nil {
		return nil
	}
	q := tx.Queries()
	// Held, so two actions do not take the same position.
	if _, err := q.GetOrchestratorTurnForUpdate(ctx, *turn); err != nil {
		return fmt.Errorf("lock turn: %w", err)
	}
	raw, err := json.Marshal(gen.OrchestratorTurnAction{
		Operation: a.Operation, Reason: a.Reason, MessageId: a.MessageID, TaskId: a.TaskID,
		WorkflowId: a.WorkflowID, RunId: a.RunID, RuleId: a.RuleID, ProjectId: a.ProjectID, RunnerId: a.RunnerID,
	})
	if err != nil {
		return fmt.Errorf("store an action: %w", err)
	}
	p := sqlcgen.AddDeliveryActionParams{
		TurnID: *turn, MessageID: *a.MessageID, Action: raw, State: string(state), EntryID: entry, TaskID: taskID,
	}
	if detail != "" {
		p.Detail = &detail
	}
	if err := q.AddDeliveryAction(ctx, p); err != nil {
		return fmt.Errorf("store an action: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: *turn})
	return nil
}

// errSettled says that a stored action was performed or dropped already.
var errSettled = errors.New("the stored action is not pending")

// lockStored locks the stored action of a turn, so no action happens twice.
func lockStored(ctx context.Context, q *sqlcgen.Queries, a Action) error {
	if a.StoredID == nil {
		return nil
	}
	_, err := q.LockPendingAction(ctx, *a.StoredID)
	if db.IsNoRows(err) {
		return errSettled
	}
	if err != nil {
		return fmt.Errorf("lock the stored action: %w", err)
	}
	return nil
}

// settleStored stores what came of the stored action of a turn.
func settleStored(ctx context.Context, tx *engine.Tx, a Action, state gen.OrchestratorActionState, detail string, entry, taskID *uuid.UUID) error {
	if a.StoredID == nil {
		return nil
	}
	p := sqlcgen.SetTurnActionStateParams{ID: *a.StoredID, State: string(state), EntryID: entry, TaskID: taskID}
	if detail != "" {
		p.Detail = &detail
	}
	if err := tx.Queries().SetTurnActionState(ctx, p); err != nil {
		return fmt.Errorf("store the outcome of the action: %w", err)
	}
	return nil
}

// send sends the frame of a committed action. When that fails, the entry says
// so: no action goes unlogged, and none is logged as done that was not.
func (g *Gate) send(ctx context.Context, id uuid.UUID, send func(context.Context) error) error {
	ctx = context.WithoutCancel(ctx)
	err := send(ctx)
	if err == nil {
		return nil
	}
	detail := "The frame to the runner could not be sent."
	var pe *problem.Error
	if errors.As(err, &pe) {
		detail = pe.Reason()
	}
	if uerr := g.svc.Do(ctx, func(tx *engine.Tx) error {
		return setState(ctx, tx, sqlcgen.SetOrchestratorEntryStateParams{ID: id, State: string(gen.EntryFailed), Detail: &detail})
	}); uerr != nil {
		g.logger.ErrorContext(ctx, "mark the action of the orchestrator as failed", "entry_id", id, "error", uerr)
	}
	return err
}

// checkMode holds the orchestrator for the transaction and refuses an action
// that does not come the way the mode allows.
func checkMode(ctx context.Context, q *sqlcgen.Queries, source gen.OrchestratorLogEntrySource) error {
	o, err := q.GetOrchestratorForShare(ctx)
	if db.IsNoRows(err) {
		return problem.ErrUnauthenticated.WithCause(auth.ErrUnauthenticated)
	}
	if err != nil {
		return fmt.Errorf("read the orchestrator: %w", err)
	}
	want := gen.ModeExternal
	if source == gen.SourceBuiltIn {
		want = gen.ModeBuiltIn
	}
	if o.Mode != string(want) {
		return problem.ErrUnauthenticated.WithCause(auth.ErrUnauthenticated)
	}
	return nil
}

func storedAuthority(ctx context.Context, q *sqlcgen.Queries) (map[string]string, error) {
	rows, err := q.ListOrchestratorAuthority(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the authority: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.Key] = r.Mode
	}
	return out, nil
}

// jsonOf encodes a value of the log. Nil stays nil.
func jsonOf(v any) ([]byte, error) {
	if v == nil {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode the log entry: %w", err)
	}
	return raw, nil
}

// dedupe identifies a proposal: the operation, its target and its request.
func dedupe(a Action, request []byte) []byte {
	h := sha256.New()
	parts := []string{a.Operation, idText(a.TaskID), idText(a.WorkflowID), idText(a.RunID), string(request)}
	// Only when set, so the hashes of the other operations stay as they are.
	for _, id := range []*uuid.UUID{a.RuleID, a.ProjectID, a.RunnerID} {
		if id != nil {
			parts = append(parts, id.String())
		}
	}
	for _, part := range parts {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return h.Sum(nil)
}

func idText(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// write stores an entry and announces it. The same open proposal again returns
// the existing entry.
func write(ctx context.Context, tx *engine.Tx, e entry) (uuid.UUID, error) {
	body := e.action.Body
	if e.plan.request != nil {
		body = e.plan.request
	}
	request, err := jsonOf(body)
	if err != nil {
		return uuid.Nil, err
	}
	if request == nil {
		request = []byte("{}")
	}
	before, err := jsonOf(e.plan.before)
	if err != nil {
		return uuid.Nil, err
	}
	result, err := jsonOf(e.result)
	if err != nil {
		return uuid.Nil, err
	}
	p := sqlcgen.InsertOrchestratorEntryParams{
		Source: string(e.action.Source), Key: string(e.plan.key), Operation: e.action.Operation,
		TaskID: e.taskID, WorkflowID: e.action.WorkflowID, RunID: e.action.RunID,
		Request: request, Dedupe: dedupe(e.action, request), Before: before, Result: result,
		Reason: e.action.Reason, State: string(e.state), Detail: e.detail, RuleID: e.action.RuleID,
		ProjectID: e.action.ProjectID, RunnerID: e.action.RunnerID,
	}
	id, err := tx.Queries().InsertOrchestratorEntry(ctx, p)
	if db.IsNoRows(err) {
		id, err = tx.Queries().GetOpenProposalID(ctx, p.Dedupe)
		if err != nil {
			return uuid.Nil, fmt.Errorf("find the open proposal: %w", err)
		}
		return id, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("write the log of the orchestrator: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: id, TaskID: e.taskID})
	if e.state == gen.EntryProposed {
		if err := announceProposal(ctx, tx, id, e.taskID); err != nil {
			return uuid.Nil, err
		}
	}
	return id, nil
}

func setState(ctx context.Context, tx *engine.Tx, p sqlcgen.SetOrchestratorEntryStateParams) error {
	if err := tx.Queries().SetOrchestratorEntryState(ctx, p); err != nil {
		return fmt.Errorf("change the log entry: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: p.ID})
	return nil
}

// Accept performs a proposal as the orchestrator and records who accepted.
func (g *Gate) Accept(ctx context.Context, id, person uuid.UUID) (gen.OrchestratorLogEntry, error) {
	var out gen.OrchestratorLogEntry
	var send func(context.Context) error
	err := g.svc.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		if err := lockForAccept(ctx, q, id); err != nil {
			return err
		}
		l, err := lockProposal(ctx, q, id)
		if err != nil {
			return err
		}
		a, err := stored(l)
		if err != nil {
			return err
		}
		// Before the plan checks the request against today's values: a person
		// decided on the ones the proposal shows.
		if err := unchanged(ctx, q, a, l.Before); err != nil {
			return err
		}
		p, err := g.plan(ctx, tx, a)
		if errors.Is(err, errPassesPerson) || errors.Is(err, problem.ErrSessionRequired) {
			// The task went on since. Not the authority refuses it.
			return problem.InvalidState("The task moved since the proposal: it now needs a step that a person decides on")
		}
		if err != nil {
			return err
		}
		authority, err := storedAuthority(ctx, q)
		if err != nil {
			return err
		}
		if modeOf(p.key, authority) == gen.AuthorityNever {
			return errNever
		}
		done, err := p.perform(ctx, tx, engine.Orchestrator())
		if err != nil {
			return err
		}
		before, err := jsonOf(p.before)
		if err != nil {
			return err
		}
		result, err := jsonOf(done.result)
		if err != nil {
			return err
		}
		send = done.send
		publishProposals(tx, id, l.TaskID)
		if err := setState(ctx, tx, sqlcgen.SetOrchestratorEntryStateParams{
			ID: id, State: string(gen.EntryDone), Before: before, Result: result, TaskID: done.taskID, DecidedBy: &person,
			RuleID: done.ruleID,
		}); err != nil {
			return err
		}
		// An accepted createTask names its task only now: the turn goes on with it.
		if err := wakeDecided(ctx, tx, id, cmp.Or(done.taskID, l.TaskID), "A person accepted the proposal of "+l.Operation+"."); err != nil {
			return err
		}
		out, err = g.read(ctx, q, id)
		return err
	})
	if err != nil {
		return gen.OrchestratorLogEntry{}, err
	}
	if send != nil {
		if err := g.send(ctx, id, send); err != nil {
			return gen.OrchestratorLogEntry{}, err
		}
	}
	return out, nil
}

// lockForAccept takes what must be held before the entry is locked. A rename
// of an account changes open proposals of a round: it holds the lock of the
// accounts before their rows, so it comes first here too.
func lockForAccept(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	row, err := q.GetOrchestratorEntry(ctx, id)
	if db.IsNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the log entry: %w", err)
	}
	if row.OrchestratorLog.Operation != opRequestOpinions {
		return nil
	}
	return lockAccounts(ctx, q)
}

// Decline closes a proposal without performing it.
func (g *Gate) Decline(ctx context.Context, id, person uuid.UUID, comment *string) (gen.OrchestratorLogEntry, error) {
	var out gen.OrchestratorLogEntry
	err := g.svc.Do(ctx, func(tx *engine.Tx) error {
		l, err := lockProposal(ctx, tx.Queries(), id)
		if err != nil {
			return err
		}
		publishProposals(tx, id, l.TaskID)
		if err := setState(ctx, tx, sqlcgen.SetOrchestratorEntryStateParams{
			ID: id, State: string(gen.EntryDeclined), DecidedBy: &person, Comment: comment,
		}); err != nil {
			return err
		}
		detail := "A person declined the proposal of " + l.Operation + "."
		if comment != nil {
			detail += " Comment: " + *comment
		}
		if err := wakeDecided(ctx, tx, id, l.TaskID, detail); err != nil {
			return err
		}
		out, err = g.read(ctx, tx.Queries(), id)
		return err
	})
	return out, err
}

// wakeDecided wakes a turn about what a person decided on an entry.
func wakeDecided(ctx context.Context, tx *engine.Tx, entry uuid.UUID, taskID *uuid.UUID, detail string) error {
	return tx.WakeOrchestrator(ctx, engine.WakeEvent{
		Kind: engine.WakePersonDecided, EntryID: &entry, TaskID: taskID, Detail: detail,
	})
}

// lockEntry locks an entry and returns it, so two people cannot decide on it.
func lockEntry(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (sqlcgen.OrchestratorLog, error) {
	if _, err := q.LockOrchestratorEntry(ctx, id); db.IsNoRows(err) {
		return sqlcgen.OrchestratorLog{}, problem.ErrNotFound
	} else if err != nil {
		return sqlcgen.OrchestratorLog{}, fmt.Errorf("lock the log entry: %w", err)
	}
	row, err := q.GetOrchestratorEntry(ctx, id)
	if err != nil {
		return sqlcgen.OrchestratorLog{}, fmt.Errorf("read the log entry: %w", err)
	}
	return row.OrchestratorLog, nil
}

func lockProposal(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (sqlcgen.OrchestratorLog, error) {
	l, err := lockEntry(ctx, q, id)
	if err != nil {
		return l, err
	}
	if l.State != string(gen.EntryProposed) {
		return l, problem.InvalidState("The proposal is decided already")
	}
	return l, nil
}

// stored rebuilds the action of an entry.
func stored(l sqlcgen.OrchestratorLog) (Action, error) {
	a := Action{
		Operation: l.Operation, TaskID: l.TaskID, WorkflowID: l.WorkflowID, RunID: l.RunID, RuleID: l.RuleID, Reason: l.Reason,
		ProjectID: l.ProjectID, RunnerID: l.RunnerID,
		Source: gen.OrchestratorLogEntrySource(l.Source),
	}
	op, ok := operations[l.Operation]
	if !ok {
		return a, fmt.Errorf("the log names the unknown operation %q", l.Operation)
	}
	// A target the operation does not take from its path was added to the entry.
	switch l.Operation {
	case opCreateTask, opSetTargetRelease, opReplaceBudgets, opStopRun:
		a.TaskID = nil
	}
	decode := op.decode
	if op.restore != nil {
		decode = op.restore
	}
	body, err := decode(l.Request)
	if err != nil {
		return a, fmt.Errorf("read the stored request: %w", err)
	}
	a.Body = body
	return a, nil
}
