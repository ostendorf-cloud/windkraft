// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// There is no method for the approval of a concept. The API refuses it with a
// token, and a client of a person or of an agent has no way to give it.

// InitiativeFilter narrows ListInitiatives.
type InitiativeFilter struct {
	States []gen.InitiativeState
}

func (f InitiativeFilter) query(limit int, cursor string) url.Values {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	for _, s := range f.States {
		q.Add("state", string(s))
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q
}

// ListInitiatives returns at most limit initiatives, newest first.
func (c *Client) ListInitiatives(ctx context.Context, states []gen.InitiativeState, limit int) ([]gen.InitiativeSummary, error) {
	var out []gen.InitiativeSummary
	cursor := ""
	for len(out) < limit {
		var page gen.InitiativeList
		q := InitiativeFilter{States: states}.query(min(limit-len(out), pageSize), cursor)
		if err := c.do(ctx, http.MethodGet, "/initiatives", q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// GetInitiative returns one initiative by its ID.
func (c *Client) GetInitiative(ctx context.Context, id uuid.UUID) (gen.Initiative, error) {
	var out gen.Initiative
	err := c.do(ctx, http.MethodGet, "/initiatives/"+id.String(), nil, nil, &out)
	return out, err
}

// FindInitiative returns the initiative a person names by ID or by number
// (`12` or `#12`). The API has no lookup by number, so the client walks the
// list, newest first.
func (c *Client) FindInitiative(ctx context.Context, ref string) (gen.Initiative, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "#"))
	if id, err := uuid.Parse(ref); err == nil {
		return c.GetInitiative(ctx, id)
	}
	number, err := strconv.Atoi(ref)
	if err != nil || number < 1 {
		return gen.Initiative{}, fmt.Errorf("%q is neither an initiative ID nor an initiative number", ref)
	}
	cursor := ""
	for range maxNumberPages {
		var page gen.InitiativeList
		if err := c.do(ctx, http.MethodGet, "/initiatives", InitiativeFilter{}.query(pageSize, cursor), nil, &page); err != nil {
			return gen.Initiative{}, err
		}
		for _, i := range page.Items {
			if i.Number == number {
				return c.GetInitiative(ctx, i.Id)
			}
		}
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	return gen.Initiative{}, fmt.Errorf("no initiative with the number %d", number)
}

// CreateInitiative files an initiative.
func (c *Client) CreateInitiative(ctx context.Context, in gen.CreateInitiative) (gen.Initiative, error) {
	var out gen.Initiative
	err := c.do(ctx, http.MethodPost, "/initiatives", nil, in, &out)
	return out, err
}

// SaveInitiativeRound saves a round of questions or a concept.
func (c *Client) SaveInitiativeRound(ctx context.Context, id uuid.UUID, in gen.SaveRound) (gen.Initiative, error) {
	var out gen.Initiative
	err := c.do(ctx, http.MethodPost, "/initiatives/"+id.String()+"/rounds", nil, in, &out)
	return out, err
}

// AnswerInitiativeRound answers the open round of questions.
func (c *Client) AnswerInitiativeRound(ctx context.Context, id uuid.UUID, in gen.AnswerRound) (gen.Initiative, error) {
	var out gen.Initiative
	err := c.do(ctx, http.MethodPost, "/initiatives/"+id.String()+"/answers", nil, in, &out)
	return out, err
}

// RequestInitiativeChanges asks for changes of the concept of the version.
func (c *Client) RequestInitiativeChanges(ctx context.Context, id uuid.UUID, in gen.RequestChanges) (gen.Initiative, error) {
	var out gen.Initiative
	err := c.do(ctx, http.MethodPost, "/initiatives/"+id.String()+"/request-changes", nil, in, &out)
	return out, err
}

// CancelInitiative cancels an initiative.
func (c *Client) CancelInitiative(ctx context.Context, id uuid.UUID) (gen.Initiative, error) {
	var out gen.Initiative
	err := c.do(ctx, http.MethodPost, "/initiatives/"+id.String()+"/cancel", nil, nil, &out)
	return out, err
}

// RetryInitiativeTurn repeats the failed newest turn of an initiative.
func (c *Client) RetryInitiativeTurn(ctx context.Context, id uuid.UUID) (gen.Initiative, error) {
	var out gen.Initiative
	err := c.do(ctx, http.MethodPost, "/initiatives/"+id.String()+"/retry-turn", nil, nil, &out)
	return out, err
}

// ListInboxDone returns at most limit finished tasks the person has not seen,
// and the number of all of them.
func (c *Client) ListInboxDone(ctx context.Context, limit int) ([]gen.InboxDoneItem, int, error) {
	var out []gen.InboxDoneItem
	total := 0
	cursor := ""
	for len(out) < limit {
		q := url.Values{"limit": {strconv.Itoa(min(limit-len(out), pageSize))}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.InboxDoneList
		if err := c.do(ctx, http.MethodGet, "/inbox/done", q, nil, &page); err != nil {
			return nil, 0, err
		}
		total = page.Total
		out = append(out, page.Items...)
		if page.NextCursor == nil || *page.NextCursor == "" || len(page.Items) == 0 {
			break
		}
		cursor = *page.NextCursor
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, total, nil
}

// IsProblem reports whether err is an answer of the server with this code.
func IsProblem(err error, code gen.ErrorCode) bool {
	var p *ProblemError
	return errors.As(err, &p) && p.Code == code
}

// WithLatestRound returns the initiative with only its latest round, for an
// answer that stays small. The rounds before it are dropped.
func WithLatestRound(in gen.Initiative) gen.Initiative {
	if len(in.Rounds) > 1 {
		in.Rounds = in.Rounds[len(in.Rounds)-1:]
	}
	return in
}
