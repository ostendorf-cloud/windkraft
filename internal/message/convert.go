// SPDX-License-Identifier: Elastic-2.0

package message

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// The states of a message.
const (
	StatePending = "pending"
	StateRunning = "running"
	StateSorted  = "sorted"
	StateFailed  = "failed"
)

// The actions of a sorting.
const (
	ActionTask     = "task"
	ActionChat     = "chat"
	ActionContinue = "continue"
)

// load reads a message in the form of the contract.
func load(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (gen.Message, error) {
	row, err := q.GetMessage(ctx, id)
	if err != nil {
		return gen.Message{}, fmt.Errorf("load message: %w", err)
	}
	return convert(row), nil
}

func convert(r sqlcgen.GetMessageRow) gen.Message {
	m := gen.Message{
		Id: r.ID, Body: r.Body, State: gen.MessageState(r.State), TaskId: r.TaskID, TaskNumber: r.TaskNumber,
		InitiativeId: r.InitiativeID, InitiativeNumber: r.InitiativeNumber, Comment: r.Comment,
		FailureDetail: r.FailureDetail, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.Action != nil {
		a := gen.MessageAction(*r.Action)
		m.Action = &a
	}
	return m
}
