// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/page"
)

// target sets or, with an empty release, clears the target of tasks.
func (e *env) target(release string, ids ...uuid.UUID) []gen.TaskSummary {
	e.t.Helper()
	var value any
	if release != "" {
		value = release
	}
	return decode[gen.TargetReleaseResult](e.t, e.do(http.MethodPost, "/tasks/target-release",
		map[string]any{"task_ids": ids, "target_release": value}), http.StatusOK).Items
}

// doneTask inserts a finished task that was done at a time.
func (e *env) doneTask(project uuid.UUID, at time.Time, pullRequest bool) uuid.UUID {
	e.t.Helper()
	id := e.task(project, "done", "")
	var url *string
	if pullRequest {
		u := "https://github.com/example/shop/pull/1"
		url = &u
	}
	e.exec("UPDATE tasks SET state_changed_at = $2, pull_request_url = $3 WHERE id = $1", id, at, url)
	return id
}

func (e *env) release(project uuid.UUID, name string) gen.ReleaseDetail {
	e.t.Helper()
	return decode[gen.ReleaseDetail](e.t, e.do(http.MethodGet, "/projects/"+project.String()+"/releases/"+name, nil), http.StatusOK)
}

func (e *env) publish(project uuid.UUID, version string, at *time.Time) gen.ReleaseDetail {
	e.t.Helper()
	body := map[string]any{}
	if at != nil {
		body["published_at"] = at
	}
	return decode[gen.ReleaseDetail](e.t, e.do(http.MethodPost, "/projects/"+project.String()+"/releases/"+version+"/publish", body), http.StatusOK)
}

// releaseOf returns the target and the real version of a task, "" for none.
func (e *env) releaseOf(id uuid.UUID) [2]string {
	e.t.Helper()
	task := e.getTask(id)
	var out [2]string
	if task.TargetRelease != nil {
		out[0] = *task.TargetRelease
	}
	if task.ReleasedIn != nil {
		out[1] = *task.ReleasedIn
	}
	return out
}

func (e *env) expectRelease(name string, id uuid.UUID, target, released string) {
	e.t.Helper()
	if got := e.releaseOf(id); got != [2]string{target, released} {
		e.t.Errorf("%s: target, released = %q, want [%q %q]", name, got, target, released)
	}
}

