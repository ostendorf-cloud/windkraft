// SPDX-License-Identifier: Elastic-2.0

package task

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// nextRelease is the target of a task planned for the release after the last
// published one, whatever its version will be.
const nextRelease = "next"

// compareReleases orders "next" first and then the versions, highest first.
// The contract keeps each part of a version within 9 digits.
func compareReleases(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == nextRelease:
		return -1
	case b == nextRelease:
		return 1
	}
	return slices.Compare(versionParts(b), versionParts(a))
}

func versionParts(v string) []int {
	var out []int
	for part := range strings.SplitSeq(v, ".") {
		n, _ := strconv.Atoi(part)
		out = append(out, n)
	}
	return out
}

// SetTargetRelease plans tasks for a release or takes them out of it. It
// changes every named task or none.
func (h *Handlers) SetTargetRelease(ctx context.Context, req gen.SetTargetReleaseRequestObject) (gen.SetTargetReleaseResponseObject, error) {
	var items []gen.TaskSummary
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		var err error
		items, err = SetRelease(ctx, tx, actorOf(ctx), req.Body.TaskIds, req.Body.TargetRelease, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.SetTargetRelease200JSONResponse{Items: items}, nil
}

// SortedIDs returns the IDs once each, in the order the rows are locked.
func SortedIDs(ids []uuid.UUID) []uuid.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) })
	return slices.Compact(out)
}

// SetRelease plans every named task for the release, or none. It stores a move,
// by actor and with the reason when there is one, for each task whose target
// changes.
func SetRelease(
	ctx context.Context, tx *engine.Tx, actor engine.Actor, taskIDs []uuid.UUID, release, reason *string,
) ([]gen.TaskSummary, error) {
	ids := SortedIDs(taskIDs)
	q := tx.Queries()
	locked, err := q.LockTasksForRelease(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("lock tasks: %w", err)
	}
	if len(locked) != len(ids) {
		return nil, problem.ErrNotFound
	}
	if err := q.InsertReleaseMoves(ctx, sqlcgen.InsertReleaseMovesParams{
		TaskIds: ids, TargetRelease: release, UserID: actor.UserID, ByOrchestrator: actor.Orchestrator, Reason: reason,
	}); err != nil {
		return nil, fmt.Errorf("store the moves: %w", err)
	}
	if err := q.SetTargetRelease(ctx, sqlcgen.SetTargetReleaseParams{TaskIds: ids, TargetRelease: release}); err != nil {
		return nil, fmt.Errorf("set the target release: %w", err)
	}
	rows, err := q.ListTasksByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	items := make([]gen.TaskSummary, 0, len(rows))
	for _, r := range rows {
		tx.TaskChanged(r)
		items = append(items, summary(r))
	}
	return items, attachLinks(ctx, q, refs(items)...)
}

func projectMustExist(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	if _, err := q.GetProject(ctx, id); db.IsNoRows(err) {
		return problem.ErrNotFound
	} else if err != nil {
		return fmt.Errorf("get project: %w", err)
	}
	return nil
}

// groupReleases turns the counts into the releases of each project, "next" first
// and then the versions, highest first.
func groupReleases(rows []sqlcgen.CountReleaseGroupsRow) map[uuid.UUID][]gen.Release {
	type key struct {
		project uuid.UUID
		release string
	}
	byKey := map[key]*gen.Release{}
	for _, r := range rows {
		k := key{r.ProjectID, r.Release}
		rel := byKey[k]
		if rel == nil {
			rel = &gen.Release{Release: r.Release, PublishedAt: r.PublishedAt}
			byKey[k] = rel
		}
		n := int(r.Tasks)
		switch r.TaskGroup {
		case "done":
			rel.Counts.Done = n
		case "late":
			rel.Counts.Late = n
		case "running":
			rel.Counts.Running = n
		case "waiting":
			rel.Counts.Waiting = n
		case "not_started":
			rel.Counts.NotStarted = n
		}
	}
	out := map[uuid.UUID][]gen.Release{}
	for k, rel := range byKey {
		out[k.project] = append(out[k.project], *rel)
	}
	for _, list := range out {
		slices.SortFunc(list, func(a, b gen.Release) int { return compareReleases(a.Release, b.Release) })
	}
	return out
}

