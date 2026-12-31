// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"net/http"
	"net/url"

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
	err := walkPages(ctx, c, opinionsPath(task), url.Values{}, allPages, func(page gen.OpinionRoundList) (int, *string) {
		out = append(out, page.Items...)
		return len(page.Items), page.NextCursor
	})
	if err != nil {
		return nil, err
	}
	return out, nil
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

// SetOpinionRuns replaces the setting opinion_runs. An empty list clears it. It sends no other field, so
// the server keeps them.
func (c *Client) SetOpinionRuns(ctx context.Context, runs []gen.RunChoice) (gen.Settings, error) {
	if runs == nil {
		runs = []gen.RunChoice{}
	}
	var out gen.Settings
	err := c.do(ctx, http.MethodPut, "/settings", nil, settingsRuns{OpinionRuns: &runs}, &out)
	return out, err
}