func idsOf(tasks []gen.TaskSummary) []uuid.UUID {
	out := []uuid.UUID{}
	for _, task := range tasks {
		out = append(out, task.Id)
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return out
}

func sorted(ids ...uuid.UUID) []uuid.UUID {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

func TestSetTargetRelease(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	created := decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": project.Id, "title": "planned", "target_release": "0.9.0"}), http.StatusCreated)
	e.expectRelease("created", created.Id, "0.9.0", "")
	done := e.doneTask(project.Id, time.Now(), false)
	plain := e.newTask(project.Id, "plain")

	if got := e.target("next", created.Id, done, plain.Id, plain.Id); len(got) != 3 || *got[0].TargetRelease != "next" {
		t.Fatalf("changed tasks = %+v", got)
	}
	e.expectRelease("a finished task", done, "next", "")
	e.target("", done)
	e.expectRelease("cleared", done, "", "")

	rec := e.do(http.MethodPost, "/tasks/target-release",
		map[string]any{"task_ids": []uuid.UUID{created.Id, uuid.New()}, "target_release": "1.0.0"})
	expectProblem(t, rec, http.StatusNotFound, gen.NotFound)
	e.expectRelease("an unknown ID changes nothing", created.Id, "next", "")

	for _, bad := range []string{"v0.9.0", "0.9", "00.9.0", "0.9.0-rc.1", "1234567890.0.0", "Next", ""} {
		rec := e.do(http.MethodPost, "/tasks/target-release",
			map[string]any{"task_ids": []uuid.UUID{created.Id}, "target_release": bad})
		expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
		rec = e.do(http.MethodPost, "/tasks", map[string]any{"project_id": project.Id, "title": "t", "target_release": bad})
		expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
	}
	expectProblem(t, e.do(http.MethodPost, "/tasks/target-release", map[string]any{"task_ids": []uuid.UUID{created.Id}}),
		http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPost, "/tasks/target-release", map[string]any{"task_ids": []uuid.UUID{}, "target_release": "next"}),
		http.StatusBadRequest, gen.ValidationFailed)
}

func TestReleaseGroups(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()

	active := func(status string) uuid.UUID {
		id := e.task(project.Id, "active", "build")
		e.exec("UPDATE tasks SET step_status = $2 WHERE id = $1", id, status)
		return id
	}
	running, checking := active("running"), active("checking")
	waiting, person := active("waiting"), active("waiting_for_person")
	attention := e.task(project.Id, "needs_attention", "build")
	backlog, fresh := e.task(project.Id, "backlog", ""), e.task(project.Id, "new", "")
	done := e.doneTask(project.Id, time.Now(), false)
	canceled := e.task(project.Id, "canceled", "")
	all := []uuid.UUID{running, checking, waiting, person, attention, backlog, fresh, done, canceled}
	e.target("1.0.0", all...)
	e.task(project.Id, "new", "") // a task without a release

	got := e.release(project.Id, "1.0.0")
	want := gen.ReleaseCounts{Done: 1, Running: 2, Waiting: 3, NotStarted: 2}
	if got.Counts != want || got.PublishedAt != nil {
		t.Errorf("counts = %+v, want %+v", got.Counts, want)
	}
	groups := map[string][2][]uuid.UUID{
		"done":        {idsOf(got.Groups.Done), sorted(done)},
		"late":        {idsOf(got.Groups.Late), {}},
		"running":     {idsOf(got.Groups.Running), sorted(running, checking)},
		"waiting":     {idsOf(got.Groups.Waiting), sorted(waiting, person, attention)},
		"not_started": {idsOf(got.Groups.NotStarted), sorted(backlog, fresh)},
	}
	for name, g := range groups {
		if !slices.Equal(g[0], g[1]) {
			t.Errorf("%s = %v, want %v", name, g[0], g[1])
		}
	}
	empty := e.release(project.Id, "9.9.9")
	if empty.Counts != (gen.ReleaseCounts{}) || len(empty.Groups.Done) != 0 {
		t.Errorf("an unknown release = %+v", empty)
	}
	expectProblem(t, e.do(http.MethodGet, "/projects/"+uuid.NewString()+"/releases/next", nil), http.StatusNotFound, gen.NotFound)
	expectProblem(t, e.do(http.MethodGet, "/projects/"+uuid.NewString()+"/releases", nil), http.StatusNotFound, gen.NotFound)
}

// The view, the task list and the board use one rule for the tasks of a release.
func TestReleaseViewListAndBoardAgree(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	hour := time.Now().Add(-time.Hour)

	shippedEarly := e.doneTask(project.Id, hour, false)
	inRelease := e.doneTask(project.Id, hour, false)
	open := e.task(project.Id, "new", "")
	e.target("0.9.0", inRelease, open)
	e.target("0.10.0", shippedEarly)
	// Planned for 0.10.0 and finished before 0.9.0: the new highest version takes it.
	e.publish(project.Id, "0.9.0", nil)
	e.expectRelease("shipped early", shippedEarly, "0.10.0", "0.9.0")

	for name, want := range map[string][]uuid.UUID{
		"0.9.0":  sorted(shippedEarly, inRelease, open),
		"0.10.0": sorted(shippedEarly),
	} {
		view := e.release(project.Id, name).Groups
		inView := idsOf(slices.Concat(view.Done, view.Late, view.Running, view.Waiting, view.NotStarted))
		list := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks?release="+name+"&project_id="+project.Id.String(), nil), http.StatusOK)
		board := decode[gen.Board](t, e.do(http.MethodGet, "/projects/"+project.Id.String()+"/board?release="+name, nil), http.StatusOK)
		var onBoard []gen.TaskSummary
		count := 0
		for _, c := range board.Columns {
			onBoard = append(onBoard, c.Tasks...)
			count += c.Count
		}
		if !slices.Equal(inView, want) || !slices.Equal(idsOf(list.Items), want) || !slices.Equal(idsOf(onBoard), want) || count != len(want) {
			t.Errorf("%s: view %v, list %v, board %v (%d), want %v", name, inView, idsOf(list.Items), idsOf(onBoard), count, want)
		}
	}
	// A task that shipped earlier than planned counts as done.
	if got := e.release(project.Id, "0.10.0"); got.Counts.Done != 1 || *got.Groups.Done[0].ReleasedIn != "0.9.0" {
		t.Errorf("0.10.0 = %+v", got)
	}
}

func TestPublishRelease(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wf, project := e.taskFlow()
	other := e.project("other", wf.Id)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(hours int) time.Time { return now.Add(time.Duration(hours) * time.Hour) }

	history := e.doneTask(project.Id, at(-100), true)
	targeted := e.doneTask(project.Id, at(-90), false)
	next := e.doneTask(project.Id, at(-90), false)
	open := e.task(project.Id, "new", "")
	afterwards := e.doneTask(project.Id, at(-70), false)
	foreign := e.doneTask(other.Id, at(-90), true)
	e.target("0.9.0", targeted, afterwards)
	e.target("next", next, open, foreign)

	first := at(-80)
	got := e.publish(project.Id, "0.9.0", &first)
	e.expectRelease("targeted", targeted, "0.9.0", "0.9.0")
	e.expectRelease("next", next, "0.9.0", "0.9.0")
	e.expectRelease("unfinished", open, "0.9.0", "")
	e.expectRelease("finished after the release", afterwards, "0.9.0", "")
	e.expectRelease("history without a target", history, "", "")
	e.expectRelease("another project", foreign, "next", "")
	want := gen.ReleaseCounts{Done: 2, Late: 1, NotStarted: 1}
	if got.Counts != want || got.PublishedAt == nil || !got.PublishedAt.Equal(first) {
		t.Errorf("published release = %+v, want %+v", got, want)
	}

	// A repeat leaves next alone; another time is refused.
	planned := e.task(project.Id, "new", "")
	e.target("next", planned)
	e.publish(project.Id, "0.9.0", &first)
	e.publish(project.Id, "0.9.0", nil)
	e.expectRelease("after a repeat", planned, "next", "")
	path := "/projects/" + project.Id.String() + "/releases/0.9.0/publish"
	expectProblem(t, e.do(http.MethodPost, path, map[string]any{"published_at": at(-79)}), http.StatusConflict, gen.InvalidState)
	p := expectProblem(t, e.do(http.MethodPost, "/projects/"+project.Id.String()+"/releases/2.0.0/publish",
		map[string]any{"published_at": at(1)}), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "published_at", gen.OutOfRange)
	expectProblem(t, e.do(http.MethodPost, "/projects/"+project.Id.String()+"/releases/next/publish", map[string]any{}),
		http.StatusBadRequest, gen.ValidationFailed)
	expectProblem(t, e.do(http.MethodPost, "/projects/"+uuid.NewString()+"/releases/1.0.0/publish", map[string]any{}),
		http.StatusNotFound, gen.NotFound)

	// The second publication also takes the untargeted tasks with a pull
	// request that finished in between.
	merged := e.doneTask(project.Id, at(-60), true)
	noPull := e.doneTask(project.Id, at(-60), false)
	e.publish(project.Id, "0.10.0", nil)
	e.expectRelease("merged in between", merged, "", "0.10.0")
	e.expectRelease("without a pull request", noPull, "", "")
	e.expectRelease("old history", history, "", "")
	e.expectRelease("late of 0.9.0", afterwards, "0.9.0", "0.10.0")
	e.expectRelease("next", planned, "0.10.0", "")

	// A lower version touches only its own tasks.
	e.target("next", open)
	patch := e.doneTask(project.Id, at(-60), false)
	untargeted := e.doneTask(project.Id, at(-60), true)
	e.target("0.9.1", patch)
	e.publish(project.Id, "0.9.1", nil)
	e.expectRelease("the patch", patch, "0.9.1", "0.9.1")
	e.expectRelease("untargeted", untargeted, "", "")
	e.expectRelease("next stays", open, "next", "")

	// 0.10.0 sorts above 0.9.0, and next comes first.
	var names []string
	_, names = pages(t, e, "/projects/"+project.Id.String()+"/releases", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.ReleaseList](t, rec, http.StatusOK)
		var out []string
		for _, r := range list.Items {
			out = append(out, r.Release)
		}
		return out, list.NextCursor
	})
	if !slices.Equal(names, []string{"next", "0.10.0", "0.9.1", "0.9.0"}) {
		t.Errorf("releases = %v", names)
	}
	// A published version without a task is listed.
	e.publish(other.Id, "3.0.0", nil)
	list := decode[gen.ReleaseList](t, e.do(http.MethodGet, "/projects/"+other.Id.String()+"/releases", nil), http.StatusOK)
	if len(list.Items) != 1 || list.Items[0].Release != "3.0.0" {
		t.Errorf("releases of the other project = %+v", list.Items)
	}
}