// releases returns every release of a project with its counts, in the order of
// the list.
func releases(ctx context.Context, q *sqlcgen.Queries, project uuid.UUID) ([]gen.Release, error) {
	rows, err := q.CountReleaseGroups(ctx, []uuid.UUID{project})
	if err != nil {
		return nil, fmt.Errorf("count the releases: %w", err)
	}
	if list := groupReleases(rows)[project]; list != nil {
		return list, nil
	}
	return []gen.Release{}, nil
}

// latestReleases keeps the releases of one project the list of all projects
// holds: every unpublished one, the highest published version, and an older
// one that still needs a decision. list is in the order of compareReleases.
func latestReleases(list []gen.Release) []gen.Release {
	latest := false
	return slices.DeleteFunc(list, func(r gen.Release) bool {
		if r.PublishedAt == nil {
			return false
		}
		if !latest {
			latest = true
			return false
		}
		c := r.Counts
		return c.Late+c.Running+c.Waiting+c.NotStarted == 0
	})
}

// compareProjectReleases is the order of the list of all projects: unpublished
// releases by project, then the published ones, newest first. Names compare
// without case first, as a person reads a list.
func compareProjectReleases(a, b gen.ProjectRelease) int {
	switch {
	case a.PublishedAt == nil && b.PublishedAt != nil:
		return -1
	case a.PublishedAt != nil && b.PublishedAt == nil:
		return 1
	case a.PublishedAt != nil:
		if c := b.PublishedAt.Compare(*a.PublishedAt); c != 0 {
			return c
		}
	}
	return cmp.Or(
		cmp.Compare(strings.ToLower(a.ProjectName), strings.ToLower(b.ProjectName)),
		cmp.Compare(a.ProjectName, b.ProjectName),
		cmp.Compare(a.ProjectId.String(), b.ProjectId.String()),
		compareReleases(a.Release, b.Release),
	)
}

// The cursor of the list of all projects holds the whole sort key, so it keeps
// its place when a release is published or goes away between two pages. The ID
// is the project, the name is "<published_at or -> <release> <project name>".
func projectReleaseCursor(r gen.ProjectRelease) page.Cursor {
	at := "-"
	if r.PublishedAt != nil {
		at = r.PublishedAt.UTC().Format(time.RFC3339Nano)
	}
	return page.Cursor{ID: r.ProjectId, Name: at + " " + r.Release + " " + r.ProjectName}
}

// afterProjectRelease reads the item a cursor names.
func afterProjectRelease(c page.Cursor) (gen.ProjectRelease, error) {
	invalid := problem.Invalid(problem.Field("cursor", gen.InvalidFormat))
	parts := strings.SplitN(c.Name, " ", 3)
	if len(parts) != 3 || parts[1] == "" {
		return gen.ProjectRelease{}, invalid
	}
	out := gen.ProjectRelease{ProjectId: c.ID, ProjectName: parts[2], Release: parts[1]}
	if parts[0] != "-" {
		at, err := time.Parse(time.RFC3339Nano, parts[0])
		if err != nil {
			return gen.ProjectRelease{}, invalid
		}
		out.PublishedAt = &at
	}
	return out, nil
}

// ListAllReleases returns a page of the open and latest releases of all
// projects that are not archived. There are few, so the page is cut here.
func (h *Handlers) ListAllReleases(ctx context.Context, req gen.ListAllReleasesRequestObject) (gen.ListAllReleasesResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	var after *gen.ProjectRelease
	if cursor != (page.Cursor{}) {
		item, err := afterProjectRelease(cursor)
		if err != nil {
			return nil, err
		}
		after = &item
	}
	q := sqlcgen.New(h.svc.Pool())
	projects, err := q.ListUnarchivedProjectNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the projects: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(projects))
	for _, p := range projects {
		ids = append(ids, p.ID)
	}
	rows, err := q.CountReleaseGroups(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("count the releases: %w", err)
	}
	byProject := groupReleases(rows)
	all := []gen.ProjectRelease{}
	for _, p := range projects {
		for _, r := range latestReleases(byProject[p.ID]) {
			item := gen.ProjectRelease{
				ProjectId: p.ID, ProjectName: p.Name,
				Release: r.Release, PublishedAt: r.PublishedAt, Counts: r.Counts,
			}
			if after == nil || compareProjectReleases(item, *after) > 0 {
				all = append(all, item)
			}
		}
	}
	slices.SortFunc(all, compareProjectReleases)
	items, next := page.Cut(all, page.Size(req.Params.Limit), projectReleaseCursor)
	return gen.ListAllReleases200JSONResponse{Items: items, NextCursor: next}, nil
}

