// SPDX-License-Identifier: Elastic-2.0

// Package branchwatch looks at the head of the default branch of every project
// through the GitHub App and tells the engine what it saw. It looks at the
// start, after each merge, on a webhook and on a timer.
package branchwatch

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/githubapp"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// The intervals of the timer. With a webhook the timer only covers a lost one,
// so that it cannot keep a hold.
const (
	PollInterval    = time.Minute
	WebhookInterval = 10 * time.Minute
)

// GitHub reads the head of a branch.
type GitHub interface {
	Look(ctx context.Context, owner, repo, branch string) (githubapp.Head, error)
}

// Engine is what the watcher needs of the engine.
type Engine interface {
	DefaultBranchSeen(ctx context.Context, projectID uuid.UUID, look engine.BranchLook) error
}

// Projects lists the projects that are not archived.
type Projects interface {
	ListWatchedProjects(ctx context.Context) ([]sqlcgen.ListWatchedProjectsRow, error)
}

// Watcher looks at the default branches. One goroutine runs it.
type Watcher struct {
	projects Projects
	github   GitHub
	engine   Engine
	interval time.Duration
	logger   *slog.Logger

	wake chan struct{}
	mu   sync.Mutex
	// The wakes since the last pass: one look covers many of them.
	ids   map[uuid.UUID]bool
	repos map[string]bool // "owner/name" in lower case
}

// New returns a watcher that looks at every project at the interval.
func New(projects Projects, github GitHub, eng Engine, interval time.Duration, logger *slog.Logger) *Watcher {
	return &Watcher{
		projects: projects, github: github, engine: eng, interval: interval, logger: logger,
		wake: make(chan struct{}, 1), ids: map[uuid.UUID]bool{}, repos: map[string]bool{},
	}
}

// Project asks for a look at one project. It never blocks.
func (w *Watcher) Project(id uuid.UUID) {
	w.mu.Lock()
	w.ids[id] = true
	w.mu.Unlock()
	w.signal()
}

// Repository asks for a look at the projects of a repository. It never blocks.
func (w *Watcher) Repository(owner, name string) {
	w.mu.Lock()
	w.repos[strings.ToLower(owner+"/"+name)] = true
	w.mu.Unlock()
	w.signal()
}

func (w *Watcher) signal() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run looks until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	w.pass(ctx, true)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.pass(ctx, true)
		case <-w.wake:
			w.pass(ctx, false)
		}
	}
}

// group is the projects that share one look.
type group struct {
	owner, repo, branch string
	projects            []sqlcgen.ListWatchedProjectsRow
}

// pass looks at all projects, or at those a wake named.
func (w *Watcher) pass(ctx context.Context, all bool) {
	w.mu.Lock()
	ids, repos := w.ids, w.repos
	w.ids, w.repos = map[uuid.UUID]bool{}, map[string]bool{}
	w.mu.Unlock()
	if !all && len(ids) == 0 && len(repos) == 0 {
		return
	}
	projects, err := w.projects.ListWatchedProjects(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.logger.ErrorContext(ctx, "list the projects to watch", "error", err)
		}
		return
	}
	groups := map[string]*group{}
	wanted := map[string]bool{}
	var order []string
	for _, p := range projects {
		repo, err := wire.ParseRepository(p.RepositoryUrl)
		if err != nil {
			continue // Not a repository on GitHub.
		}
		name := strings.ToLower(repo.Owner + "/" + repo.Name)
		key := name + "@" + p.DefaultBranch
		g := groups[key]
		if g == nil {
			g = &group{owner: repo.Owner, repo: repo.Name, branch: p.DefaultBranch}
			groups[key] = g
			order = append(order, key)
		}
		g.projects = append(g.projects, p)
		if all || ids[p.ID] || repos[name] {
			wanted[key] = true
		}
	}
	for _, key := range order {
		if ctx.Err() != nil {
			return
		}
		if wanted[key] {
			w.look(ctx, groups[key])
		}
	}
}

func (w *Watcher) look(ctx context.Context, g *group) {
	head, err := w.github.Look(ctx, g.owner, g.repo, g.branch)
	if ctx.Err() != nil {
		return
	}
	look := engine.BranchLook{Branch: g.branch, HeadSHA: head.SHA}
	for _, r := range head.Runs {
		look.Runs = append(look.Runs, engine.BranchCheckRun(r))
	}
	switch {
	case errors.Is(err, githubapp.ErrNotInstalled):
		look = engine.BranchLook{Branch: g.branch, NoAccess: true}
	case err != nil:
		w.logger.WarnContext(ctx, "look at a default branch", "repository", g.owner+"/"+g.repo, "branch", g.branch, "error", err)
		look = engine.BranchLook{Branch: g.branch, Error: err.Error()}
	}
	for _, p := range g.projects {
		look.RepositoryURL = p.RepositoryUrl
		if err := w.engine.DefaultBranchSeen(ctx, p.ID, look); err != nil && ctx.Err() == nil {
			w.logger.ErrorContext(ctx, "apply a look at a default branch", "project_id", p.ID, "error", err)
		}
	}
}