// allReleases reads one page of the list of all projects as "name release".
func (e *env) allReleases(query string) ([]string, *string) {
	e.t.Helper()
	list := decode[gen.ProjectReleaseList](e.t, e.do(http.MethodGet, "/releases"+query, nil), http.StatusOK)
	out := []string{}
	for _, r := range list.Items {
		out = append(out, r.ProjectName+" "+r.Release)
	}
	return out, list.NextCursor
}

func (e *env) expectAllReleases(name string, want ...string) {
	e.t.Helper()
	if got, _ := e.allReleases(""); !slices.Equal(got, append([]string{}, want...)) {
		e.t.Errorf("%s: releases = %q, want %q", name, got, want)
	}
}

func TestListAllReleases(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wf, shop := e.taskFlow()
	e.expectAllReleases("no release anywhere")

	// "another" sorts first by name and has no release.
	e.project("another", wf.Id)
	// The capital does not move Billing behind shop.
	billing := e.project("Billing", wf.Id)
	archived := e.project("old", wf.Id)
	now := time.Now().UTC().Truncate(time.Second)
	at := func(hours int) *time.Time {
		v := now.Add(time.Duration(hours) * time.Hour)
		return &v
	}

	e.publish(archived.Id, "1.0.0", at(-1))
	e.exec("UPDATE projects SET archived = true WHERE id = $1", archived.Id)
	e.publish(shop.Id, "0.8.0", at(-30))
	e.publish(shop.Id, "0.9.0", at(-20))
	e.publish(billing.Id, "2.0.0", at(-10))
	planned := e.task(shop.Id, "new", "")
	e.target("next", planned)
	higher := e.task(shop.Id, "new", "")
	e.target("0.10.0", higher)
	// The version billing has published is only planned in shop.
	same := e.task(shop.Id, "new", "")
	e.target("2.0.0", same)
	e.target("next", e.task(billing.Id, "new", ""))

	shopName := shop.Name
	e.expectAllReleases("order", "Billing next", shopName+" next", shopName+" 2.0.0", shopName+" 0.10.0",
		"Billing 2.0.0", shopName+" 0.9.0")

	list := decode[gen.ProjectReleaseList](t, e.do(http.MethodGet, "/releases", nil), http.StatusOK)
	for _, r := range list.Items {
		if r.Release != "2.0.0" {
			continue
		}
		published := r.ProjectId == billing.Id
		want := gen.ReleaseCounts{}
		if !published {
			want = gen.ReleaseCounts{NotStarted: 1}
		}
		if r.Counts != want || (r.PublishedAt != nil) != published {
			t.Errorf("2.0.0 of %s = %+v", r.ProjectName, r)
		}
	}

	// An older published version comes back while a task in it needs a decision.
	old := e.task(shop.Id, "new", "")
	e.target("0.8.0", old)
	e.expectAllReleases("needs a decision", "Billing next", shopName+" next", shopName+" 2.0.0", shopName+" 0.10.0",
		"Billing 2.0.0", shopName+" 0.9.0", shopName+" 0.8.0")

	// Pages of one give every item once.
	all, _ := e.allReleases("")
	got, next := e.allReleases("?limit=1")
	for next != nil {
		var more []string
		more, next = e.allReleases("?limit=1&cursor=" + *next)
		got = append(got, more...)
	}
	if !slices.Equal(got, all) {
		t.Errorf("pages = %q, want %q", got, all)
	}

	for _, cursor := range []string{
		"!", page.Encode(page.Cursor{Name: "nonsense"}), page.Encode(page.Cursor{ID: shop.Id, Name: "yesterday next shop"}),
		page.Encode(page.Cursor{ID: shop.Id}),
	} {
		p := expectProblem(t, e.do(http.MethodGet, "/releases?cursor="+cursor, nil), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "cursor", gen.InvalidFormat)
	}
}