// ListReleases returns a page of releases: "next" first, then the versions,
// highest first. A project has few releases, so the page is cut here.
func (h *Handlers) ListReleases(ctx context.Context, req gen.ListReleasesRequestObject) (gen.ListReleasesResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	q := sqlcgen.New(h.svc.Pool())
	if err := projectMustExist(ctx, q, req.ProjectId); err != nil {
		return nil, err
	}
	all, err := releases(ctx, q, req.ProjectId)
	if err != nil {
		return nil, err
	}
	if cursor.ID != uuid.Nil {
		all = slices.DeleteFunc(all, func(r gen.Release) bool { return compareReleases(r.Release, cursor.Name) <= 0 })
	}
	items, next := page.Cut(all, page.Size(req.Params.Limit), func(r gen.Release) page.Cursor {
		return page.Cursor{ID: req.ProjectId, Name: r.Release}
	})
	return gen.ListReleases200JSONResponse{Items: items, NextCursor: next}, nil
}

// releaseDetail returns one release with the first tasks of each group. A
// release nothing names is empty.
func (h *Handlers) releaseDetail(ctx context.Context, q *sqlcgen.Queries, project uuid.UUID, name string) (gen.ReleaseDetail, error) {
	all, err := releases(ctx, q, project)
	if err != nil {
		return gen.ReleaseDetail{}, err
	}
	out := gen.ReleaseDetail{Release: name, Groups: gen.ReleaseGroups{
		Done: []gen.TaskSummary{}, Late: []gen.TaskSummary{}, Running: []gen.TaskSummary{},
		Waiting: []gen.TaskSummary{}, NotStarted: []gen.TaskSummary{},
	}, MovedOut: []gen.MovedOutTask{}}
	if i := slices.IndexFunc(all, func(r gen.Release) bool { return r.Release == name }); i >= 0 {
		out.PublishedAt, out.Counts = all[i].PublishedAt, all[i].Counts
	}
	rows, err := q.ReleaseTasks(ctx, sqlcgen.ReleaseTasksParams{ProjectID: project, Release: name, Published: out.PublishedAt != nil})
	if err != nil {
		return gen.ReleaseDetail{}, fmt.Errorf("list the tasks of the release: %w", err)
	}
	groups := map[string]*[]gen.TaskSummary{
		"done": &out.Groups.Done, "late": &out.Groups.Late, "running": &out.Groups.Running,
		"waiting": &out.Groups.Waiting, "not_started": &out.Groups.NotStarted,
	}
	for _, r := range rows {
		list := groups[r.TaskGroup]
		*list = append(*list, boardSummary(sqlcgen.BoardTasksRow{
			ID: r.ID, Number: r.Number, ProjectID: r.ProjectID, Title: r.Title, Priority: r.Priority, State: r.State,
			StepKey: r.StepKey, StepStatus: r.StepStatus, CurrentRunID: r.CurrentRunID, SuggestionTarget: r.SuggestionTarget,
			AttentionReason: r.AttentionReason, RunnerID: r.RunnerID, CreatedBy: r.CreatedBy, InitiativeID: r.InitiativeID,
			UpdatedAt: r.UpdatedAt, AttentionAudience: r.AttentionAudience, PassedOnReason: r.PassedOnReason, PersonReason: r.PersonReason,
			TargetRelease: r.TargetRelease, ReleasedIn: r.ReleasedIn,
		}))
	}
	g := out.Groups
	if err := attachLinks(ctx, q, refs(g.Done, g.Late, g.Running, g.Waiting, g.NotStarted)...); err != nil {
		return gen.ReleaseDetail{}, err
	}
	if out.MovedOut, err = movedOut(ctx, q, project, name); err != nil {
		return gen.ReleaseDetail{}, err
	}
	if out.TagCheck, err = h.tagCheck(ctx, q, project, name); err != nil {
		return gen.ReleaseDetail{}, err
	}
	return out, nil
}

