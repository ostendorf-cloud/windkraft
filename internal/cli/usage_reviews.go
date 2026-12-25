// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const usageReviewsPath = "/usage/reviews"

// ListUsageReviews returns the newest reviews of the usage, at most limit.
func (c *Client) ListUsageReviews(ctx context.Context, limit int) ([]gen.UsageReview, error) {
	out := []gen.UsageReview{}
	cursor := ""
	for len(out) < limit {
		q := url.Values{"limit": {strconv.Itoa(min(limit-len(out), pageSize))}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var page gen.UsageReviewList
		if err := c.do(ctx, http.MethodGet, usageReviewsPath, q, nil, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Items...)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	return out, nil
}

// GetUsageReview returns one review with its numbers.
func (c *Client) GetUsageReview(ctx context.Context, id uuid.UUID) (gen.UsageReview, error) {
	var out gen.UsageReview
	err := c.do(ctx, http.MethodGet, usageReviewsPath+"/"+id.String(), nil, nil, &out)
	return out, err
}

// FindUsageReview returns the review with the ID, or the newest one for an
// empty text.
func (c *Client) FindUsageReview(ctx context.Context, ref string) (gen.UsageReview, error) {
	if ref != "" {
		id, err := uuid.Parse(ref)
		if err != nil {
			return gen.UsageReview{}, errors.New("a usage review is named by its ID")
		}
		return c.GetUsageReview(ctx, id)
	}
	list, err := c.ListUsageReviews(ctx, 1)
	if err != nil {
		return gen.UsageReview{}, err
	}
	if len(list) == 0 {
		return gen.UsageReview{}, errors.New("there is no usage review yet")
	}
	return c.GetUsageReview(ctx, list[0].Id)
}

// RequestUsageReview starts a review. Without a range it covers the last 7 days.
func (c *Client) RequestUsageReview(ctx context.Context, in gen.UsageReviewRequest) (gen.UsageReview, error) {
	var out gen.UsageReview
	err := c.do(ctx, http.MethodPost, usageReviewsPath, nil, in, &out)
	return out, err
}

// CreateUsageReviewTask creates a task from the proposal of a finding.
func (c *Client) CreateUsageReviewTask(ctx context.Context, review uuid.UUID, number int, in gen.UsageReviewTaskRequest) (gen.Task, error) {
	var out gen.Task
	path := usageReviewsPath + "/" + review.String() + "/findings/" + strconv.Itoa(number) + "/task"
	err := c.do(ctx, http.MethodPost, path, nil, in, &out)
	return out, err
}

// UsageReviewChange is a change of the setting of the usage review. What is nil
// or false stays.
type UsageReviewChange struct {
	Weekly   *bool
	Run      *gen.RunChoice
	ClearRun bool
}

// SetUsageReview changes the setting of the usage review and returns the
// settings as the server has them then. The other choices are left out, so the
// server keeps them.
func (c *Client) SetUsageReview(ctx context.Context, change UsageReviewChange) (gen.Settings, error) {
	cur, err := c.GetSettings(ctx)
	if err != nil {
		return gen.Settings{}, err
	}
	// The server replaces the object, so what stays is sent as it is.
	review := gen.UsageReviewSettings{}
	if cur.UsageReview != nil {
		review = *cur.UsageReview
	}
	if change.Weekly != nil {
		review.Weekly = *change.Weekly
	}
	if change.Run != nil {
		review.Run = change.Run
	}
	if change.ClearRun {
		review.Run = nil
	}
	var out gen.Settings
	err = c.do(ctx, http.MethodPut, "/settings", nil, settingsRuns{UsageReview: &review}, &out)
	return out, err
}