// The cursor keeps its place when the release it stands on is published between
// two pages: every release behind it still comes. The published one moves behind
// the unpublished ones, so it comes a second time.
func TestListAllReleasesPublishedBetweenPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wf, _ := e.taskFlow()
	first := e.project("a", wf.Id).Id
	for _, id := range []uuid.UUID{first, e.project("b", wf.Id).Id, e.project("c", wf.Id).Id} {
		e.target("1.0.0", e.task(id, "new", ""))
	}

	got, next := e.allReleases("?limit=1")
	e.publish(first, "1.0.0", nil)
	for next != nil {
		var more []string
		more, next = e.allReleases("?limit=1&cursor=" + *next)
		got = append(got, more...)
	}
	if want := []string{"a 1.0.0", "b 1.0.0", "c 1.0.0", "a 1.0.0"}; !slices.Equal(got, want) {
		t.Errorf("pages = %q, want %q", got, want)
	}
}

// Two projects may have one name, and the longest name still fits in a cursor.
func TestListAllReleasesWithEqualAndLongNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wf, _ := e.taskFlow()
	name := strings.Repeat("\U0001F32C", 100)
	ids := []uuid.UUID{e.project("one", wf.Id).Id, e.project("two", wf.Id).Id}
	for _, id := range ids {
		e.exec("UPDATE projects SET name = $2 WHERE id = $1", id, name)
		e.publish(id, "1.0.0", nil)
		e.target("next", e.task(id, "new", ""))
	}
	_, got := pages(t, e, "/releases", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.ProjectReleaseList](t, rec, http.StatusOK)
		var out []string
		for _, r := range list.Items {
			out = append(out, r.ProjectId.String()+" "+r.Release)
		}
		return out, list.NextCursor
	})
	slices.Sort(got)
	var want []string
	for _, id := range ids {
		want = append(want, id.String()+" 1.0.0", id.String()+" next")
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("releases = %q, want %q", got, want)
	}
}

