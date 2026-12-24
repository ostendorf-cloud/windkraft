// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// A session outside works with the same conversation, brief, log and limits as
// the built-in orchestrator. A delivery to it is a turn without a run, and
// saving its notes confirms it (decisions/0009). The newest wait wins: it needs
// no lease, and a session that is gone never blocks the next one.

// waitFresh is how long after its last question a wait counts as waiting.
const waitFresh = 2 * time.Minute

var (
	errNotWaiting  = problem.Conflict("Another session waits now.")
	errTurnNotOpen = problem.InvalidState("The turn is not open any more, so nothing was stored. Work with the new brief: run windkraft orchestrator wait.")
)

// sessionOnly refuses every caller that is not the session outside.
func sessionOnly(ctx context.Context) error {
	if !auth.IsOrchestrator(ctx) {
		e := *problem.ErrForbidden
		e.Title = "Only the token of the orchestrator may do this"
		return &e
	}
	return nil
}

func errModeChanged() error { return problem.ErrUnauthenticated.WithCause(auth.ErrUnauthenticated) }

// lockMode holds the orchestrator alone for the transaction, before any other
// row, as the gate does.
func lockMode(ctx context.Context, tx *engine.Tx) (sqlcgen.GetOrchestratorForUpdateRow, error) {
	o, found, err := tx.LockOrchestrator(ctx)
	if err == nil && (!found || o.Mode != string(gen.ModeExternal)) {
		err = errModeChanged()
	}
	return o, err
}

// TakeOrchestratorTurn answers one question of a wait.
func (h *Handlers) TakeOrchestratorTurn(ctx context.Context, req gen.TakeOrchestratorTurnRequestObject) (gen.TakeOrchestratorTurnResponseObject, error) {
	if err := sessionOnly(ctx); err != nil {
		return nil, err
	}
	var waitID *uuid.UUID
	if req.Body != nil {
		waitID = req.Body.WaitId
	}
	out, err := h.gate.take(ctx, waitID)
	if err != nil {
		return nil, err
	}
	return gen.TakeOrchestratorTurn200JSONResponse(out), nil
}

func (g *Gate) take(ctx context.Context, waitID *uuid.UUID) (gen.OrchestratorDelivery, error) {
	if waitID == nil {
		return g.register(ctx)
	}
	out := gen.OrchestratorDelivery{WaitId: *waitID}
	q := sqlcgen.New(g.svc.Pool())
	// Most questions find nothing: they only read.
	w, err := q.GetOrchestratorWait(ctx)
	if err != nil {
		return out, fmt.Errorf("read the wait: %w", err)
	}
	if w.WaitID == nil || *w.WaitID != *waitID {
		return out, errNotWaiting
	}
	now := g.svc.Now()
	if _, err := q.TouchOrchestratorWait(ctx, sqlcgen.TouchOrchestratorWaitParams{
		WaitID: waitID, SeenAt: now, NotedBefore: now.Add(-time.Minute),
	}); err != nil {
		return out, fmt.Errorf("note the wait: %w", err)
	}
	switch _, err := q.GetOpenTurn(ctx); {
	case db.IsNoRows(err):
		if has, err := g.svc.HasDelivery(ctx, q); err != nil || !has {
			return out, err
		}
	case err != nil:
		return out, fmt.Errorf("read the open turn: %w", err)
	}
	err = g.svc.Do(ctx, func(tx *engine.Tx) error {
		var err error
		out.Turn, err = g.deliver(ctx, tx, *waitID)
		return err
	})
	return out, err
}

