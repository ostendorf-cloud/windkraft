// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

const allPages = -1

// A page can lose every item after the server selects its keys. Only the
// cursor tells us whether more keys remain. consume returns the number of
// items kept and the next cursor, or nil to stop early.
func walkPages[P any](ctx context.Context, c *Client, path string, q url.Values, limit int, consume func(P) (int, *string)) error {
	seen := make(map[string]struct{})
	for {
		size := pageSize
		if limit != allPages {
			size = min(size, limit)
		}
		q.Set("limit", strconv.Itoa(size))
		var page P
		if err := c.do(ctx, http.MethodGet, path, q, nil, &page); err != nil {
			return err
		}
		count, next := consume(page)
		if limit != allPages {
			limit -= count
			if limit <= 0 {
				return nil
			}
		}
		if next == nil || *next == "" {
			return nil
		}
		if _, ok := seen[*next]; ok {
			return errSamePage
		}
		seen[*next] = struct{}{}
		q.Set("cursor", *next)
	}
}
