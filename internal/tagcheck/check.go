// SPDX-License-Identifier: Elastic-2.0

package tagcheck

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
)

// maxRequests is the most requests to GitHub of one check. The App shares its
// API limit with the watch of the default branch.
const maxRequests = 1000

var errTooLarge = errors.New("the check needs too many requests")

// errNoTag says that the version has no version tag.
var errNoTag = errors.New("the version has no tag")

// run is what one request for a check already learned from GitHub, so that a
// check that waited for the API limit or for a retry goes on where it stopped.
type run struct {
	requested pending
	requests  int
	retries   int
	tags      []versionTag
	loaded    bool
	commits   map[int]string     // the merge commit by pull request, "" when not merged
	compared  map[[2]string]bool // whether the second commit contains the first
}

// result is what a check saw of one task.
type result struct {
	task       sqlcgen.ListTagCheckTasksRow
	commit     *string
	tagVersion *string
	reason     string
}

// spend counts requests about to be made.
func (r *run) spend() error {
	if r.requests >= maxRequests {
		return errTooLarge
	}
	r.requests++
	return nil
}

// evaluate finds the version tag of every task of the version.
func (c *Checker) evaluate(ctx context.Context, r *run) ([]result, error) {
	owner, repo, err := engine.RepositoryOf(r.requested.repository)
	if err != nil {
		return nil, githubapp.ErrUnreadable
	}
	if !r.loaded {
		if err := r.spend(); err != nil {
			return nil, err
		}
		tags, pages, err := c.github.VersionTags(ctx, owner, repo)
		r.requests += max(pages-1, 0)
		if err != nil {
			return nil, err
		}
		r.tags, r.loaded = versionTags(tags), true
	}
	own := slices.IndexFunc(r.tags, func(t versionTag) bool { return t.version == r.requested.version })
	if own < 0 {
		return nil, errNoTag
	}
	tasks, err := sqlcgen.New(c.pool).ListTagCheckTasks(ctx, sqlcgen.ListTagCheckTasksParams{
		ProjectID: r.requested.project, Version: r.requested.version,
	})
	if err != nil {
		return nil, fmt.Errorf("list the tasks to check: %w", err)
	}
	out := make([]result, 0, len(tasks))
	for _, t := range tasks {
		res, err := c.checkTask(ctx, r, owner, repo, own, t)
		if err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	return out, nil
}

func (c *Checker) checkTask(ctx context.Context, r *run, owner, repo string, own int, t sqlcgen.ListTagCheckTasksRow) (result, error) {
	res := result{task: t, commit: t.MergeCommitSha}
	if t.PullRequestUrl == nil || *t.PullRequestUrl == "" {
		res.reason = "no_pull_request"
		return res, nil
	}
	pr, err := engine.ParsePullRequestURL(*t.PullRequestUrl)
	if err != nil || !strings.EqualFold(pr.Owner, owner) || !strings.EqualFold(pr.Repo, repo) {
		res.reason = "other_repository"
		return res, nil
	}
	if res.commit == nil {
		commit, ok := r.commits[pr.Number]
		if !ok {
			if err := r.spend(); err != nil {
				return res, err
			}
			commit, err = c.github.MergeCommit(ctx, owner, repo, pr.Number)
			if errors.Is(err, githubapp.ErrUnreadable) {
				res.reason = "unreadable"
				return res, nil
			}
			if err != nil {
				return res, err
			}
			r.commits[pr.Number] = commit
		}
		if commit == "" {
			res.reason = "not_merged"
			return res, nil
		}
		res.commit = &commit
	}
	tag, err := c.lowestTag(ctx, r, owner, repo, own, *res.commit)
	switch {
	case errors.Is(err, githubapp.ErrUnreadable):
		res.reason = "unreadable"
	case err != nil:
		return res, err
	case tag != "":
		res.tagVersion = &tag
	}
	return res, nil
}

// lowestTag returns the version of the lowest tag that contains the commit, or
// "" when none does. own is the index of the tag of the checked version.
//
// It goes from there down: an ancestor of a tag that lacks the commit lacks it
// too and is skipped. It does not stop at the first tag that lacks the commit,
// because a tag on another branch can still contain it. Without a hit it goes up.
func (c *Checker) lowestTag(ctx context.Context, r *run, owner, repo string, own int, commit string) (string, error) {
	contains := func(a, b string) (bool, error) {
		if a == b {
			return true, nil
		}
		if ok, known := r.compared[[2]string{a, b}]; known {
			return ok, nil
		}
		if err := r.spend(); err != nil {
			return false, err
		}
		ok, err := c.github.Contains(ctx, owner, repo, a, b)
		if err != nil {
			return false, err
		}
		r.compared[[2]string{a, b}] = ok
		return ok, nil
	}
	var lacking []string // the tag commits that lack the commit
	// under reports whether a tag is an ancestor of one that lacks the commit.
	// It asks about the last of them only, and takes what is known of the others.
	under := func(sha string) (bool, error) {
		if len(lacking) == 0 {
			return false, nil
		}
		for _, l := range lacking {
			if r.compared[[2]string{sha, l}] {
				return true, nil
			}
		}
		return contains(sha, lacking[len(lacking)-1])
	}
	found := ""
	for i := own; i >= 0; i-- {
		tag := r.tags[i]
		skip, err := under(tag.sha)
		if err != nil {
			return "", err
		}
		if skip {
			continue
		}
		ok, err := contains(commit, tag.sha)
		if err != nil {
			return "", err
		}
		if ok {
			found = tag.version
		} else {
			lacking = append(lacking, tag.sha)
		}
	}
	if found != "" {
		return found, nil
	}
	for _, tag := range r.tags[own+1:] {
		ok, err := contains(commit, tag.sha)
		if err != nil {
			return "", err
		}
		if ok {
			return tag.version, nil
		}
	}
	return "", nil
}
