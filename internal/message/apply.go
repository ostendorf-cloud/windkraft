// SPDX-License-Identifier: Elastic-2.0

package message

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/initiative"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/task"
)

// Applier performs the checked result of a sorting. It does the same as a
// person would do with the same fields: it creates a task, opens a chat or adds
// a message to an open chat, in the author's name.
type Applier struct{}

var _ engine.SortActions = Applier{}

// Apply performs the one action of the result in the transaction of the caller,
// which holds the lock of the message. A refusal of the rules, such as an
// archived project or a chat that is over, is a *problem.Error and writes
// nothing: the caller fails the sorting with its text. The caller publishes the
// change of the message.
func (Applier) Apply(ctx context.Context, tx *engine.Tx, msg sqlcgen.Message, res gen.MessageSortResult) (engine.SortedAs, error) {
	q := tx.Queries()
	switch res.Outcome {
	case gen.MessageSortOutcomeTask:
		user := msg.CreatedByUserID
		body := gen.TaskCreate{ProjectId: *res.ProjectId, Title: *res.Title, Description: res.Description, Priority: res.Priority}
		row, err := task.Create(ctx, tx, engine.Person(&user), body)
		if err != nil {
			return engine.SortedAs{}, refusal(err, "The project of the task")
		}
		return engine.SortedAs{Action: ActionTask, TaskID: &row.ID}, nil
	case gen.MessageSortOutcomeChat:
		row, err := initiative.Open(ctx, q, msg.CreatedByUserID, *res.Title, *res.Idea)
		if err != nil {
			return engine.SortedAs{}, err
		}
		tx.Publish(events.Event{Kind: events.KindInitiative, ID: row.ID})
		return engine.SortedAs{Action: ActionChat, InitiativeID: &row.ID}, nil
	case gen.MessageSortOutcomeContinue:
		number := *res.InitiativeNumber
		id, err := q.GetInitiativeIDByNumber(ctx, number)
		if db.IsNoRows(err) {
			return engine.SortedAs{}, problem.InvalidState("The chat #" + strconv.FormatInt(number, 10) + " does not exist")
		}
		if err != nil {
			return engine.SortedAs{}, fmt.Errorf("look up chat: %w", err)
		}
		row, err := initiative.Lock(ctx, q, id)
		if err != nil {
			return engine.SortedAs{}, err
		}
		if err := initiative.AddMessage(ctx, q, row, msg.CreatedByUserID, *res.Text); err != nil {
			return engine.SortedAs{}, err
		}
		tx.Publish(events.Event{Kind: events.KindInitiative, ID: row.ID})
		return engine.SortedAs{Action: ActionContinue, InitiativeID: &row.ID}, nil
	case gen.MessageSortOutcomeBlocked:
		// A blocked result does nothing: the caller fails the sorting.
	}
	return engine.SortedAs{}, problem.InvalidState("The outcome " + string(res.Outcome) + " does nothing")
}

// refusal gives a refusal of the task rules a text that says what is wrong.
func refusal(err error, subject string) error {
	var pe *problem.Error
	if !errors.As(err, &pe) {
		return err
	}
	for _, f := range pe.Fields {
		if f.Code == gen.UnknownProject {
			return problem.InvalidState(subject + " does not exist.")
		}
		if f.Code == gen.ArchivedProject {
			return problem.InvalidState(subject + " is archived.")
		}
	}
	return err
}