// register makes a new wait the newest one. It delivers nothing: a first
// question whose answer gets lost then takes no turn over.
func (g *Gate) register(ctx context.Context) (gen.OrchestratorDelivery, error) {
	out := gen.OrchestratorDelivery{WaitId: uuid.New()}
	err := g.svc.Do(ctx, func(tx *engine.Tx) error {
		if _, err := lockMode(ctx, tx); err != nil {
			return err
		}
		if err := tx.Queries().SetOrchestratorWait(ctx, sqlcgen.SetOrchestratorWaitParams{WaitID: &out.WaitId, SeenAt: g.svc.Now()}); err != nil {
			return fmt.Errorf("store the wait: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: uuid.Nil})
		return nil
	})
	return out, err
}

// deliver returns the turn of the wait: the one it has, or a new one with all
// open events. It takes over the open turn of an older wait first.
func (g *Gate) deliver(ctx context.Context, tx *engine.Tx, waitID uuid.UUID) (*gen.OrchestratorDeliveredTurn, error) {
	o, err := lockMode(ctx, tx)
	if err != nil {
		return nil, err
	}
	q := tx.Queries()
	w, err := q.GetOrchestratorWait(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the wait of %s: %w", o.Mode, err)
	}
	if w.WaitID == nil || *w.WaitID != waitID {
		return nil, errNotWaiting
	}
	var interruptedFrom *uuid.UUID
	open, err := q.GetOpenTurnForUpdate(ctx)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return nil, fmt.Errorf("lock the open turn: %w", err)
	case open.Source != string(gen.TurnExternal):
		return nil, nil
	case open.WaitID != nil && *open.WaitID == waitID:
		// The answer got lost: the same turn again.
		return g.delivered(ctx, q, open)
	default:
		if interruptedFrom = open.InterruptedFrom; interruptedFrom == nil {
			interruptedFrom = &open.ID
		}
		if err := tx.TakeOverTurn(ctx, open); err != nil {
			return nil, err
		}
	}
	if has, err := g.svc.HasDelivery(ctx, q); err != nil || !has {
		return nil, err
	}
	rows, err := g.events(ctx, q, nil)
	if err != nil {
		return nil, err
	}
	input := newInput(rows)
	// Before the fit: a round takes far more than its line.
	if err := g.endedRounds(ctx, q, rows, input); err != nil {
		return nil, err
	}
	take := brief.FitExternal(input)
	if len(take) == 0 {
		return nil, nil
	}
	id, err := tx.OpenExternalTurn(ctx, waitID, interruptedFrom, take)
	if err != nil {
		return nil, err
	}
	turn, err := q.GetOrchestratorTurn(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("read turn: %w", err)
	}
	out, err := g.delivered(ctx, q, turn)
	if err != nil {
		return nil, err
	}
	size := int32(len(out.Brief)) //nolint:gosec // The brief is bounded.
	if err := q.SetExternalTurnBriefBytes(ctx, sqlcgen.SetExternalTurnBriefBytesParams{ID: id, BriefBytes: &size}); err != nil {
		return nil, fmt.Errorf("store the size of the brief: %w", err)
	}
	return out, nil
}

func (g *Gate) delivered(ctx context.Context, q *sqlcgen.Queries, turn sqlcgen.OrchestratorTurn) (*gen.OrchestratorDeliveredTurn, error) {
	text, rows, err := g.externalBrief(ctx, q, &turn)
	if err != nil {
		return nil, err
	}
	// Built from JSON: the contract declares the nullable fields in place.
	list := make([]map[string]any, 0, len(rows))
	for _, e := range rows {
		list = append(list, map[string]any{
			"kind": e.Kind, "task_id": e.TaskID, "run_id": e.RunID, "message_id": e.MessageID, "entry_id": e.EntryID, "detail": e.Detail,
		})
	}
	out := &gen.OrchestratorDeliveredTurn{Id: turn.ID, DeliveredAt: turn.CreatedAt, Brief: text}
	if err := remarshal(list, &out.Events); err != nil {
		return nil, err
	}
	return out, nil
}

// externalBrief writes the brief of a session outside with the state of now,
// and returns the events of its turn. Without a turn it says how many wait. It
// only reads.
func (g *Gate) externalBrief(ctx context.Context, q *sqlcgen.Queries, turn *sqlcgen.OrchestratorTurn) (string, []event, error) {
	var (
		rows []event
		head brief.ExternalTurn
		err  error
	)
	turnID := uuid.Nil
	if turn != nil {
		turnID = turn.ID
		head.ID = &turn.ID
		if rows, err = g.events(ctx, q, turn); err != nil {
			return "", nil, err
		}
	} else {
		n, err := q.CountOpenEvents(ctx)
		if err != nil {
			return "", nil, fmt.Errorf("count the events: %w", err)
		}
		head.Waiting = int(n)
	}
	in := brief.OrchestratorInput{Input: newInput(rows), Now: g.svc.Now()}
	if err := g.endedRounds(ctx, q, rows, in.Input); err != nil {
		return "", nil, err
	}
	if err := g.shared(ctx, q, rows, &in); err != nil {
		return "", nil, err
	}
	if err := g.state(ctx, q, turnID, &in); err != nil {
		return "", nil, err
	}
	if err := g.records(ctx, q, rows, &in); err != nil {
		return "", nil, err
	}
	if turn != nil && turn.InterruptedFrom != nil {
		first, err := q.GetOrchestratorTurn(ctx, *turn.InterruptedFrom)
		if err != nil {
			return "", nil, fmt.Errorf("read the unfinished turn: %w", err)
		}
		head.InterruptedAt = first.CreatedAt
		if in.Done, err = doneSince(ctx, q, first); err != nil {
			return "", nil, err
		}
	}
	text, err := brief.BuildExternal(in, head)
	return text, rows, err
}

// doneSince lists what the session did since a turn was delivered: every entry
// of the log and every message.
func doneSince(ctx context.Context, q *sqlcgen.Queries, turn sqlcgen.OrchestratorTurn) ([]brief.OpenItem, error) {
	entries, err := q.ListSessionEntriesSince(ctx, turn.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("list the entries of the session: %w", err)
	}
	var out []brief.OpenItem
	for _, e := range entries {
		text := e.Operation
		if e.TaskNumber != nil {
			text += fmt.Sprintf(" #%d", *e.TaskNumber)
		}
		out = append(out, brief.OpenItem{Text: text + " (" + e.State + "): " + e.Reason})
	}
	messages, err := q.ListSessionMessagesSince(ctx, turn.WriteOrder)
	if err != nil {
		return nil, fmt.Errorf("list the messages of the session: %w", err)
	}
	for _, m := range messages {
		out = append(out, brief.OpenItem{Text: "your message " + m.ID.String() + ": " + m.Body})
	}
	return out, nil
}

// GetOrchestratorBrief returns the brief of a session outside and changes
// nothing.
func (h *Handlers) GetOrchestratorBrief(ctx context.Context, _ gen.GetOrchestratorBriefRequestObject) (gen.GetOrchestratorBriefResponseObject, error) {
	q := sqlcgen.New(h.gate.svc.Pool())
	o, err := q.GetOrchestrator(ctx)
	if err != nil && !db.IsNoRows(err) {
		return nil, fmt.Errorf("read the orchestrator: %w", err)
	}
	if err != nil || o.Mode != string(gen.ModeExternal) {
		return nil, problem.InvalidState("The orchestrator is not in the mode for a session outside")
	}
	var turn *sqlcgen.OrchestratorTurn
	open, err := q.GetOpenTurn(ctx)
	switch {
	case db.IsNoRows(err):
	case err != nil:
		return nil, fmt.Errorf("read the open turn: %w", err)
	case open.Source == string(gen.TurnExternal):
		turn = &open
	}
	text, _, err := h.gate.externalBrief(ctx, q, turn)
	if err != nil {
		return nil, err
	}
	waiting, err := q.CountOpenEvents(ctx)
	if err != nil {
		return nil, fmt.Errorf("count the events: %w", err)
	}
	out := gen.GetOrchestratorBrief200JSONResponse{Brief: text, WaitingEvents: int(waiting)}
	if turn != nil {
		out.TurnId = &turn.ID
	}
	return out, nil
}

// inTurn runs a write of a session with its open turn locked.
func (h *Handlers) inTurn(ctx context.Context, id uuid.UUID, fn func(tx *engine.Tx, turn sqlcgen.OrchestratorTurn) error) error {
	if err := sessionOnly(ctx); err != nil {
		return err
	}
	return h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		if _, err := lockMode(ctx, tx); err != nil {
			return err
		}
		turn, open, err := tx.OpenExternalTurnForUpdate(ctx, id)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return err
		}
		if !open {
			// The same notes again change nothing, so the writer of them decides.
			if turn.Source != string(gen.TurnExternal) || turn.State != string(gen.TurnDone) {
				return errTurnNotOpen
			}
		}
		return fn(tx, turn)
	})
}

