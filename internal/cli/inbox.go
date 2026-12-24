// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// SecretText says which login a caught secret asks a person to replace. No
// token can close the item, so it names the web app.
func SecretText(s gen.CaughtSecret) string {
	var text string
	switch s.Source {
	case gen.SecretSourceGithubLogin:
		text = fmt.Sprintf("Replace the GitHub login of %s.", s.Runner)
	case gen.SecretSourceRunnerToken:
		text = fmt.Sprintf("Replace the token of the runner %s.", s.Runner)
	case gen.SecretSourceVariable:
		text = fmt.Sprintf("Replace the value of the variable %s of %s.", s.Name, s.Runner)
	case gen.SecretSourcePattern:
		fallthrough
	default:
		text = fmt.Sprintf("Something like a %s was caught on %s. Replace it if it is real.", s.Name, s.Runner)
	}
	return text + " Close it in the web app."
}

// InProject tells whether an inbox item belongs to the project. A caught secret
// without a task belongs to none.
func InProject(i gen.InboxItem, projectID uuid.UUID) bool {
	return i.Task != nil && i.Task.ProjectId == projectID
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