// moves lists the stored moves of a task, oldest first, as "from>to by reason".
func (e *env) moves(id uuid.UUID) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT concat(COALESCE(from_release, '-'), '>', COALESCE(to_release, '-'),
		' ', CASE WHEN by_orchestrator THEN 'orchestrator' WHEN user_id IS NOT NULL THEN 'person' END,
		' ', COALESCE(reason, '-'))
		FROM task_release_moves WHERE task_id = $1 ORDER BY write_order`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func TestEveryMoveBetweenReleasesIsStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	token := e.orchestratorToken()
	task := decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": project.Id, "title": "planned", "state": "backlog", "target_release": "1.0.0"}), http.StatusCreated)
	if got := e.moves(task.Id); len(got) != 0 {
		t.Fatalf("a task created with a target has moves: %q", got)
	}

	e.target("next", task.Id)
	e.target("next", task.Id) // The same target again is no move.
	decode[gen.TargetReleaseResult](t, e.asToken(token, http.MethodPost, "/tasks/target-release", "Too large for it.",
		map[string]any{"task_ids": []uuid.UUID{task.Id}, "target_release": nil}), http.StatusOK)
	decode[gen.OrchestratorLogEntry](t, e.decide(e.newest().Id, "take-back", nil), http.StatusOK)

	want := []string{
		"1.0.0>next person -",
		"next>- orchestrator Too large for it.",
		"->next person -",
	}
	if diff := cmp.Diff(want, e.moves(task.Id)); diff != "" {
		t.Errorf("moves (-want +got):\n%s", diff)
	}
}

// movedOut returns the tasks a release lists as taken out of it.
func movedOut(r gen.ReleaseDetail) []uuid.UUID {
	out := []uuid.UUID{}
	for _, m := range r.MovedOut {
		out = append(out, m.Task.Id)
	}
	return out
}

func TestAReleaseListsWhatWasMovedOut(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	token := e.orchestratorToken()
	planned := func() uuid.UUID {
		id := e.task(project.Id, "backlog", "")
		e.exec("UPDATE tasks SET target_release = '1.0.0' WHERE id = $1", id)
		return id
	}
	out, back, canceled, contained, twice := planned(), planned(), planned(), planned(), planned()

	e.target("2.0.0", twice)
	e.target("", out, back, canceled, contained)
	e.target("1.0.0", back)
	e.exec("UPDATE tasks SET state = 'canceled' WHERE id = $1", canceled)
	e.exec("UPDATE tasks SET released_in = '1.0.0' WHERE id = $1", contained)
	// Back and out again, this time by the orchestrator: only this move counts.
	e.target("1.0.0", twice)
	decode[gen.TargetReleaseResult](t, e.asToken(token, http.MethodPost, "/tasks/target-release", "Not reviewed yet.",
		map[string]any{"task_ids": []uuid.UUID{twice}, "target_release": "1.1.0"}), http.StatusOK)

	got := e.release(project.Id, "1.0.0")
	if diff := cmp.Diff([]uuid.UUID{twice, out}, movedOut(got)); diff != "" {
		t.Fatalf("moved_out (-want +got):\n%s", diff)
	}
	newest, older := got.MovedOut[0], got.MovedOut[1]
	if !newest.MovedBy.ByOrchestrator || newest.MovedBy.User != nil || newest.Reason == nil || *newest.Reason != "Not reviewed yet." ||
		newest.Task.TargetRelease == nil || *newest.Task.TargetRelease != "1.1.0" {
		t.Errorf("the newest move = %+v", newest)
	}
	if older.MovedBy.ByOrchestrator || older.MovedBy.User == nil || older.Reason != nil || older.Task.TargetRelease != nil {
		t.Errorf("the move of a person = %+v", older)
	}
}

func TestAPublicationKeepsTheMovesWithTheirRelease(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	id := e.task(project.Id, "backlog", "")
	e.target("next", id)
	e.target("", id)
	if got := movedOut(e.release(project.Id, "next")); len(got) != 1 {
		t.Fatalf("moved out of next = %v", got)
	}

	if got := movedOut(e.publish(project.Id, "1.0.0", nil)); !cmp.Equal(got, []uuid.UUID{id}) {
		t.Errorf("moved out of the version = %v", got)
	}
	if got := movedOut(e.release(project.Id, "next")); len(got) != 0 {
		t.Errorf("moved out of next after the publication = %v", got)
	}
	if diff := cmp.Diff([]string{"->1.0.0 person -", "1.0.0>- person -"}, e.moves(id)); diff != "" {
		t.Errorf("moves (-want +got):\n%s", diff)
	}
}
