// SPDX-License-Identifier: Elastic-2.0

// Package message serves the messages of a person: one field for everything
// that windkraft sorts in one short agent run into a task, a chat or a message
// of an open chat. This package stores the messages, serves the operations and
// performs the checked result of the sorting. It does not run an agent.
package message

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// Handlers implements the message operations of the contract.
type Handlers struct {
	pool *pgxpool.Pool
	bus  events.Bus
	wake func()
}

// NewHandlers returns the handlers on a pool and the event bus. wake asks the
// scheduler to look for pending messages at once. It may be nil.
func NewHandlers(pool *pgxpool.Pool, bus events.Bus, wake func()) *Handlers {
	if wake == nil {
		wake = func() {}
	}
	return &Handlers{pool: pool, bus: bus, wake: wake}
}

// userOf returns the signed-in person of the request, with a session or a
// personal token.
func userOf(ctx context.Context) (uuid.UUID, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok || u.ID == uuid.Nil {
		return uuid.Nil, problem.ErrUnauthenticated
	}
	return u.ID, nil
}

// errNoProfile is the refusal while no agent profile is set for chats: a
// message would never be sorted.
func errNoProfile() error {
	return problem.Conflict("Messages are off: no agent profile is set for chats")
}

// PostMessage stores a message of the person, which the scheduler then sorts.
func (h *Handlers) PostMessage(ctx context.Context, req gen.PostMessageRequestObject) (gen.PostMessageResponseObject, error) {
	user, err := userOf(ctx)
	if err != nil {
		return nil, err
	}
	var out gen.Message
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		settings, err := q.GetSettings(ctx)
		if err != nil {
			return fmt.Errorf("read settings: %w", err)
		}
		if settings.InitiativeAgentProfile == nil {
			return errNoProfile()
		}
		id, err := q.InsertMessage(ctx, sqlcgen.InsertMessageParams{Body: req.Body.Body, CreatedByUserID: user})
		if err != nil {
			return fmt.Errorf("insert message: %w", err)
		}
		out, err = load(ctx, q, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindMessage, ID: out.Id})
	h.wake()
	return gen.PostMessage201JSONResponse(out), nil
}

// ListMessages returns a page of the messages of the signed-in person, newest first.
func (h *Handlers) ListMessages(ctx context.Context, req gen.ListMessagesRequestObject) (gen.ListMessagesResponseObject, error) {
	user, err := userOf(ctx)
	if err != nil {
		return nil, err
	}
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	rows, err := sqlcgen.New(h.pool).ListMessagesOfUser(ctx, sqlcgen.ListMessagesOfUserParams{
		UserID: user, HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID, PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.ListMessagesOfUserRow) page.Cursor { return page.Cursor{ID: r.ID} })
	items := make([]gen.Message, 0, len(rows))
	for _, r := range rows {
		items = append(items, convert(sqlcgen.GetMessageRow(r)))
	}
	return gen.ListMessages200JSONResponse{Items: items, NextCursor: next}, nil
}

// GetMessage returns one message of the signed-in person. The message of
// another person does not exist for them.
func (h *Handlers) GetMessage(ctx context.Context, req gen.GetMessageRequestObject) (gen.GetMessageResponseObject, error) {
	user, err := userOf(ctx)
	if err != nil {
		return nil, err
	}
	row, err := sqlcgen.New(h.pool).GetMessage(ctx, req.MessageId)
	if db.IsNoRows(err) || (err == nil && row.CreatedByUserID != user) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get message: %w", err)
	}
	return gen.GetMessage200JSONResponse(convert(row)), nil
}

// RetryMessage puts a message whose sorting failed back in the queue.
func (h *Handlers) RetryMessage(ctx context.Context, req gen.RetryMessageRequestObject) (gen.RetryMessageResponseObject, error) {
	user, err := userOf(ctx)
	if err != nil {
		return nil, err
	}
	var out gen.Message
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		row, err := q.GetMessageForUpdate(ctx, req.MessageId)
		if db.IsNoRows(err) || (err == nil && row.CreatedByUserID != user) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock message: %w", err)
		}
		if row.State != StateFailed {
			return problem.Conflict("The sorting of this message did not fail")
		}
		settings, err := q.GetSettings(ctx)
		if err != nil {
			return fmt.Errorf("read settings: %w", err)
		}
		if settings.InitiativeAgentProfile == nil {
			return errNoProfile()
		}
		if _, err := q.RetryMessage(ctx, row.ID); err != nil {
			return fmt.Errorf("retry message: %w", err)
		}
		out, err = load(ctx, q, row.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.bus.Publish(events.Event{Kind: events.KindMessage, ID: out.Id})
	h.wake()
	return gen.RetryMessage200JSONResponse(out), nil
}
