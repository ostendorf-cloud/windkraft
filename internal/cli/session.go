// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// messageHeader names the message of a person that a write answers.
const messageHeader = "Windkraft-Message"

// The writes of a turn are no actions of the orchestrator, so they carry a
// fixed reason when the caller gives none.
const (
	reasonWait          = "Wait for the next turn."
	reasonTurnMessage   = "Write a message into the conversation."
	reasonSaveNotes     = "Save the notes of the turn."
	reasonSetTime       = "Set a time to look again."
	reasonDropTime      = "Drop a time to look again."
	reasonCloseQuestion = "Close a question of the conversation."
)

type messageKey struct{}

// ContextWithMessage returns a context whose writes name the message of a
// person they answer.
func ContextWithMessage(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, messageKey{}, id)
}

// WithMessage sets the message the writes of the client answer and returns it.
func (c *Client) WithMessage(id string) *Client {
	c.message = id
	return c
}

func (c *Client) setMessage(ctx context.Context, req *http.Request) {
	id := c.message
	if v, ok := ctx.Value(messageKey{}).(string); ok && strings.TrimSpace(v) != "" {
		id = v
	}
	if id = strings.TrimSpace(id); id != "" {
		req.Header.Set(messageHeader, id)
	}
}

// ParseAt reads a time in RFC 3339, or a duration from now.
func ParseAt(v string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(v); err == nil {
		return now.Add(d).UTC(), nil
	}
	at, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is no time: use one such as 2026-01-02T15:04:05Z or a duration such as 2h", v)
	}
	return at, nil
}

// UnreachableError says that no answer of the server arrived.
type UnreachableError struct{ Err error }

// Error says why the server could not be reached.
func (e *UnreachableError) Error() string { return "call the server: " + e.Err.Error() }

// Unwrap returns the cause.
func (e *UnreachableError) Unwrap() error { return e.Err }

// Temporary says whether the same call can work later: the server was not
// reached, is busy or failed.
func Temporary(err error) bool {
	var unreachable *UnreachableError
	if errors.As(err, &unreachable) {
		return true
	}
	var p *ProblemError
	return errors.As(err, &p) && (p.Status == http.StatusTooManyRequests || p.Status >= http.StatusInternalServerError)
}

// turnContext gives a write of a turn its fixed reason.
func (c *Client) turnContext(ctx context.Context, fixed string) context.Context {
	if given, _ := ctx.Value(reasonKey{}).(string); strings.TrimSpace(given) != "" || strings.TrimSpace(c.reason) != "" {
		return ctx
	}
	return ContextWithReason(ctx, fixed)
}

func turnPath(turn uuid.UUID, rest string) string {
	return "/orchestrator/turns/" + turn.String() + "/" + rest
}

// TakeTurn asks once for the next turn of a session outside. Without a wait it
// starts one, and the answer names it for the next question.
func (c *Client) TakeTurn(ctx context.Context, wait *uuid.UUID) (gen.OrchestratorDelivery, error) {
	var out gen.OrchestratorDelivery
	err := c.do(c.turnContext(ctx, reasonWait), http.MethodPost, "/orchestrator/turns", nil, gen.OrchestratorTakeTurn{WaitId: wait}, &out)
	return out, err
}

// GetOrchestratorBrief returns the brief of a session outside and changes
// nothing.
func (c *Client) GetOrchestratorBrief(ctx context.Context) (gen.OrchestratorBrief, error) {
	var out gen.OrchestratorBrief
	err := c.do(ctx, http.MethodGet, "/orchestrator/brief", nil, nil, &out)
	return out, err
}

// WriteTurnMessage writes the message of a turn. in has the shape of
// gen.OrchestratorTurnMessage.
func (c *Client) WriteTurnMessage(ctx context.Context, turn uuid.UUID, in any) (gen.OrchestratorMessage, error) {
	var out gen.OrchestratorMessage
	err := c.do(c.turnContext(ctx, reasonTurnMessage), http.MethodPost, turnPath(turn, "message"), nil, in, &out)
	return out, err
}

// SaveTurnNotes saves the notes and ends the turn. in has the shape of
// gen.OrchestratorNotes.
func (c *Client) SaveTurnNotes(ctx context.Context, turn uuid.UUID, in any) (gen.OrchestratorTurn, error) {
	var out gen.OrchestratorTurn
	err := c.do(c.turnContext(ctx, reasonSaveNotes), http.MethodPut, turnPath(turn, "notes"), nil, in, &out)
	return out, err
}

// SetTurnTime sets a time at which the orchestrator looks again.
func (c *Client) SetTurnTime(ctx context.Context, turn uuid.UUID, in gen.OrchestratorTimeSet) (gen.OrchestratorTimeCreated, error) {
	var out gen.OrchestratorTimeCreated
	err := c.do(c.turnContext(ctx, reasonSetTime), http.MethodPost, turnPath(turn, "times"), nil, in, &out)
	return out, err
}

// DropTurnTime drops a time.
func (c *Client) DropTurnTime(ctx context.Context, turn, id uuid.UUID) error {
	return c.do(c.turnContext(ctx, reasonDropTime), http.MethodDelete, turnPath(turn, "times/"+id.String()), nil, nil, nil)
}

// CloseTurnQuestion closes a question or a card that needs no answer any more.
func (c *Client) CloseTurnQuestion(ctx context.Context, turn, id uuid.UUID, reason string) error {
	return c.do(c.turnContext(ctx, reasonCloseQuestion), http.MethodPost, turnPath(turn, "questions/"+id.String()+"/close"), nil,
		gen.OrchestratorQuestionClose{Reason: reason}, nil)
}

// CreateOrchestratorRule adds a rule. With the token of the orchestrator it
// waits for a person and the error is a ProposedError.
func (c *Client) CreateOrchestratorRule(ctx context.Context, in gen.OrchestratorRuleCreate) (gen.OrchestratorRule, error) {
	var out gen.OrchestratorRule
	err := c.do(ctx, http.MethodPost, "/orchestrator/rules", nil, in, &out)
	return out, err
}

// UpdateOrchestratorRule changes a rule, like CreateOrchestratorRule.
func (c *Client) UpdateOrchestratorRule(ctx context.Context, id uuid.UUID, in gen.OrchestratorRuleUpdate) (gen.OrchestratorRule, error) {
	var out gen.OrchestratorRule
	err := c.do(ctx, http.MethodPatch, "/orchestrator/rules/"+id.String(), nil, in, &out)
	return out, err
}
