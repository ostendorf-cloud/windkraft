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

// MinOpinionModels and MaxOpinionModels bound the models of a round.
const (
	MinOpinionModels = 2
	MaxOpinionModels = 5
)

func opinionsPath(task uuid.UUID) string { return "/tasks/" + task.String() + "/opinions" }

// ListOpinionRounds returns the rounds of a task, newest first.
func (c *Client) ListOpinionRounds(ctx context.Context, task uuid.UUID) ([]gen.OpinionRound, error) {
	out := []gen.OpinionRound{}
	cursor := ""
	for {
		q := url.Values{"limit": {strconv.Itoa(pageSize)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.OpinionRoundList
		if err := c.do(ctx, http.MethodGet, opinionsPath(task), q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil {
			return out, nil
		}
		cursor = *page.NextCursor
	}
}

// AskModels starts a round on a task. Without models the server asks those of
// the setting opinion_runs.
func (c *Client) AskModels(ctx context.Context, task uuid.UUID, models []gen.RunChoice) (gen.OpinionRound, error) {
	var in gen.OpinionRoundRequest
	if len(models) > 0 {
		in.Models = &models
	}
	var out gen.OpinionRound
	err := c.do(ctx, http.MethodPost, opinionsPath(task), nil, in, &out)
	return out, err
}

// SetOpinionRuns replaces the setting opinion_runs. An empty list clears it.
// Like SetRuns it leaves the other choices and the switch out, so the server
// keeps them.
func (c *Client) SetOpinionRuns(ctx context.Context, runs []gen.RunChoice) (gen.Settings, error) {
	cur, err := c.GetSettings(ctx)
	if err != nil {
		return gen.Settings{}, err
	}
	if runs == nil {
		runs = []gen.RunChoice{}
	}
	in := settingsRuns{
		SuggestionProjects: cur.SuggestionProjects,
		IndependentFamily:  cur.IndependentFamily,
		TaskLimits:         cur.TaskLimits,
		OpinionRuns:        &runs,
	}
	var out gen.Settings
	err = c.do(ctx, http.MethodPut, "/settings", nil, in, &out)
	return out, err
}