// movedOut returns the tasks that were taken out of a release, newest move
// first.
func movedOut(ctx context.Context, q *sqlcgen.Queries, project uuid.UUID, release string) ([]gen.MovedOutTask, error) {
	moves, err := q.ListMovedOut(ctx, sqlcgen.ListMovedOutParams{ProjectID: project, Release: release})
	if err != nil {
		return nil, fmt.Errorf("list the moved tasks: %w", err)
	}
	out := make([]gen.MovedOutTask, 0, len(moves))
	if len(moves) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(moves))
	for i, m := range moves {
		ids[i] = m.TaskID
	}
	rows, err := q.ListTasksByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	tasks := make(map[uuid.UUID]gen.TaskSummary, len(rows))
	for _, r := range rows {
		tasks[r.ID] = summary(r)
	}
	for _, m := range moves {
		item := gen.MovedOutTask{
			Task: tasks[m.TaskID], MovedAt: m.CreatedAt, Reason: m.Reason,
			MovedBy: gen.TaskHoldAuthor{ByOrchestrator: m.ByOrchestrator},
		}
		if m.UserID != nil && m.GithubLogin != nil {
			u := gen.User{Id: *m.UserID, GithubLogin: *m.GithubLogin, Name: m.UserName}
			if m.AvatarUrl != nil {
				u.AvatarUrl = *m.AvatarUrl
			}
			item.MovedBy.User = &u
		}
		out = append(out, item)
	}
	items := make([]*gen.TaskSummary, len(out))
	for i := range out {
		items[i] = &out[i].Task
	}
	return out, attachLinks(ctx, q, items...)
}

// GetRelease returns one release with its tasks.
func (h *Handlers) GetRelease(ctx context.Context, req gen.GetReleaseRequestObject) (gen.GetReleaseResponseObject, error) {
	q := sqlcgen.New(h.svc.Pool())
	if err := projectMustExist(ctx, q, req.ProjectId); err != nil {
		return nil, err
	}
	out, err := h.releaseDetail(ctx, q, req.ProjectId, req.Release)
	if err != nil {
		return nil, err
	}
	return gen.GetRelease200JSONResponse(out), nil
}

// PublishRelease records that a version is published and which finished tasks
// it contains. It asks for the comparison with the tags and does not wait for it.
func (h *Handlers) PublishRelease(ctx context.Context, req gen.PublishReleaseRequestObject) (gen.PublishReleaseResponseObject, error) {
	var given *time.Time
	if req.Body != nil && req.Body.PublishedAt != nil {
		// The database keeps microseconds: a repeat must compare equal.
		at := req.Body.PublishedAt.Truncate(time.Microsecond)
		given = &at
	}
	var out gen.ReleaseDetail
	err := h.svc.Do(ctx, func(tx *engine.Tx) error {
		added, err := publish(ctx, tx.Queries(), req.ProjectId, req.Release, given, time.Now())
		if err != nil {
			return err
		}
		if added {
			if err := wakePublished(ctx, tx, req.ProjectId, req.Release); err != nil {
				return err
			}
		}
		pid := req.ProjectId
		// A repeat can assign further tasks, so a running check starts again.
		if h.wakeTagCheck != nil {
			if _, err := tx.Queries().RequestTagCheck(ctx, sqlcgen.RequestTagCheckParams{ProjectID: pid, Version: req.Release, Renew: true}); err != nil {
				return fmt.Errorf("ask for the tag check: %w", err)
			}
		}
		tx.Publish(events.Event{Kind: events.KindProject, ID: pid, ProjectID: &pid})
		out, err = h.releaseDetail(ctx, tx.Queries(), pid, req.Release)
		return err
	})
	if err != nil {
		return nil, err
	}
	if h.wakeTagCheck != nil {
		h.wakeTagCheck()
	}
	return gen.PublishRelease200JSONResponse(out), nil
}

