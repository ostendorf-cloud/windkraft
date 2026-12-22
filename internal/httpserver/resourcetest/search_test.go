// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/page"
)

func (e *env) described(project uuid.UUID, title, description string) gen.Task {
	e.t.Helper()
	return decode[gen.Task](e.t, e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": project, "title": title, "description": description}), http.StatusCreated)
}

// search returns a page of GET /tasks for q. More is added to the query as it is.
func (e *env) search(q, more string) gen.TaskList {
	e.t.Helper()
	return decode[gen.TaskList](e.t, e.do(http.MethodGet, "/tasks?q="+url.QueryEscape(q)+more, nil), http.StatusOK)
}

func titles(items []gen.TaskSummary) []string {
	out := []string{}
	for _, t := range items {
		out = append(out, t.Title)
	}
	return out
}

func expectTitles(t *testing.T, name string, got []gen.TaskSummary, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if !slices.Equal(titles(got), want) {
		t.Errorf("%s: titles = %q, want %q", name, titles(got), want)
	}
}

func TestSearchTasksText(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	e.described(project.Id, "Lantern in the title", "nothing")
	e.described(project.Id, "In the description", "a lantern")
	e.described(project.Id, "Both lantern", "a harbor")
	e.described(project.Id, "ÜBERSICHT der Läufe", "")
	e.described(project.Id, "percent", "100% done")
	e.described(project.Id, "underscore", "a_b")
	e.described(project.Id, "backslash", `c\d`)
	e.described(project.Id, "plain", "100 and axb and cd")

	for _, tt := range []struct {
		q    string
		want []string
	}{
		// All words in the title come first, then the rest, newest first.
		{"lantern", []string{"Both lantern", "Lantern in the title", "In the description"}},
		{"LANTERN", []string{"Both lantern", "Lantern in the title", "In the description"}},
		{"ante", []string{"Both lantern", "Lantern in the title", "In the description"}},
		{"harbor lantern", []string{"Both lantern"}},
		{"lantern zebra", nil},
		{"übersicht läufe", []string{"ÜBERSICHT der Läufe"}},
		{"0%", []string{"percent"}},
		{"_", []string{"underscore"}},
		{`\`, []string{"backslash"}},
	} {
		expectTitles(t, tt.q, e.search(tt.q, "").Items, tt.want...)
	}

	// A blank text is no search.
	all := e.search("  ", "")
	if len(all.Items) != 8 || all.HiddenMatches != nil {
		t.Errorf("blank search = %d tasks, hidden %v", len(all.Items), all.HiddenMatches)
	}
	if plain := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks", nil), http.StatusOK); plain.HiddenMatches != nil {
		t.Error("a list without q has hidden_matches")
	}
}

func TestSearchTasksNumberAndOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	wanted := e.described(project.Id, "wanted", "")
	number := strconv.Itoa(wanted.Number)
	e.described(project.Id, "title names "+number, "")
	e.described(project.Id, "older text", "see #"+number)
	e.described(project.Id, "newer text", "see "+number)

	for _, q := range []string{number, "#" + number} {
		expectTitles(t, q, e.search(q, "").Items, "wanted", "title names "+number, "newer text", "older text")
	}
	// The pages cross the three groups without a gap or a repeat.
	var seen []string
	cursor := ""
	for range 10 {
		list := e.search(number, "&limit=1"+cursor)
		seen = append(seen, titles(list.Items)...)
		if (list.HiddenMatches != nil) != (cursor == "") {
			t.Errorf("hidden_matches = %v after cursor %q", list.HiddenMatches, cursor)
		}
		if list.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *list.NextCursor
	}
	if want := []string{"wanted", "title names " + number, "newer text", "older text"}; !slices.Equal(seen, want) {
		t.Errorf("paged = %q, want %q", seen, want)
	}
}

func TestSearchTasksFilters(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, project := e.taskFlow()
	other := e.project("other", w.Id)
	e.described(project.Id, "kite new", "")
	active := e.described(project.Id, "kite active", "")
	e.apply(active.Id, engine.Command{Kind: engine.CmdStart})
	gone := e.described(project.Id, "kite canceled", "")
	e.do(http.MethodPost, "/tasks/"+gone.Id.String()+"/cancel", nil)
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": project.Id, "title": "kite planned", "priority": "urgent", "target_release": "0.9.0"}), http.StatusCreated)
	e.described(other.Id, "kite elsewhere", "")

	// Without a state filter, canceled tasks are found too.
	if list := e.search("kite", ""); len(list.Items) != 5 || list.HiddenMatches == nil || *list.HiddenMatches != 0 {
		t.Errorf("no filter = %q, hidden %v", titles(list.Items), list.HiddenMatches)
	}
	for _, tt := range []struct {
		filter string
		want   []string
	}{
		{"&project_id=" + other.Id.String(), []string{"kite elsewhere"}},
		{"&state=canceled", []string{"kite canceled"}},
		{"&state=new,active", []string{"kite elsewhere", "kite planned", "kite active", "kite new"}},
		// The tasks without a step status count as hidden too.
		{"&step_status=waiting", []string{"kite active"}},
		// The tasks without a step count as hidden too.
		{"&step_key=research", []string{"kite active"}},
		{"&priority=urgent", []string{"kite planned"}},
		{"&release=0.9.0", []string{"kite planned"}},
		{"&initiative_id=" + uuid.NewString(), nil},
	} {
		list := e.search("kite", tt.filter)
		expectTitles(t, tt.filter, list.Items, tt.want...)
		if list.HiddenMatches == nil || *list.HiddenMatches != 5-len(tt.want) {
			t.Errorf("%s: hidden = %v, want %d", tt.filter, list.HiddenMatches, 5-len(tt.want))
		}
	}
}

func TestSearchTasksFollowsChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	task := e.described(project.Id, "walrus", "penguin")
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"title": "otter"}), http.StatusOK)
	expectTitles(t, "old title", e.search("walrus", "").Items)
	expectTitles(t, "new title", e.search("otter penguin", "").Items, "otter")
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"description": "seal"}), http.StatusOK)
	expectTitles(t, "old description", e.search("penguin", "").Items)
	expectTitles(t, "new description", e.search("seal", "").Items, "otter")
}

func TestSearchTasksRefusesInput(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	e.described(project.Id, "moose one", "")
	e.described(project.Id, "moose two", "")

	for _, path := range []string{"/tasks", "/projects/" + project.Id.String() + "/board"} {
		for _, q := range []string{"a%00b", "a%ffb", strings.Repeat("x", 201)} {
			expectProblem(t, e.do(http.MethodGet, path+"?q="+q, nil), http.StatusBadRequest, gen.ValidationFailed)
		}
	}
	// The cursor of the list without a search has no group, and 3 is none.
	plain := decode[gen.TaskList](t, e.do(http.MethodGet, "/tasks?limit=1", nil), http.StatusOK)
	three := page.Encode(page.Cursor{ID: uuid.New(), Name: "3"})
	for _, cursor := range []string{*plain.NextCursor, three, "bad"} {
		p := expectProblem(t, e.do(http.MethodGet, "/tasks?q=moose&cursor="+cursor, nil), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "cursor", gen.InvalidFormat)
	}
}

func TestSearchBoard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w, project := e.taskFlow()
	other := e.project("other", w.Id)
	for i := range 52 {
		e.described(project.Id, fmt.Sprintf("text %02d", i), "gecko")
	}
	// Priority comes first within a group, the group before the priority.
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": project.Id, "title": "gecko low", "priority": "low", "target_release": "0.9.0"}), http.StatusCreated)
	decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": project.Id, "title": "gecko high", "priority": "high"}), http.StatusCreated)
	active := e.described(project.Id, "gecko active", "")
	e.apply(active.Id, engine.Command{Kind: engine.CmdStart})
	e.described(project.Id, "unrelated", "")
	e.described(other.Id, "gecko elsewhere", "")

	board := func(query string) (map[string]gen.BoardColumn, *int) {
		b := decode[gen.Board](t, e.do(http.MethodGet, "/projects/"+project.Id.String()+"/board"+query, nil), http.StatusOK)
		cols := map[string]gen.BoardColumn{}
		for _, c := range b.Columns {
			cols[c.Key] = c
		}
		return cols, b.HiddenMatches
	}

	cols, hidden := board("?q=gecko")
	fresh := cols["new"]
	if fresh.Count != 54 || len(fresh.Tasks) != 50 || cols["research"].Count != 1 || cols["done"].Count != 0 {
		t.Fatalf("new = %d (%d tasks), research = %d", fresh.Count, len(fresh.Tasks), cols["research"].Count)
	}
	if got := titles(fresh.Tasks[:3]); !slices.Equal(got, []string{"gecko high", "gecko low", "text 00"}) {
		t.Errorf("order = %q", got)
	}
	expectTitles(t, "research", cols["research"].Tasks, "gecko active")
	if hidden == nil || *hidden != 1 {
		t.Errorf("hidden = %v, want the task of the other project", hidden)
	}

	cols, hidden = board("?q=gecko&release=0.9.0")
	expectTitles(t, "release", cols["new"].Tasks, "gecko low")
	if hidden == nil || *hidden != 55 {
		t.Errorf("hidden of the release = %v, want 55", hidden)
	}
	if _, hidden := board(""); hidden != nil {
		t.Errorf("a board without q has hidden_matches = %d", *hidden)
	}
}

// A fixed column holds tasks of several steps: the order of the search is that
// of the whole column, not of each step.
func TestSearchBoardOrdersAFixedColumnAcrossSteps(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	cancel := func(task gen.Task) {
		decode[gen.Task](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/cancel", nil), http.StatusOK)
	}
	// Canceled while new: no step. Canceled in Research: a step, which the
	// database would sort first.
	wanted := decode[gen.Task](t, e.do(http.MethodPost, "/tasks",
		map[string]any{"project_id": project.Id, "title": "heron", "priority": "urgent"}), http.StatusCreated)
	cancel(wanted)
	number := strconv.Itoa(wanted.Number)
	later := decode[gen.Task](t, e.do(http.MethodPost, "/tasks", map[string]any{
		"project_id": project.Id, "title": "other", "description": "a heron, see #" + number, "priority": "low",
	}), http.StatusCreated)
	e.apply(later.Id, engine.Command{Kind: engine.CmdStart})
	cancel(later)
	if got := e.getTask(later.Id); stepOf(got) != "research" || stepOf(e.getTask(wanted.Id)) != "" {
		t.Fatalf("steps = %q and %q, want research and none", stepOf(got), stepOf(e.getTask(wanted.Id)))
	}

	for _, q := range []string{"#" + number, "heron"} {
		board := decode[gen.Board](t, e.do(http.MethodGet,
			"/projects/"+project.Id.String()+"/board?q="+url.QueryEscape(q), nil), http.StatusOK)
		for _, c := range board.Columns {
			if c.Key == "canceled" {
				expectTitles(t, q, c.Tasks, "heron", "other")
			}
		}
	}
}
