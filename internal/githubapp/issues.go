// SPDX-License-Identifier: Elastic-2.0

package githubapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Issue is the common issue payload of a delivery and a list response.
type Issue struct {
	NodeID  string `json:"node_id"`
	Number  int64  `json:"number"`
	HTMLURL string `json:"html_url"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	State   string `json:"state"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest *json.RawMessage `json:"pull_request"`
}

// ErrCommentMissing means GitHub could not find the comment being edited.
var ErrCommentMissing = errors.New("GitHub could not find the comment")

// ErrCreateUncertain means the POST may have succeeded without a usable reply.
var ErrCreateUncertain = errors.New("GitHub did not confirm the new comment")

func hasStatus(err error, code int) bool {
	var status *statusError
	return errors.As(err, &status) && status.status == code
}

// issueCall reports a missing resource only for the repository endpoint.
// A missing installation or a failed mint must never trigger a replacement.
func (c *Client) issueCall(ctx context.Context, repository, method, path string, body, out any) (bool, error) {
	owner, repo, ok := strings.Cut(repository, "/")
	if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
		return false, errors.New("the source is not owner/repo")
	}
	base := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
	refreshedPermission := false
	retriedInstallation := false
	for {
		token, err := c.token(ctx, owner, repo, issuePermissions)
		if err != nil {
			if !retriedInstallation && hasStatus(err, http.StatusNotFound) {
				retriedInstallation = true
				continue
			}
			return false, err
		}
		err = c.send(ctx, owner, method, base+path, token, body, out, "the issue request")
		missing := hasStatus(err, http.StatusNotFound)
		if missing && strings.HasPrefix(path, "/collaborators/") && !refreshedPermission {
			c.forget(owner, repo)
			refreshedPermission = true
			continue
		}
		if hasStatus(err, http.StatusUnauthorized) {
			c.forget(owner, repo)
			if !retriedInstallation {
				retriedInstallation = true
				continue
			}
		}
		if method == http.MethodPost && err != nil {
			var status *statusError
			var limit *LimitError
			// A gateway can answer 502 or 504 after GitHub stored the comment.
			lost := hasStatus(err, http.StatusBadGateway) || hasStatus(err, http.StatusGatewayTimeout)
			if lost || !errors.As(err, &status) && !errors.As(err, &limit) {
				return false, ErrCreateUncertain
			}
		}
		return missing, err
	}
}

// ListIssues returns open issues changed since the cursor. An incomplete list
// must not move the cursor past issues on the remaining pages.
func (c *Client) ListIssues(ctx context.Context, repository string, since time.Time) ([]Issue, error) {
	var issues []Issue
	for page := 1; page <= 30; page++ {
		q := url.Values{"state": {"open"}, "since": {since.UTC().Format(time.RFC3339)}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}
		var batch []Issue
		if _, err := c.issueCall(ctx, repository, http.MethodGet, "/issues?"+q.Encode(), nil, &batch); err != nil {
			return nil, err
		}
		if batch == nil {
			return nil, errors.New("GitHub sent no issue list")
		}
		for _, issue := range batch {
			if issue.PullRequest == nil {
				issues = append(issues, issue)
			}
		}
		if len(batch) < 100 {
			return issues, nil
		}
	}
	return nil, errors.New("the issue list exceeds the page limit")
}

// Collaborator returns the permission and numeric account ID of the login.
func (c *Client) Collaborator(ctx context.Context, repository, login string) (string, int64, error) {
	var out struct {
		Permission string `json:"permission"`
		User       struct {
			ID int64 `json:"id"`
		} `json:"user"`
	}
	missing, err := c.issueCall(ctx, repository, http.MethodGet, "/collaborators/"+url.PathEscape(login)+"/permission", nil, &out)
	if missing {
		return "", 0, nil
	}
	return out.Permission, out.User.ID, err
}

type comment struct {
	ID int64 `json:"id"`
}

// EditComment replaces the text of one comment.
func (c *Client) EditComment(ctx context.Context, repository string, id int64, text string) error {
	missing, err := c.issueCall(ctx, repository, http.MethodPatch, "/issues/comments/"+strconv.FormatInt(id, 10), map[string]string{"body": text}, &comment{})
	if missing {
		return ErrCommentMissing
	}
	return err
}

// CreateComment returns the new comment ID.
func (c *Client) CreateComment(ctx context.Context, repository string, number int64, text string) (int64, error) {
	var out comment
	_, err := c.issueCall(ctx, repository, http.MethodPost, "/issues/"+strconv.FormatInt(number, 10)+"/comments", map[string]string{"body": text}, &out)
	if err == nil && out.ID <= 0 {
		return 0, ErrCreateUncertain
	}
	return out.ID, err
}
