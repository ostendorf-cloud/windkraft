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

// PostMessage sends a message that windkraft sorts into a task or a chat.
func (c *Client) PostMessage(ctx context.Context, body string) (gen.Message, error) {
	var out gen.Message
	err := c.do(ctx, http.MethodPost, "/messages", nil, gen.CreateMessage{Body: body}, &out)
	return out, err
}

// ListMessages returns at most limit messages of the signed-in person, newest first.
func (c *Client) ListMessages(ctx context.Context, limit int) ([]gen.Message, error) {
	var out []gen.Message
	cursor := ""
	for len(out) < limit {
		q := url.Values{"limit": {strconv.Itoa(min(limit-len(out), pageSize))}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.MessageList
		if err := c.do(ctx, http.MethodGet, "/messages", q, nil, &page); err != nil {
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

// GetMessage returns one message of the signed-in person by its ID.
func (c *Client) GetMessage(ctx context.Context, id uuid.UUID) (gen.Message, error) {
	var out gen.Message
	err := c.do(ctx, http.MethodGet, "/messages/"+id.String(), nil, nil, &out)
	return out, err
}

// Sorted reports whether the sorting of the message is over: it did something
// with the message or it failed.
func Sorted(m gen.Message) bool {
	return m.State == gen.MessageStateSorted || m.State == gen.MessageStateFailed
}

// WhatHappened says in a few words what the sorting did with a message.
func WhatHappened(m gen.Message) string {
	switch {
	case m.State == gen.MessageStateFailed && m.FailureDetail != nil:
		return "sorting failed: " + *m.FailureDetail
	case m.State == gen.MessageStateFailed:
		return "sorting failed"
	case m.State != gen.MessageStateSorted || m.Action == nil:
		return "sorting"
	case *m.Action == gen.MessageActionTask && m.TaskNumber != nil:
		return "task #" + strconv.FormatInt(*m.TaskNumber, 10)
	case *m.Action == gen.MessageActionChat && m.InitiativeNumber != nil:
		return "new chat #" + strconv.FormatInt(*m.InitiativeNumber, 10)
	case *m.Action == gen.MessageActionContinue && m.InitiativeNumber != nil:
		return "added to chat #" + strconv.FormatInt(*m.InitiativeNumber, 10)
	}
	return string(m.State)
}
