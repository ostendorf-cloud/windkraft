// SPDX-License-Identifier: Elastic-2.0

package incoming

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

const sourceKeyConstraint = "sources_kind_external_key_key"

var (
	repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+$`)
	linearIDPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)
)

// Handlers implements the operations of sources and incoming items.
type Handlers struct {
	pool *pgxpool.Pool
	svc  *Service
}

// NewHandlers returns the handlers.
func NewHandlers(pool *pgxpool.Pool, svc *Service) *Handlers { return &Handlers{pool: pool, svc: svc} }

func sourceToAPI(s sqlcgen.Source) gen.Source {
	out := gen.Source{
		Id: s.ID, Kind: gen.SourceKind(s.Kind), Name: s.Name, ProjectId: s.ProjectID, StartLabels: nonNil(s.StartLabels),
		StartAuthors: nonNil(s.StartAuthors), Enabled: s.Enabled, ReconciledAt: s.ReconciledAt, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
	switch s.Kind {
	case KindGitHub:
		key := s.ExternalKey
		out.Repository = &key
	case KindLinear:
		team, project := SplitKey(s.ExternalKey)
		out.TeamId = &team
		if project != "" {
			out.LinearProjectId = &project
		}
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func itemToAPI(i sqlcgen.IncomingItem, src sqlcgen.Source) gen.IncomingItem {
	return gen.IncomingItem{
		Id: i.ID, SourceId: i.SourceID, SourceName: src.Name, Kind: gen.SourceKind(src.Kind), NumberLabel: i.NumberLabel,
		Url: i.Url, Title: i.Title, Body: i.Body, Author: i.Author, Labels: nonNil(i.Labels), State: gen.IncomingState(i.State),
		TaskId: i.TaskID, DecidedByUserId: i.DecidedByUserID, CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt,
	}
}

// cleanList trims, drops empty entries and duplicates, and checks the size.
func cleanList(field string, in *[]string, current []string) ([]string, error) {
	if in == nil {
		return nonNil(current), nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(*in))
	for _, v := range *in {
		v = strings.TrimSpace(v)
		if v == "" || len(v) > 200 {
			return nil, problem.Invalid(problem.Field(field, gen.InvalidFormat))
		}
		if k := strings.ToLower(v); !seen[k] {
			seen[k] = true
			out = append(out, v)
		}
	}
	if len(out) > 50 {
		return nil, problem.Invalid(problem.Field(field, gen.TooLong))
	}
	return out, nil
}

// ListSources returns a page of sources and the kinds that are on.
func (h *Handlers) ListSources(ctx context.Context, req gen.ListSourcesRequestObject) (gen.ListSourcesResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	name, id := cursor.After()
	rows, err := sqlcgen.New(h.pool).ListSources(ctx, sqlcgen.ListSourcesParams{AfterName: name, AfterID: id, PageSize: page.Fetch(size)})
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	rows, next := page.Cut(rows, size, func(s sqlcgen.Source) page.Cursor { return page.Cursor{Name: s.Name, ID: s.ID} })
	items := make([]gen.Source, 0, len(rows))
	for _, r := range rows {
		items = append(items, sourceToAPI(r))
	}
	kinds := make([]gen.SourceKind, 0, 2)
	for _, k := range h.svc.Kinds() {
		kinds = append(kinds, gen.SourceKind(k))
	}
	return gen.ListSources200JSONResponse{Items: items, NextCursor: next, AvailableKinds: kinds}, nil
}

// takenError names the field of the form that holds the place of a source.
func takenError(kind string) error {
	field := "repository"
	if kind == KindLinear {
		field = "team_id"
	}
	return problem.Invalid(problem.Field(field, gen.NotUnique))
}

// sourceFields is what create and update share.
type sourceFields struct {
	repository, team, linearProject string
	projectID                       *uuid.UUID
}

func (h *Handlers) key(kind string, f sourceFields) (string, error) {
	switch kind {
	case KindGitHub:
		if !repositoryPattern.MatchString(f.repository) {
			return "", problem.Invalid(problem.Field("repository", gen.InvalidFormat))
		}
		return strings.ToLower(f.repository), nil
	default:
		if !linearIDPattern.MatchString(f.team) {
			return "", problem.Invalid(problem.Field("team_id", gen.InvalidFormat))
		}
		if f.linearProject == "" {
			return f.team, nil
		}
		if !linearIDPattern.MatchString(f.linearProject) {
			return "", problem.Invalid(problem.Field("linear_project_id", gen.InvalidFormat))
		}
		return f.team + "/" + f.linearProject, nil
	}
}

func checkProject(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	p, err := q.GetProject(ctx, id)
	if db.IsNoRows(err) {
		return problem.Invalid(problem.Field("project_id", gen.UnknownProject))
	}
	if err != nil {
		return fmt.Errorf("load project: %w", err)
	}
	if p.Archived {
		return problem.Invalid(problem.Field("project_id", gen.ArchivedProject))
	}
	return nil
}

// CreateSource adds a source.
func (h *Handlers) CreateSource(ctx context.Context, req gen.CreateSourceRequestObject) (gen.CreateSourceResponseObject, error) {
	b := req.Body
	kind := string(b.Kind)
	if _, on := h.svc.Adapter(kind); !on {
		return nil, problem.Invalid(problem.Field("kind", gen.InvalidFormat))
	}
	name := strings.TrimSpace(b.Name)
	if name == "" {
		return nil, problem.Invalid(problem.Field("name", gen.Required))
	}
	f := sourceFields{projectID: b.ProjectId}
	if b.Repository != nil {
		f.repository = strings.TrimSpace(*b.Repository)
	}
	if b.TeamId != nil {
		f.team = strings.TrimSpace(*b.TeamId)
	}
	if b.LinearProjectId != nil {
		f.linearProject = strings.TrimSpace(*b.LinearProjectId)
	}
	key, err := h.key(kind, f)
	if err != nil {
		return nil, err
	}
	labels, err := cleanList("start_labels", b.StartLabels, nil)
	if err != nil {
		return nil, err
	}
	authors, err := cleanList("start_authors", b.StartAuthors, nil)
	if err != nil {
		return nil, err
	}
	enabled := b.Enabled == nil || *b.Enabled
	var out sqlcgen.Source
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		projectID := uuid.Nil
		if f.projectID != nil {
			projectID = *f.projectID
		} else if kind == KindGitHub {
			id, err := q.FindProjectByRepository(ctx, key)
			if err != nil && !db.IsNoRows(err) {
				return fmt.Errorf("find project: %w", err)
			}
			projectID = id
		}
		if projectID == uuid.Nil {
			return problem.Invalid(problem.Field("project_id", gen.Required))
		}
		if err := checkProject(ctx, q, projectID); err != nil {
			return err
		}
		var err error
		out, err = q.InsertSource(ctx, sqlcgen.InsertSourceParams{
			Kind: kind, Name: name, ExternalKey: key, ProjectID: projectID, StartLabels: labels, StartAuthors: authors, Enabled: enabled,
		})
		return err
	})
	if db.IsUniqueViolation(err, sourceKeyConstraint) {
		return nil, takenError(kind)
	}
	if err != nil {
		return nil, fmt.Errorf("create source: %w", err)
	}
	return gen.CreateSource201JSONResponse(sourceToAPI(out)), nil
}

// GetSource returns one source.
func (h *Handlers) GetSource(ctx context.Context, req gen.GetSourceRequestObject) (gen.GetSourceResponseObject, error) {
	s, err := sqlcgen.New(h.pool).GetSource(ctx, req.SourceId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get source: %w", err)
	}
	return gen.GetSource200JSONResponse(sourceToAPI(s)), nil
}

// UpdateSource changes a source.
func (h *Handlers) UpdateSource(ctx context.Context, req gen.UpdateSourceRequestObject) (gen.UpdateSourceResponseObject, error) {
	b := req.Body
	var out sqlcgen.Source
	var kind string
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		cur, err := q.GetSourceForUpdate(ctx, req.SourceId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock source: %w", err)
		}
		kind = cur.Kind
		p := sqlcgen.UpdateSourceParams{
			ID: cur.ID, Name: cur.Name, ExternalKey: cur.ExternalKey, ProjectID: cur.ProjectID,
			StartLabels: cur.StartLabels, StartAuthors: cur.StartAuthors, Enabled: cur.Enabled,
		}
		if b.Name != nil {
			if p.Name = strings.TrimSpace(*b.Name); p.Name == "" {
				return problem.Invalid(problem.Field("name", gen.Required))
			}
		}
		f := sourceFields{}
		if cur.Kind == KindGitHub {
			f.repository = cur.ExternalKey
		} else {
			f.team, f.linearProject = SplitKey(cur.ExternalKey)
		}
		if b.Repository != nil && cur.Kind == KindGitHub {
			f.repository = strings.TrimSpace(*b.Repository)
		}
		if b.TeamId != nil && cur.Kind == KindLinear {
			f.team = strings.TrimSpace(*b.TeamId)
		}
		if b.LinearProjectId != nil && cur.Kind == KindLinear {
			f.linearProject = strings.TrimSpace(*b.LinearProjectId)
		}
		if p.ExternalKey, err = h.key(cur.Kind, f); err != nil {
			return err
		}
		// A status comment is addressed by the number of its issue, so another
		// repository would send it to another issue.
		if cur.Kind == KindGitHub && p.ExternalKey != cur.ExternalKey {
			n, err := q.CountItemsOfSource(ctx, cur.ID)
			if err != nil {
				return fmt.Errorf("count items: %w", err)
			}
			if n > 0 {
				return problem.Conflict("The source has items, so its repository cannot change. Add a new source instead")
			}
		}
		if b.ProjectId != nil && *b.ProjectId != cur.ProjectID {
			if err := checkProject(ctx, q, *b.ProjectId); err != nil {
				return err
			}
			p.ProjectID = *b.ProjectId
		}
		if p.StartLabels, err = cleanList("start_labels", b.StartLabels, cur.StartLabels); err != nil {
			return err
		}
		if p.StartAuthors, err = cleanList("start_authors", b.StartAuthors, cur.StartAuthors); err != nil {
			return err
		}
		if b.Enabled != nil {
			p.Enabled = *b.Enabled
		}
		out, err = q.UpdateSource(ctx, p)
		return err
	})
	if db.IsUniqueViolation(err, sourceKeyConstraint) {
		return nil, takenError(kind)
	}
	if err != nil {
		return nil, err
	}
	return gen.UpdateSource200JSONResponse(sourceToAPI(out)), nil
}

// DeleteSource deletes a source without items.
func (h *Handlers) DeleteSource(ctx context.Context, req gen.DeleteSourceRequestObject) (gen.DeleteSourceResponseObject, error) {
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		src, err := q.GetSourceForUpdate(ctx, req.SourceId)
		if db.IsNoRows(err) {
			return problem.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock source: %w", err)
		}
		n, err := q.CountItemsOfSource(ctx, src.ID)
		if err != nil {
			return fmt.Errorf("count items: %w", err)
		}
		if n > 0 {
			return problem.Conflict("The source has items. Switch it off instead")
		}
		return q.DeleteSource(ctx, src.ID)
	})
	if err != nil {
		return nil, err
	}
	return gen.DeleteSource204Response{}, nil
}

// ListIncomingItems returns a page of items, newest first.
func (h *Handlers) ListIncomingItems(ctx context.Context, req gen.ListIncomingItemsRequestObject) (gen.ListIncomingItemsResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	q := sqlcgen.New(h.pool)
	p := sqlcgen.ListIncomingItemsParams{PageSize: page.Fetch(size), HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID}
	if req.Params.State != nil {
		s := string(*req.Params.State)
		p.State = &s
	}
	rows, err := q.ListIncomingItems(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list items: %w", err)
	}
	rows, next := page.Cut(rows, size, func(i sqlcgen.IncomingItem) page.Cursor { return page.Cursor{ID: i.ID} })
	sources := map[uuid.UUID]sqlcgen.Source{}
	items := make([]gen.IncomingItem, 0, len(rows))
	for _, r := range rows {
		src, ok := sources[r.SourceID]
		if !ok {
			if src, err = q.GetSource(ctx, r.SourceID); err != nil {
				return nil, fmt.Errorf("load source: %w", err)
			}
			sources[r.SourceID] = src
		}
		items = append(items, itemToAPI(r, src))
	}
	waiting, err := q.CountWaitingIncomingItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("count waiting items: %w", err)
	}
	return gen.ListIncomingItems200JSONResponse{Items: items, NextCursor: next, WaitingCount: int(waiting)}, nil
}

// sessionUserID returns the person of a web session. A call with an API token
// is refused: only a person at the web app decides about an item.
func sessionUserID(ctx context.Context) (uuid.UUID, error) {
	if _, ok := auth.APITokenFrom(ctx); ok {
		e := *problem.ErrSessionRequired
		e.Title = "Sign in with the web app to decide about an incoming item"
		return uuid.Nil, &e
	}
	u, ok := auth.UserFrom(ctx)
	if !ok || u.ID == uuid.Nil {
		return uuid.Nil, &problem.Error{Code: gen.Unauthenticated, Title: "Sign in to continue"}
	}
	return u.ID, nil
}

func (h *Handlers) decide(ctx context.Context, id uuid.UUID, do func(context.Context, uuid.UUID, uuid.UUID) (sqlcgen.IncomingItem, error)) (gen.IncomingItem, error) {
	user, err := sessionUserID(ctx)
	if err != nil {
		return gen.IncomingItem{}, err
	}
	item, err := do(ctx, id, user)
	switch {
	case db.IsNoRows(err):
		return gen.IncomingItem{}, problem.ErrNotFound
	case errors.Is(err, ErrNotWaiting):
		return gen.IncomingItem{}, problem.InvalidState("The item is not waiting for a decision")
	case errors.Is(err, ErrProjectArchived):
		return gen.IncomingItem{}, problem.Invalid(problem.Field("project_id", gen.ArchivedProject))
	case err != nil:
		return gen.IncomingItem{}, fmt.Errorf("decide: %w", err)
	}
	src, err := sqlcgen.New(h.pool).GetSource(ctx, item.SourceID)
	if err != nil {
		return gen.IncomingItem{}, fmt.Errorf("load source: %w", err)
	}
	return itemToAPI(item, src), nil
}

// AcceptIncomingItem starts the task of a waiting item for the person.
func (h *Handlers) AcceptIncomingItem(ctx context.Context, req gen.AcceptIncomingItemRequestObject) (gen.AcceptIncomingItemResponseObject, error) {
	out, err := h.decide(ctx, req.ItemId, h.svc.Accept)
	if err != nil {
		return nil, err
	}
	return gen.AcceptIncomingItem200JSONResponse(out), nil
}

// IgnoreIncomingItem ignores a waiting item.
func (h *Handlers) IgnoreIncomingItem(ctx context.Context, req gen.IgnoreIncomingItemRequestObject) (gen.IgnoreIncomingItemResponseObject, error) {
	out, err := h.decide(ctx, req.ItemId, h.svc.Ignore)
	if err != nil {
		return nil, err
	}
	return gen.IgnoreIncomingItem200JSONResponse(out), nil
}