// wakePublished tells the orchestrator that a version is published, with the
// tasks it took out of it and has to plan again.
func wakePublished(ctx context.Context, tx *engine.Tx, project uuid.UUID, version string) error {
	q := tx.Queries()
	p, err := q.GetProject(ctx, project)
	if err != nil {
		return fmt.Errorf("get project: %w", err)
	}
	rows, err := q.ListTasksToPlanAgain(ctx, sqlcgen.ListTasksToPlanAgainParams{ProjectID: project, Version: version})
	if err != nil {
		return fmt.Errorf("list the tasks to plan again: %w", err)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Version %s of %s is published.", version, p.Name)
	if len(rows) > 0 {
		text.WriteString(" You took these tasks out of it, to plan them for next now:")
	}
	for _, r := range rows {
		fmt.Fprintf(&text, " #%d %s (task %s)", r.Number, r.Title, r.ID)
		if r.Reason != nil {
			fmt.Fprintf(&text, ", taken out because: %s", *r.Reason)
		}
		text.WriteByte(';')
	}
	return tx.WakeOrchestrator(ctx, engine.WakeEvent{
		Kind: engine.WakeReleasePublished, ProjectID: &project, Release: version,
		Detail: strings.TrimSuffix(text.String(), ";"), Delay: engine.WakeWindow,
	})
}

// publish runs inside one transaction. given is the time of the publication,
// nil for now. It reports whether the version was not published before.
func publish(
	ctx context.Context, q *sqlcgen.Queries, project uuid.UUID, version string, given *time.Time, now time.Time,
) (bool, error) {
	if given != nil && given.After(now) {
		return false, problem.Invalid(problem.Field("published_at", gen.OutOfRange))
	}
	if _, err := q.GetProject(ctx, project); db.IsNoRows(err) {
		return false, problem.ErrNotFound
	} else if err != nil {
		return false, fmt.Errorf("get project: %w", err)
	}
	if err := q.LockReleasePublication(ctx, project.String()); err != nil {
		return false, fmt.Errorf("lock the publication: %w", err)
	}
	published, err := q.ListPublishedReleases(ctx, project)
	if err != nil {
		return false, fmt.Errorf("list the published releases: %w", err)
	}
	if _, err := q.LockTasksForPublish(ctx, project); err != nil {
		return false, fmt.Errorf("lock tasks: %w", err)
	}
	added := false
	assign := sqlcgen.AssignReleasedInParams{ProjectID: project, Version: version}
	if i := slices.IndexFunc(published, func(r sqlcgen.ListPublishedReleasesRow) bool { return r.Version == version }); i >= 0 {
		// A repeat: only the tasks of this target.
		if given != nil && !given.Equal(published[i].PublishedAt) {
			return false, problem.InvalidState("The version was published at another time")
		}
		assign.PublishedAt = published[i].PublishedAt
	} else {
		added = true
		assign.PublishedAt = now.Truncate(time.Microsecond)
		if given != nil {
			assign.PublishedAt = *given
		}
		assign.Newest = true
		if len(published) > 0 {
			highest := slices.MinFunc(published, func(a, b sqlcgen.ListPublishedReleasesRow) int {
				return compareReleases(a.Version, b.Version)
			})
			assign.Newest = compareReleases(version, highest.Version) < 0
			assign.PreviousPublishedAt = &highest.PublishedAt
		}
		if assign.Newest {
			if _, err := q.MoveNextToVersion(ctx, sqlcgen.MoveNextToVersionParams{ProjectID: project, Version: version}); err != nil {
				return false, fmt.Errorf("move next to the version: %w", err)
			}
			if err := q.RenameNextInReleaseMoves(ctx, sqlcgen.RenameNextInReleaseMovesParams{
				ProjectID: project, Version: version,
			}); err != nil {
				return false, fmt.Errorf("rename next in the moves: %w", err)
			}
		}
		if err := q.InsertProjectRelease(ctx, sqlcgen.InsertProjectReleaseParams{
			ProjectID: project, Version: version, PublishedAt: assign.PublishedAt,
		}); err != nil {
			return false, fmt.Errorf("insert the release: %w", err)
		}
	}
	if err := q.AssignReleasedIn(ctx, assign); err != nil {
		return false, fmt.Errorf("assign the finished tasks: %w", err)
	}
	return added, nil
}
