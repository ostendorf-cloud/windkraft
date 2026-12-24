// SPDX-License-Identifier: Elastic-2.0

package decisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// ErrNotOfRun is returned for a report of a repository that the run may not
// report: neither the one of its task nor the one of the global records.
var ErrNotOfRun = errors.New("the repository is not one the run may report")

// Apply stores the report of a run and replaces what was stored of the
// repository. It returns the projects of the repository. When two reports
// cross, the last one wins, and the next run repairs an older state.
func Apply(ctx context.Context, pool *pgxpool.Pool, f *wire.RepositoryIndex) ([]uuid.UUID, error) {
	q := sqlcgen.New(pool)
	repo, err := wire.ParseRepository(f.RepositoryURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotOfRun, err)
	}
	if !wire.IsCommit(f.Commit) {
		return nil, fmt.Errorf("%w: the commit is not a commit", ErrNotOfRun)
	}
	url, err := urlOfRun(ctx, q, f.RunID, repo.Key())
	if err != nil {
		return nil, err
	}
	content := Read(f.Files, f.Skipped)
	skipped, err := json.Marshal(content.Skipped)
	if err != nil {
		return nil, fmt.Errorf("encode the skipped files: %w", err)
	}
	p := sqlcgen.UpsertDecisionRecordsParams{RepositoryKey: repo.Key(), Paths: []string{}}
	for _, r := range content.Records {
		p.Paths = append(p.Paths, r.Path)
		p.Numbers = append(p.Numbers, int32(r.Number)) //nolint:gosec // Four digits.
		p.Titles = append(p.Titles, r.Title)
		p.Statuses = append(p.Statuses, r.Status)
		p.Dates = append(p.Dates, r.Date)
		p.SupersededBy = append(p.SupersededBy, r.SupersededBy)
		p.RetiredTo = append(p.RetiredTo, r.RetiredTo)
		p.Summaries = append(p.Summaries, r.Summary)
		p.Bodies = append(p.Bodies, r.Body)
	}
	err = db.InTx(ctx, pool, func(q *sqlcgen.Queries) error {
		if err := q.UpsertRepositoryIndex(ctx, sqlcgen.UpsertRepositoryIndexParams{
			RepositoryKey: repo.Key(), RepositoryUrl: url, CommitSha: f.Commit, Concept: content.Concept, Skipped: skipped,
		}); err != nil {
			return fmt.Errorf("store the index of the repository: %w", err)
		}
		if len(p.Paths) > 0 {
			if err := q.UpsertDecisionRecords(ctx, p); err != nil {
				return fmt.Errorf("store the decision records: %w", err)
			}
		}
		if err := q.DeleteOtherDecisionRecords(ctx, sqlcgen.DeleteOtherDecisionRecordsParams{RepositoryKey: repo.Key(), Paths: p.Paths}); err != nil {
			return fmt.Errorf("delete the gone decision records: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	projects, err := q.ListDecisionProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the projects: %w", err)
	}
	var ids []uuid.UUID
	for _, project := range projects {
		if keyOf(project.RepositoryUrl) == repo.Key() {
			ids = append(ids, project.ID)
		}
	}
	return ids, nil
}

// urlOfRun returns the address of the repository with the key when the run may
// report it: it is the one of its task or of the global records.
func urlOfRun(ctx context.Context, q *sqlcgen.Queries, runID uuid.UUID, key string) (string, error) {
	own, err := q.GetTaskRepositoryOfRun(ctx, runID)
	if db.IsNoRows(err) {
		return "", fmt.Errorf("%w: the run has no task", ErrNotOfRun)
	}
	if err != nil {
		return "", fmt.Errorf("load the project of the run: %w", err)
	}
	if keyOf(own.RepositoryUrl) == key {
		return own.RepositoryUrl, nil
	}
	global, err := globalOf(ctx, q)
	if err != nil {
		return "", err
	}
	if global.key == key {
		return global.url, nil
	}
	return "", ErrNotOfRun
}

// keyOf is the key of a repository address, empty when it is none.
func keyOf(url string) string {
	repo, err := wire.ParseRepository(url)
	if err != nil {
		return ""
	}
	return repo.Key()
}

// globalRepository is the repository of the global records. Every field is
// empty when the setting names no project.
type globalRepository struct {
	key, url, defaultBranch string
}

func globalOf(ctx context.Context, q *sqlcgen.Queries) (globalRepository, error) {
	p, err := q.GetDecisionsProject(ctx)
	if db.IsNoRows(err) {
		return globalRepository{}, nil
	}
	if err != nil {
		return globalRepository{}, fmt.Errorf("load the project of the global records: %w", err)
	}
	return globalRepository{key: keyOf(p.RepositoryUrl), url: p.RepositoryUrl, defaultBranch: p.DefaultBranch}, nil
}

// Wanted is a repository whose index a run is asked to report.
type Wanted struct {
	URL, DefaultBranch string
	// Commit is the commit of the stored index, empty when there is none.
	Commit string
}

// ForRun returns the repositories a run of a task reports: the own one and,
// when the step reads other repositories, the one of the global records. global
// is the latter when it is another repository than the own one, so that the run
// can get it as a read-only repository.
func ForRun(ctx context.Context, q *sqlcgen.Queries, ownURL, ownBranch string, readsOthers bool) (wanted []Wanted, global *Wanted, err error) {
	wanted = []Wanted{{URL: ownURL, DefaultBranch: ownBranch}}
	if readsOthers {
		g, err := globalOf(ctx, q)
		if err != nil {
			return nil, nil, err
		}
		if g.key != "" && g.key != keyOf(ownURL) {
			wanted = append(wanted, Wanted{URL: g.url, DefaultBranch: g.defaultBranch})
		}
	}
	states, err := states(ctx, q, keysOf(wanted))
	if err != nil {
		return nil, nil, err
	}
	for i := range wanted {
		wanted[i].Commit = states[keyOf(wanted[i].URL)].CommitSha
	}
	if len(wanted) > 1 {
		global = &wanted[1]
	}
	return wanted, global, nil
}

func keysOf(wanted []Wanted) []string {
	keys := make([]string, 0, len(wanted))
	for _, w := range wanted {
		keys = append(keys, keyOf(w.URL))
	}
	return keys
}

func states(ctx context.Context, q *sqlcgen.Queries, keys []string) (map[string]sqlcgen.ListRepositoryIndexStatesRow, error) {
	rows, err := q.ListRepositoryIndexStates(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("list the indexed repositories: %w", err)
	}
	out := make(map[string]sqlcgen.ListRepositoryIndexStatesRow, len(rows))
	for _, r := range rows {
		out[r.RepositoryKey] = r
	}
	return out, nil
}

// maxBinding bounds the accepted records of one read: more than the records of
// two repositories.
const maxBinding = 10000

// Bound is an accepted record.
type Bound struct {
	ID     uuid.UUID
	Number int
	Title  string
	Global bool
	// RepositoryKey is the repository of the record.
	RepositoryKey string
}

// Binding is what binds a task.
type Binding struct {
	// Concept says that the repository of the task has a CONCEPT.md.
	Concept bool
	// Records are the accepted records of the repository of the task and the
	// global ones, global first, then by number.
	Records []Bound
	// At is when the oldest of the lists was read. It is zero without one.
	At time.Time
	// Global is the key of the repository of the global records, owner__name,
	// empty when none is set.
	Global string
}

// ForTask returns the concept and the accepted records that bind a task of the
// repository.
func ForTask(ctx context.Context, q *sqlcgen.Queries, repositoryURL string) (Binding, error) {
	global, err := globalOf(ctx, q)
	if err != nil {
		return Binding{}, err
	}
	own := keyOf(repositoryURL)
	out := Binding{Global: global.key}
	keys := []string{own}
	if global.key != "" && global.key != own {
		keys = append(keys, global.key)
	}
	read, err := states(ctx, q, keys)
	if err != nil {
		return Binding{}, err
	}
	out.Concept = read[own].HasConcept
	for _, s := range read {
		if out.At.IsZero() || s.IndexedAt.Before(out.At) {
			out.At = s.IndexedAt
		}
	}
	out.Records, err = accepted(ctx, q, keys, global.key)
	return out, err
}

func accepted(ctx context.Context, q *sqlcgen.Queries, keys []string, global string) ([]Bound, error) {
	rows, err := q.ListAcceptedDecisionRecords(ctx, sqlcgen.ListAcceptedDecisionRecordsParams{RepositoryKeys: keys, GlobalKey: global, PageSize: maxBinding})
	if err != nil {
		return nil, fmt.Errorf("list the accepted decision records: %w", err)
	}
	out := make([]Bound, 0, len(rows))
	for _, r := range rows {
		out = append(out, Bound{ID: r.ID, Number: int(r.Number), Title: r.Title, Global: r.RepositoryKey == global, RepositoryKey: r.RepositoryKey})
	}
	return out, nil
}

// Accepted returns the global accepted records, then those of the repositories
// of the projects.
func Accepted(ctx context.Context, q *sqlcgen.Queries, repositoryURLs []string) ([]Bound, error) {
	global, err := globalOf(ctx, q)
	if err != nil {
		return nil, err
	}
	var keys []string
	if global.key != "" {
		keys = append(keys, global.key)
	}
	for _, url := range repositoryURLs {
		keys = append(keys, keyOf(url))
	}
	return accepted(ctx, q, keys, global.key)
}
