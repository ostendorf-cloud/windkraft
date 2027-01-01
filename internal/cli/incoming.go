// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// ListSources returns every source, following the cursor, and the kinds the
// server has credentials for.
func (c *Client) ListSources(ctx context.Context) (gen.SourceList, error) {
	out := gen.SourceList{Items: []gen.Source{}, AvailableKinds: []gen.SourceKind{}}
	err := walkPages(ctx, c, "/sources", url.Values{}, allPages, func(page gen.SourceList) (int, *string) {
		out.Items = append(out.Items, page.Items...)
		out.AvailableKinds = page.AvailableKinds
		return len(page.Items), page.NextCursor
	})
	if err != nil {
		return gen.SourceList{}, err
	}
	return out, nil
}

// GetSource returns one source.
func (c *Client) GetSource(ctx context.Context, id uuid.UUID) (gen.Source, error) {
	var out gen.Source
	err := c.do(ctx, http.MethodGet, "/sources/"+id.String(), nil, nil, &out)
	return out, err
}

// CreateSource adds a source.
func (c *Client) CreateSource(ctx context.Context, in gen.SourceCreate) (gen.Source, error) {
	var out gen.Source
	err := c.do(ctx, http.MethodPost, "/sources", nil, in, &out)
	return out, err
}

// UpdateSource changes a source. A nil field of in is not sent and stays.
func (c *Client) UpdateSource(ctx context.Context, id uuid.UUID, in gen.SourceUpdate) (gen.Source, error) {
	var out gen.Source
	err := c.do(ctx, http.MethodPatch, "/sources/"+id.String(), nil, in, &out)
	return out, err
}

// DeleteSource removes a source without items.
func (c *Client) DeleteSource(ctx context.Context, id uuid.UUID) error {
	return c.do(ctx, http.MethodDelete, "/sources/"+id.String(), nil, nil, nil)
}

// ListIncomingItems returns the newest items, at most limit, in one state or
// in every state when state is empty.
func (c *Client) ListIncomingItems(ctx context.Context, state gen.IncomingState, limit int) (gen.IncomingItemList, error) {
	out := gen.IncomingItemList{Items: []gen.IncomingItem{}}
	q := url.Values{}
	if state != "" {
		q.Set("state", string(state))
	}
	err := walkPages(ctx, c, "/incoming", q, limit, func(page gen.IncomingItemList) (int, *string) {
		out.Items = append(out.Items, page.Items...)
		out.WaitingCount = page.WaitingCount
		out.NextCursor = page.NextCursor
		return len(page.Items), page.NextCursor
	})
	if err != nil {
		return gen.IncomingItemList{}, err
	}
	return out, nil
}