// openOnly refuses a turn that is not open. Saving the notes does not call it.
func openOnly(turn sqlcgen.OrchestratorTurn) error {
	if turn.State != string(gen.TurnRunning) {
		return errTurnNotOpen
	}
	return nil
}

// refused turns what the checks of a result say into the answer of a request.
func refused(err error) error {
	var invalid *engine.InvalidResult
	if errors.As(err, &invalid) {
		e := problem.Invalid(problem.FieldWithDetail("body", gen.InvalidFormat, invalid.Detail))
		e.Detail = invalid.Detail
		return e
	}
	return err
}

// noNUL refuses a NUL character, which a result of a turn may not hold either.
func noNUL(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("read the request: %w", err)
	}
	var generic any
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&generic); err != nil {
		return fmt.Errorf("read the request: %w", err)
	}
	if hasNUL(generic) {
		return refused(invalid("The request holds a NUL character, which no text may hold."))
	}
	return nil
}

// WriteOrchestratorMessage stores the one message of a turn.
func (h *Handlers) WriteOrchestratorMessage(ctx context.Context, req gen.WriteOrchestratorMessageRequestObject) (gen.WriteOrchestratorMessageResponseObject, error) {
	var out gen.OrchestratorMessage
	err := h.inTurn(ctx, req.TurnId, func(tx *engine.Tx, turn sqlcgen.OrchestratorTurn) error {
		if err := openOnly(turn); err != nil {
			return err
		}
		if err := noNUL(req.Body); err != nil {
			return err
		}
		if strings.TrimSpace(req.Body.Body) == "" {
			return problem.Invalid(problem.Field("body", gen.Required))
		}
		q := tx.Queries()
		if _, err := q.GetMessageOfTurn(ctx, &turn.ID); err == nil {
			return problem.Conflict("The turn wrote its message already.")
		} else if !db.IsNoRows(err) {
			return fmt.Errorf("read the message of the turn: %w", err)
		}
		asked, err := questions(ctx, tx, gen.OrchestratorTurnResult{Message: req.Body})
		if err != nil {
			return refused(err)
		}
		id, err := storeMessage(ctx, q, turn.ID, req.Body.Body, asked)
		if err != nil {
			return err
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: turn.ID})
		out, err = h.message(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.WriteOrchestratorMessage201JSONResponse(out), nil
}

// SaveOrchestratorNotes ends the turn with its notes, which confirms the
// delivery.
func (h *Handlers) SaveOrchestratorNotes(ctx context.Context, req gen.SaveOrchestratorNotesRequestObject) (gen.SaveOrchestratorNotesResponseObject, error) {
	var out gen.OrchestratorTurn
	err := h.inTurn(ctx, req.TurnId, func(tx *engine.Tx, turn sqlcgen.OrchestratorTurn) error {
		q := tx.Queries()
		if err := noNUL(req.Body); err != nil {
			return err
		}
		next, err := json.Marshal(req.Body)
		if err != nil {
			return fmt.Errorf("store the notes: %w", err)
		}
		if turn.State == string(gen.TurnDone) {
			stored, err := decodeNotes(turn.Notes)
			if err != nil {
				return err
			}
			if same, err := json.Marshal(stored); err != nil || !bytes.Equal(same, next) {
				return errTurnNotOpen
			}
		} else {
			raw, err := q.GetNotesBefore(ctx)
			if err != nil && !db.IsNoRows(err) {
				return fmt.Errorf("read the notes: %w", err)
			}
			before, err := decodeNotes(raw)
			if err != nil {
				return err
			}
			if wrong := checkNotes(before, *req.Body); wrong != "" {
				return refused(invalid("%s", wrong))
			}
			if err := tx.EndExternalTurn(ctx, turn, next); err != nil {
				return err
			}
			if turn, err = q.GetOrchestratorTurn(ctx, turn.ID); err != nil {
				return fmt.Errorf("read turn: %w", err)
			}
		}
		out, err = turnToAPI(sqlcgen.ListOrchestratorTurnsRow{
			ID: turn.ID, Source: turn.Source, Stage: turn.Stage, State: turn.State, Attempts: turn.Attempts,
			FailureDetail: turn.FailureDetail, BriefBytes: turn.BriefBytes, Notes: turn.Notes,
			CreatedAt: turn.CreatedAt, UpdatedAt: turn.UpdatedAt,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.SaveOrchestratorNotes200JSONResponse(out), nil
}

// SetOrchestratorTime sets a time to wake at.
func (h *Handlers) SetOrchestratorTime(ctx context.Context, req gen.SetOrchestratorTimeRequestObject) (gen.SetOrchestratorTimeResponseObject, error) {
	var out gen.SetOrchestratorTime201JSONResponse
	err := h.inTurn(ctx, req.TurnId, func(tx *engine.Tx, turn sqlcgen.OrchestratorTurn) error {
		if err := openOnly(turn); err != nil {
			return err
		}
		if err := noNUL(req.Body); err != nil {
			return err
		}
		q := tx.Queries()
		set := []gen.OrchestratorTimeSet{*req.Body}
		if err := checkTimes(ctx, q, gen.OrchestratorTurnResult{SetTimes: &set}, h.gate.svc.Now()); err != nil {
			return refused(err)
		}
		id, err := q.InsertTime(ctx, sqlcgen.InsertTimeParams{At: req.Body.At, Note: req.Body.Note, TurnID: turn.ID})
		if err != nil {
			return fmt.Errorf("store a time: %w", err)
		}
		out.Id = id
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: turn.ID})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DropOrchestratorTime drops an open time.
func (h *Handlers) DropOrchestratorTime(ctx context.Context, req gen.DropOrchestratorTimeRequestObject) (gen.DropOrchestratorTimeResponseObject, error) {
	err := h.inTurn(ctx, req.TurnId, func(tx *engine.Tx, turn sqlcgen.OrchestratorTurn) error {
		if err := openOnly(turn); err != nil {
			return err
		}
		n, err := tx.Queries().DropTime(ctx, req.TimeId)
		if err != nil {
			return fmt.Errorf("drop a time: %w", err)
		}
		if n == 0 {
			return problem.ErrNotFound
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: turn.ID})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.DropOrchestratorTime204Response{}, nil
}

// CloseOrchestratorQuestion closes a question or card that no longer matters.
func (h *Handlers) CloseOrchestratorQuestion(ctx context.Context, req gen.CloseOrchestratorQuestionRequestObject) (gen.CloseOrchestratorQuestionResponseObject, error) {
	err := h.inTurn(ctx, req.TurnId, func(tx *engine.Tx, turn sqlcgen.OrchestratorTurn) error {
		if err := openOnly(turn); err != nil {
			return err
		}
		if err := noNUL(req.Body); err != nil {
			return err
		}
		q := tx.Queries()
		row, err := q.GetQuestionForUpdate(ctx, req.QuestionId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock the question: %w", err)
		}
		if row.State != string(gen.QuestionOpen) {
			return problem.Conflict("The question is not open any more.")
		}
		if _, err := q.CloseQuestion(ctx, sqlcgen.CloseQuestionParams{ID: row.ID, Reason: &req.Body.Reason}); err != nil {
			return fmt.Errorf("close a question: %w", err)
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: row.ID})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.CloseOrchestratorQuestion204Response{}, nil
}

// session says what the session outside does, for the page of the
// conversation.
func (h *Handlers) session(ctx context.Context, q *sqlcgen.Queries) (*gen.OrchestratorSession, error) {
	w, err := q.GetOrchestratorWait(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the wait: %w", err)
	}
	newest, err := q.GetNewestExternalTurn(ctx)
	found := err == nil
	if err != nil && !db.IsNoRows(err) {
		return nil, fmt.Errorf("read the newest turn: %w", err)
	}
	var (
		state gen.OrchestratorSessionState
		since *time.Time
	)
	switch {
	case found && newest.State == string(gen.TurnRunning):
		state, since = gen.SessionWorking, &newest.CreatedAt
	// The newest wait got its turn and ended with it.
	case found && w.WaitID != nil && newest.WaitID != nil && *newest.WaitID == *w.WaitID:
		state, since = gen.SessionNone, &newest.UpdatedAt
	case w.WaitSeenAt != nil && h.gate.svc.Now().Sub(*w.WaitSeenAt) < waitFresh:
		state, since = gen.SessionWaiting, w.WaitSeenAt
	default:
		state, since = gen.SessionNone, w.WaitSeenAt
	}
	out := &gen.OrchestratorSession{}
	if err := remarshal(map[string]any{"state": state, "since": since}, out); err != nil {
		return nil, err
	}
	return out, nil
}
