// SPDX-License-Identifier: Elastic-2.0

// Package tagcheck compares a published version with the Git tags of its
// repository: it finds the lowest version tag that contains the merge commit of
// each task and stores it. It reads GitHub through the GitHub App and changes
// nothing of a task or a release.
package tagcheck

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
)

const (
	// retryDelay is the pause after GitHub or the database did not answer.
	retryDelay = time.Minute
	// maxRetries bounds the further tries after GitHub did not answer.
	maxRetries = 3
)

// GitHub reads what a check needs of a repository.
type GitHub interface {
	VersionTags(ctx context.Context, owner, repo string) ([]githubapp.Tag, int, error)
	MergeCommit(ctx context.Context, owner, repo string, number int) (string, error)
	Contains(ctx context.Context, owner, repo, commit, tagCommit string) (bool, error)
}

// Options are the inputs of a Checker.
type Options struct {
	Pool   *pgxpool.Pool
	GitHub GitHub
	Bus    events.Bus
	Logger *slog.Logger
	// Now is for tests.
	Now func() time.Time
}

// Checker runs the pending checks, one at a time. One goroutine runs it.
type Checker struct {
	pool   *pgxpool.Pool
	github GitHub
	bus    events.Bus
	logger *slog.Logger
	now    func() time.Time
	wake   chan struct{}

	// Of the goroutine of Run only.
	runs    map[key]*run
	waiting map[key]time.Time // not before
}

type key struct {
	project uuid.UUID
	version string
}

// pending is one asked check.
type pending struct {
	project    uuid.UUID
	version    string
	requested  time.Time
	repository string
}

// New returns a Checker.
func New(o Options) *Checker {
	c := &Checker{
		pool: o.Pool, github: o.GitHub, bus: o.Bus, logger: o.Logger, now: o.Now,
		wake: make(chan struct{}, 1), runs: map[key]*run{}, waiting: map[key]time.Time{},
	}
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

// Wake says that a check was asked for. It never blocks.
func (c *Checker) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// Run runs checks until ctx ends. The pending ones are in the database, so a
// restart loses none.
func (c *Checker) Run(ctx context.Context) {
	for {
		var timer <-chan time.Time
		if next := c.pass(ctx); !next.IsZero() {
			timer = time.After(next.Sub(c.now()))
		}
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-timer:
		}
	}
}

// pass runs every pending check that is due and returns when the next one is,
// or zero when only a wake brings work.
func (c *Checker) pass(ctx context.Context) time.Time {
	rows, err := sqlcgen.New(c.pool).ListPendingTagChecks(ctx)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.ErrorContext(ctx, "list the pending tag checks", "error", err)
		}
		return c.now().Add(retryDelay)
	}
	var next time.Time
	open := map[key]bool{}
	for _, row := range rows {
		if ctx.Err() != nil {
			return time.Time{}
		}
		p := pending{project: row.ProjectID, version: row.Version, requested: row.RequestedAt, repository: row.RepositoryUrl}
		k := key{p.project, p.version}
		open[k] = true
		r := c.runs[k]
		if r == nil || !r.requested.requested.Equal(p.requested) || r.requested.repository != p.repository {
			r = &run{requested: p, commits: map[int]string{}, compared: map[[2]string]bool{}}
			c.runs[k] = r
			delete(c.waiting, k)
		}
		at := c.waiting[k]
		if !c.now().Before(at) {
			at = c.check(ctx, r)
			if at.IsZero() {
				delete(c.waiting, k)
				delete(c.runs, k)
				continue
			}
			c.waiting[k] = at
		}
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for k := range c.runs {
		if !open[k] {
			delete(c.runs, k)
			delete(c.waiting, k)
		}
	}
	return next
}

// check runs one check and saves it. It returns when to go on, or zero when
// this request is finished.
func (c *Checker) check(ctx context.Context, r *run) time.Time {
	p := r.requested
	results, err := c.evaluate(ctx, r)
	if ctx.Err() != nil {
		return c.now()
	}
	var limit *githubapp.LimitError
	reason := ""
	switch {
	case err == nil:
	case errors.As(err, &limit):
		return limit.Until
	case errors.Is(err, githubapp.ErrNotInstalled):
		reason = "not_installed"
	case errors.Is(err, githubapp.ErrNoPermission):
		reason = "no_permission"
	case errors.Is(err, errNoTag):
		reason = "no_tag"
	case errors.Is(err, errTooLarge), errors.Is(err, githubapp.ErrTooManyTags):
		reason = "too_large"
	case errors.Is(err, githubapp.ErrUnreadable):
		reason = "unreadable"
	default:
		c.logger.WarnContext(ctx, "compare a release with the tags", "project_id", p.project, "version", p.version, "error", err)
		if r.retries < maxRetries {
			r.retries++
			return c.now().Add(retryDelay)
		}
		reason = "unreadable"
	}
	saved, err := c.save(ctx, p, reason, results)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.ErrorContext(ctx, "save a tag check", "project_id", p.project, "version", p.version, "error", err)
		}
		return c.now().Add(retryDelay)
	}
	if !saved {
		// Another request or repository took its place: look again.
		c.Wake()
		return time.Time{}
	}
	pid := p.project
	c.bus.Publish(events.Event{Kind: events.KindProject, ID: pid, ProjectID: &pid})
	return time.Time{}
}

// save writes the results and the state, unless the repository of the project
// or the request changed since the check started. An empty reason is a check
// that succeeded.
func (c *Checker) save(ctx context.Context, p pending, reason string, results []result) (bool, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := sqlcgen.New(tx)
	// The project first, as a change of the repository takes the rows.
	repository, err := q.LockProjectForTagCheck(ctx, p.project)
	if db.IsNoRows(err) || (err == nil && repository != p.repository) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock the project: %w", err)
	}
	requested, err := q.LockPendingTagCheck(ctx, sqlcgen.LockPendingTagCheckParams{ProjectID: p.project, Version: p.version})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !requested.Equal(p.requested)) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock the check: %w", err)
	}
	now := c.now()
	state := "done"
	if reason != "" {
		state, results = "failed", nil
	}
	for _, r := range results {
		if err := q.SaveTaskTagCheck(ctx, sqlcgen.SaveTaskTagCheckParams{
			TaskID: r.task.ID, MergeCommitSha: r.commit, TagVersion: r.tagVersion, Reason: r.reason, CheckedAt: now,
		}); err != nil {
			return false, fmt.Errorf("save the check of a task: %w", err)
		}
	}
	if err := q.FinishTagCheck(ctx, sqlcgen.FinishTagCheckParams{
		ProjectID: p.project, Version: p.version, State: state, Reason: reason, CheckedAt: &now,
	}); err != nil {
		return false, fmt.Errorf("finish the check: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return true, nil
}
