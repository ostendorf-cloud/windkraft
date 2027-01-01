// SPDX-License-Identifier: Elastic-2.0

package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// MaxTagPages bounds the pages of tags, 100 tags each.
const MaxTagPages = 50

var (
	// ErrUnreadable says that GitHub answered 404 or 422 for what a call named.
	ErrUnreadable = errors.New("GitHub cannot read what was asked for")
	// ErrTooManyTags says that the repository has more tags than the client reads.
	ErrTooManyTags = errors.New("the repository has too many tags")
)

// Tag is a tag and the commit it names, also for an annotated tag.
type Tag struct {
	Name string
	SHA  string
}

// VersionTags returns all tags of the repository, also those that are no version,
// and the number of pages it asked for.
func (c *Client) VersionTags(ctx context.Context, owner, repo string) ([]Tag, int, error) {
	var tags []Tag
	pages := 0
	err := c.read(ctx, owner, repo, func(token, base string) error {
		for page := 1; ; page++ {
			var out []struct {
				Name   string `json:"name"`
				Commit struct {
					SHA string `json:"sha"`
				} `json:"commit"`
			}
			pages = page
			if err := c.do(ctx, http.MethodGet, base+"/tags?per_page=100&page="+strconv.Itoa(page), token, nil, &out, "the tags"); err != nil {
				return err
			}
			for _, t := range out {
				if validSHA(t.Commit.SHA) {
					tags = append(tags, Tag{Name: t.Name, SHA: t.Commit.SHA})
				}
			}
			if len(out) < 100 {
				return nil
			}
			if page >= MaxTagPages {
				return ErrTooManyTags
			}
		}
	})
	if err != nil {
		return nil, pages, err
	}
	return tags, pages, nil
}

// MergeCommit returns the merge commit of a pull request, or "" when it is not
// merged. GitHub names a commit for an open pull request too, which is not one.
// A merged one without a commit is ErrUnreadable.
func (c *Client) MergeCommit(ctx context.Context, owner, repo string, number int) (string, error) {
	var out struct {
		Merged         bool   `json:"merged"`
		MergeCommitSHA string `json:"merge_commit_sha"`
	}
	err := c.read(ctx, owner, repo, func(token, base string) error {
		return c.do(ctx, http.MethodGet, base+"/pulls/"+strconv.Itoa(number), token, nil, &out, "the pull request")
	})
	switch {
	case err != nil:
		return "", err
	case !out.Merged:
		return "", nil
	case !validSHA(out.MergeCommitSHA):
		// Asking again brings the same answer, so only this task is not checked.
		return "", ErrUnreadable
	}
	return out.MergeCommitSHA, nil
}

// Contains reports whether the commit of a tag contains a commit.
func (c *Client) Contains(ctx context.Context, owner, repo, commit, tagCommit string) (bool, error) {
	if !validSHA(commit) || !validSHA(tagCommit) {
		return false, ErrUnreadable
	}
	var out struct {
		Status string `json:"status"`
	}
	err := c.read(ctx, owner, repo, func(token, base string) error {
		// Page 1 carries the changed files, megabytes between two releases.
		path := base + "/compare/" + url.PathEscape(commit) + "..." + url.PathEscape(tagCommit) + "?per_page=1&page=2"
		return c.do(ctx, http.MethodGet, path, token, nil, &out, "the comparison")
	})
	if err != nil {
		return false, err
	}
	switch out.Status {
	case "ahead", "identical":
		return true, nil
	case "behind", "diverged":
		return false, nil
	}
	return false, fmt.Errorf("GitHub compared with the unknown status %q", out.Status)
}

// read runs requests with the token of the releases, within the API limit of the
// owner. It returns ErrUnreadable for what GitHub does not know and
// ErrNotInstalled when the App was removed.
func (c *Client) read(ctx context.Context, owner, repo string, call func(token, base string) error) error {
	return c.limitedByOwner(owner, func() error {
		token, err := c.token(ctx, owner, repo, tagPermissions)
		if err != nil {
			return err
		}
		err = call(token, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(repo))
		var status *statusError
		if !errors.As(err, &status) {
			return err
		}
		switch status.status {
		case http.StatusUnauthorized:
			c.forget(owner, repo)
		case http.StatusNotFound:
			// A removed App gets this answer too, so ask which it is. The token
			// stays while the App is there: what a task names can be missing.
			if _, _, err := c.installation(ctx, owner, repo, tagPermissions); err != nil {
				return err
			}
			return ErrUnreadable
		case http.StatusUnprocessableEntity:
			return ErrUnreadable
		}
		return err
	})
}
