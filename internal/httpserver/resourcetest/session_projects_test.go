// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// sessions reads the list of sessions with a query and follows the pages of two.
func (e *turnEnv) sessions(query string) []gen.Session {
	e.t.Helper()
	var all []gen.Session
	seen := map[uuid.UUID]bool{}
	cursor := ""
	for range 50 {
		list := decode[gen.SessionList](e.t, e.do(http.MethodGet, "/sessions?limit=2"+query+cursor, nil), http.StatusOK)
		for _, s := range list.Items {
			if seen[s.Id] {
				e.t.Fatalf("session %s is on two pages of %q", s.Id, query)
			}
			seen[s.Id] = true
			all = append(all, s)
		}
		if list.NextCursor == nil {
			return all
		}
		cursor = "&cursor=" + *list.NextCursor
	}
	e.t.Fatal("pagination does not end")
	return nil
}

// projectsOfSessions checks the projects of each session, in the list and alone.
func (e *turnEnv) projectsOfSessions(of func(gen.Session) bool, want ...string) []uuid.UUID {
	e.t.Helper()
	var found []uuid.UUID
	for _, s := range e.sessions("") {
		if !of(s) {
			continue
		}
		found = append(found, s.Id)
		one := decode[gen.Session](e.t, e.do(http.MethodGet, "/sessions/"+s.Id.String(), nil), http.StatusOK)
		for _, got := range []gen.Session{s, one} {
			names := []string{}
			for _, p := range got.Projects {
				names = append(names, p.Name)
			}
			if got.Projects == nil || !slices.Equal(names, append([]string{}, want...)) {
				e.t.Errorf("projects of session %s = %v, want %v", s.Id, got.Projects, want)
			}
		}
	}
	if len(found) == 0 {
		e.t.Fatal("no such session")
	}
	return found
}

// wantSessions checks which sessions the filter of a project finds.
func (e *turnEnv) wantSessions(project uuid.UUID, want ...[]uuid.UUID) {
	e.t.Helper()
	var got []uuid.UUID
	for _, s := range e.sessions("&project_id=" + project.String()) {
		got = append(got, s.Id)
	}
	all := slices.Concat(want...)
	less := func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) }
	slices.SortFunc(got, less)
	slices.SortFunc(all, less)
	if !slices.Equal(got, all) {
		e.t.Errorf("sessions of project %s = %v, want %v", project, got, all)
	}
}

func TestSessionsNameTheirProjectsAndFilterByThem(t *testing.T) {
	t.Parallel()
	e := newTurnEnv(t, true)
	// The name sorts before "shop", and the project is made after it.
	app := e.schedEnv.project("app", e.project.WorkflowId)
	other := e.schedEnv.project("other", e.project.WorkflowId)
	concept := func(projects ...uuid.UUID) string {
		ids := make([]string, len(projects))
		for i, id := range projects {
			ids[i] = fmt.Sprintf("%q", id)
		}
		return fmt.Sprintf(`{"outcome":"concept","comment":"c","working_state":"w",
			"concept":{"concept":"Invoices.","acceptance_criteria":["One."],"out_of_scope":[],"cost_frame":{"text":"Small."},"project_ids":[%s]}}`, strings.Join(ids, ","))
	}

	task := e.taskOfPriority(e.project.Id, "A task", "normal")
	e.tick()
	ofTask := func(s gen.Session) bool { return s.TaskId != nil && *s.TaskId == task.Id }
	taskSessions := e.projectsOfSessions(ofTask, "shop")

	// A turn has no project before the first concept.
	chat := e.create("Invoices")
	ofChat := func(s gen.Session) bool { return s.InitiativeId != nil && *s.InitiativeId == chat.Id }
	first := e.next(chat.Id)
	e.projectsOfSessions(ofChat)
	e.wantSessions(e.project.Id, taskSessions)

	// Every turn has all projects of the current version.
	e.finishRun(first.RunID, concept(e.project.Id, app.Id))
	chatSessions := e.projectsOfSessions(ofChat, "app", "shop")
	e.wantSessions(app.Id, chatSessions)
	e.wantSessions(e.project.Id, taskSessions, chatSessions)

	// A newer version drops one.
	decode[gen.Initiative](t, e.post(chat.Id, "request-changes", map[string]any{"version": 1, "comment": "Less."}), http.StatusOK)
	second := e.next(chat.Id)
	e.finishRun(second.RunID, concept(app.Id))
	chatSessions = e.projectsOfSessions(ofChat, "app")
	e.wantSessions(app.Id, chatSessions)
	e.wantSessions(e.project.Id, taskSessions)

	// A sorting has no project while it runs, then that of its task.
	toTask := e.send("Fix the typo")
	sortRun := e.nextSort(toTask.Id)
	ofSort := func(m gen.Message) func(gen.Session) bool {
		return func(s gen.Session) bool { return s.MessageId != nil && *s.MessageId == m.Id }
	}
	e.projectsOfSessions(ofSort(toTask))
	e.finishRun(sortRun.RunID, e.taskResult("Fix the typo"))
	sorted := e.projectsOfSessions(ofSort(toTask), "shop")

	failed := e.send("Something odd")
	// The task of the sorted message starts in the same tick.
	e.tick()
	e.finishRun(e.runOfMessage(failed.Id), `{"outcome":"continue","comment":"c","initiative_number":99999,"text":"More"}`)
	e.projectsOfSessions(ofSort(failed))

	// A sorting that continued a chat has the projects of the chat.
	toChat := e.send("Also show the cost")
	sortRun = e.nextSort(toChat.Id)
	e.finishRun(sortRun.RunID, fmt.Sprintf(`{"outcome":"continue","comment":"c","initiative_number":%d,"text":"Also show the cost"}`, chat.Number))
	continued := e.projectsOfSessions(ofSort(toChat), "app")

	e.wantSessions(app.Id, chatSessions, continued)
	shop := e.sessions("&project_id=" + e.project.Id.String())
	if len(shop) != 3 {
		t.Errorf("sessions of shop = %d, want the two tasks and the sorting", len(shop))
	}
	if !slices.ContainsFunc(shop, func(s gen.Session) bool { return s.Id == sorted[0] }) {
		t.Error("the filter does not find the sorting that created a task")
	}
	// Together with running: only the sessions of the two tasks still run.
	running := e.sessions("&running=true&project_id=" + e.project.Id.String())
	if len(running) != 2 || slices.ContainsFunc(running, func(s gen.Session) bool { return s.TaskId == nil }) {
		t.Errorf("running sessions of shop = %+v", running)
	}
	e.wantSessions(other.Id)
	e.wantSessions(uuid.New())
}

// runOfMessage is the run that sorts a message.
func (e *turnEnv) runOfMessage(id uuid.UUID) uuid.UUID {
	e.t.Helper()
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	for _, start := range e.hub.starts {
		if start.MessageID == id {
			return start.RunID
		}
	}
	e.t.Fatalf("no run sorts message %s", id)
	return uuid.Nil
}
