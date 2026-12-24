// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const messagesPath = "/orchestrator/messages"

// PostMessage writes into the conversation.
func (c *Client) PostMessage(ctx context.Context, body string) (gen.OrchestratorMessage, error) {
	var out gen.OrchestratorMessage
	err := c.do(ctx, http.MethodPost, messagesPath, nil, gen.OrchestratorMessageCreate{Body: body}, &out)
	return out, err
}

// ListMessages returns at most limit messages of the conversation, newest
// first. search narrows them to those with every word of it.
func (c *Client) ListMessages(ctx context.Context, limit int, search string) ([]gen.OrchestratorMessage, error) {
	var out []gen.OrchestratorMessage
	cursor := ""
	for len(out) < limit {
		q := url.Values{"limit": {strconv.Itoa(min(limit-len(out), pageSize))}}
		if search != "" {
			q.Set("q", search)
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.OrchestratorMessageList
		if err := c.do(ctx, http.MethodGet, messagesPath, q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	return out, nil
}

// GetMessage returns one message of the conversation with its whole text.
func (c *Client) GetMessage(ctx context.Context, id uuid.UUID) (gen.OrchestratorMessage, error) {
	var out gen.OrchestratorMessage
	err := c.do(ctx, http.MethodGet, messagesPath+"/"+id.String(), nil, nil, &out)
	return out, err
}

// ListOrchestratorRules returns the rules of the person for the orchestrator.
func (c *Client) ListOrchestratorRules(ctx context.Context) ([]gen.OrchestratorRule, error) {
	var out gen.OrchestratorRuleList
	err := c.do(ctx, http.MethodGet, "/orchestrator/rules", nil, nil, &out)
	return out.Items, err
}

// ListOrchestratorTurns returns at most limit turns, newest first.
func (c *Client) ListOrchestratorTurns(ctx context.Context, limit int) ([]gen.OrchestratorTurn, error) {
	var out []gen.OrchestratorTurn
	cursor := ""
	for len(out) < limit {
		q := url.Values{"limit": {strconv.Itoa(min(limit-len(out), pageSize))}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.OrchestratorTurnList
		if err := c.do(ctx, http.MethodGet, "/orchestrator/turns", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	return out, nil
}

// TurnOver reports whether a turn does nothing any more.
func TurnOver(t gen.OrchestratorTurn) bool {
	return t.State == gen.TurnDone || t.State == gen.TurnFailed || t.State == gen.TurnDropped
}

// WhatCameOf says in a few words what came of a message.
func WhatCameOf(m gen.OrchestratorMessage) string {
	if len(m.Actions) == 0 && len(m.Questions) == 0 {
		if m.Author == gen.AuthorPerson && m.TurnId == nil {
			return "waiting"
		}
		return "-"
	}
	out := ""
	add := func(s string) {
		if out != "" {
			out += ", "
		}
		out += s
	}
	for _, a := range m.Actions {
		text := a.Operation
		if a.Task != nil {
			text += " #" + strconv.Itoa(a.Task.Number)
		}
		switch {
		case a.State != gen.ActionDone:
			text += " (" + string(a.State) + ")"
		// A round that started is done as an action, so its own state says more.
		case a.Round != nil && *a.Round != gen.OpinionRoundStateDone:
			text += " (round " + string(*a.Round) + ")"
		}
		add(text)
	}
	for _, q := range m.Questions {
		add(string(q.Kind) + " " + string(q.State))
	}
	return out
}
