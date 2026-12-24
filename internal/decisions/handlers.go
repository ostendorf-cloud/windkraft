// SPDX-License-Identifier: Elastic-2.0

package decisions

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Handlers implements the operations of the decision records.
type Handlers struct {
	pool *pgxpool.Pool
}

// NewHandlers returns the handlers on a pool.
func NewHandlers(pool *pgxpool.Pool) *Handlers { return &Handlers{pool: pool} }

// ListDecisions returns records without their text.
func (h *Handlers) ListDecisions(ctx context.Context, req gen.ListDecisionsRequestObject) (gen.ListDecisionsResponseObject, error) {
	q := sqlcgen.New(h.pool)
	p := req.Params
	global, err := globalOf(ctx, q)
	if err != nil {
		return nil, err
	}
	keys, err := listKeys(ctx, q, p.ProjectId, global.key)
	if err != nil {
		return nil, err
	}
	if p.Scope != nil {
		keys = slices.DeleteFunc(keys, func(k string) bool { return (k == global.key) != (*p.Scope == gen.DecisionScopeGlobal) })
	}
	statuses := []string{}
	if p.Status != nil {
		for _, s := range *p.Status {
			statuses = append(statuses, string(s))
		}
	}
	size := page.Size(p.Limit)
	out := gen.DecisionList{Items: []gen.Decision{}}

	words := ""
	if p.Q != nil {
		words = strings.TrimSpace(clean(*p.Q))
	}
	if words != "" {
		rows, err := q.SearchDecisionRecords(ctx, sqlcgen.SearchDecisionRecordsParams{
			RepositoryKeys: keys, Statuses: statuses, Words: words, GlobalKey: global.key, PageSize: int32(size), //nolint:gosec // Bounded by the contract.
		})
		if err != nil {
			return nil, fmt.Errorf("search decision records: %w", err)
		}
		for _, r := range rows {
			out.Items = append(out.Items, toAPI(row{
				id: r.ID, key: r.RepositoryKey, path: r.Path, number: r.Number, title: r.Title, status: r.Status, date: r.DecidedOn,
				supersededBy: r.SupersededBy, retiredTo: r.RetiredTo, summary: r.Summary, url: r.RepositoryUrl, commit: r.CommitSha,
			}, global.key))
		}
		return gen.ListDecisions200JSONResponse(out), nil
	}

	cursor, err := page.Decode(p.Cursor)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListDecisionRecords(ctx, sqlcgen.ListDecisionRecordsParams{
		GlobalKey: global.key, RepositoryKeys: keys, Statuses: statuses, After: cursor.Name, PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list decision records: %w", err)
	}
	if len(rows) > size {
		rows = rows[:size]
		next := page.Encode(page.Cursor{Name: rows[size-1].SortKey})
		out.NextCursor = &next
	}
	for _, r := range rows {
		out.Items = append(out.Items, toAPI(row{
			id: r.ID, key: r.RepositoryKey, path: r.Path, number: r.Number, title: r.Title, status: r.Status, date: r.DecidedOn,
			supersededBy: r.SupersededBy, retiredTo: r.RetiredTo, summary: r.Summary, url: r.RepositoryUrl, commit: r.CommitSha,
		}, global.key))
	}
	return gen.ListDecisions200JSONResponse(out), nil
}

// listKeys are the repositories of a list: those of one project and the global
// one, or those of every project that is not archived.
func listKeys(ctx context.Context, q *sqlcgen.Queries, projectID *uuid.UUID, global string) ([]string, error) {
	keys := []string{}
	add := func(key string) {
		if key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	if projectID != nil {
		project, err := q.GetProject(ctx, *projectID)
		if db.IsNoRows(err) {
			return nil, problem.Invalid(problem.Field("project_id", gen.UnknownProject))
		}
		if err != nil {
			return nil, fmt.Errorf("load the project: %w", err)
		}
		add(keyOf(project.RepositoryUrl))
		add(global)
		return keys, nil
	}
	projects, err := q.ListDecisionProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the projects: %w", err)
	}
	for _, p := range projects {
		add(keyOf(p.RepositoryUrl))
	}
	return keys, nil
}

// row is what the queries of the records have in common.
type row struct {
	id                      uuid.UUID
	key, path               string
	number                  int32
	title, status           string
	date                    pgtype.Date
	supersededBy, retiredTo *string
	summary                 string
	url, commit             string
}

func toAPI(r row, global string) gen.Decision {
	out := gen.Decision{
		Id: r.id, Number: int(r.number), Title: r.title, Status: gen.DecisionStatus(r.status), Scope: gen.DecisionScopeProject,
		SupersededBy: r.supersededBy, RetiredTo: r.retiredTo, Summary: r.summary, RepositoryUrl: r.url, Path: r.path,
	}
	if r.key == global {
		out.Scope = gen.DecisionScopeGlobal
	}
	if r.date.Valid {
		day := r.date.Time.Format("2006-01-02")
		out.Date = &day
	}
	// The pattern of a record path holds no character that needs escaping.
	if repo, err := wire.ParseRepository(r.url); err == nil {
		out.Url = "https://github.com/" + repo.Slug() + "/blob/" + r.commit + "/" + r.path
	}
	return out
}

// GetDecision returns one record with its text.
func (h *Handlers) GetDecision(ctx context.Context, req gen.GetDecisionRequestObject) (gen.GetDecisionResponseObject, error) {
	q := sqlcgen.New(h.pool)
	r, err := q.GetDecisionRecord(ctx, req.DecisionId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get decision record: %w", err)
	}
	global, err := globalOf(ctx, q)
	if err != nil {
		return nil, err
	}
	d := toAPI(row{
		id: r.ID, key: r.RepositoryKey, path: r.Path, number: r.Number, title: r.Title, status: r.Status, date: r.DecidedOn,
		supersededBy: r.SupersededBy, retiredTo: r.RetiredTo, summary: r.Summary, url: r.RepositoryUrl, commit: r.CommitSha,
	}, global.key)
	return gen.GetDecision200JSONResponse{
		Id: d.Id, Number: d.Number, Title: d.Title, Status: d.Status, Scope: d.Scope, Date: d.Date, SupersededBy: d.SupersededBy,
		RetiredTo: d.RetiredTo, Summary: d.Summary, RepositoryUrl: d.RepositoryUrl, Path: d.Path, Url: d.Url, Body: r.Body,
	}, nil
}

// GetProjectConcept returns the concept of a project and the state of its index.
func (h *Handlers) GetProjectConcept(ctx context.Context, req gen.GetProjectConceptRequestObject) (gen.GetProjectConceptResponseObject, error) {
	q := sqlcgen.New(h.pool)
	project, err := q.GetProject(ctx, req.ProjectId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load the project: %w", err)
	}
	index, err := q.GetRepositoryIndex(ctx, keyOf(project.RepositoryUrl))
	if db.IsNoRows(err) {
		return gen.GetProjectConcept200JSONResponse{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the index of the repository: %w", err)
	}
	skipped := []gen.SkippedFile{}
	if err := json.Unmarshal(index.Skipped, &skipped); err != nil {
		return nil, fmt.Errorf("read the skipped files: %w", err)
	}
	return gen.GetProjectConcept200JSONResponse{
		Concept: index.Concept, Commit: &index.CommitSha, IndexedAt: &index.IndexedAt, Skipped: &skipped,
	}, nil
}
