// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

type testPage struct {
	cursor, limit string
	body          any
}

func pagedClient(t *testing.T, path string, pages ...testPage) *Client {
	t.Helper()
	var count atomic.Int32
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := int(count.Add(1))
		if n > len(pages) || r.URL.Path != path || r.Method != http.MethodGet {
			t.Errorf("unexpected request %d: %s", n, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		p := pages[n-1]
		q := r.URL.Query()
		if q.Get("cursor") != p.cursor || q.Has("cursor") != (p.cursor != "") || q.Get("limit") != p.limit {
			t.Errorf("page %d: %s", n, r.URL)
		}
		if path == "/v1/incoming" && q.Get("state") != "waiting" {
			t.Errorf("missing state: %s", r.URL)
		}
		if problem, ok := p.body.(gen.Problem); ok {
			w.WriteHeader(problem.Status)
		}
		_ = json.NewEncoder(w).Encode(p.body)
	})
	return c
}

func TestIncomingCountsItemsAcrossEmptyPage(t *testing.T) {
	t.Parallel()
	a, b, next := "a +/&", "b", "later"
	c := pagedClient(t, "/v1/incoming",
		testPage{"", "2", gen.IncomingItemList{Items: []gen.IncomingItem{{Id: id(1)}}, NextCursor: &a}},
		testPage{a, "1", gen.IncomingItemList{NextCursor: &b}},
		testPage{b, "1", gen.IncomingItemList{Items: []gen.IncomingItem{{Id: id(2)}}, NextCursor: &next, WaitingCount: 8}})
	got, err := c.ListIncomingItems(t.Context(), "waiting", 2)
	if err != nil || len(got.Items) != 2 || got.Items[0].Id != id(1) || got.Items[1].Id != id(2) || got.WaitingCount != 8 || got.NextCursor == nil || *got.NextCursor != next {
		t.Fatalf("incoming = %+v, %v", got, err)
	}
}

func TestEmptyLastPageMetadata(t *testing.T) {
	t.Parallel()
	next, end := "next", ""
	c := pagedClient(t, "/v1/sources", testPage{"", "200", gen.SourceList{Items: []gen.Source{{}}, NextCursor: &next}}, testPage{next, "200", gen.SourceList{NextCursor: &end, AvailableKinds: []gen.SourceKind{"github"}}})
	sources, err := c.ListSources(t.Context())
	if err != nil || len(sources.Items) != 1 || len(sources.AvailableKinds) != 1 || sources.AvailableKinds[0] != "github" {
		t.Fatalf("sources = %+v, %v", sources, err)
	}
	c = pagedClient(t, "/v1/inbox/done", testPage{"", "2", gen.InboxDoneList{NextCursor: &next}}, testPage{next, "2", gen.InboxDoneList{Total: 4, Items: []gen.InboxDoneItem{{}}}})
	items, total, err := c.ListInboxDone(t.Context(), 2)
	if err != nil || len(items) != 1 || total != 4 {
		t.Fatalf("done = %+v, total %d, %v", items, total, err)
	}
}

func TestWorkflowPageErrors(t *testing.T) {
	t.Parallel()
	a, b := "a", "b"
	first := testPage{"", "200", gen.WorkflowList{Items: []gen.Workflow{{}}, NextCursor: &a}}
	t.Run("cycle", func(t *testing.T) {
		c := pagedClient(t, "/v1/workflows", first, testPage{a, "200", gen.WorkflowList{NextCursor: &b}}, testPage{b, "200", gen.WorkflowList{NextCursor: &a}})
		if got, err := c.ListWorkflows(t.Context()); !errors.Is(err, errSamePage) || got != nil {
			t.Fatalf("list = %+v, %v", got, err)
		}
	})
	t.Run("later refusal", func(t *testing.T) {
		c := pagedClient(t, "/v1/workflows", first, testPage{a, "200", gen.Problem{Status: 403, Code: gen.Forbidden}})
		var problem *ProblemError
		if got, err := c.ListWorkflows(t.Context()); !errors.As(err, &problem) || problem.Code != gen.Forbidden || got != nil {
			t.Fatalf("list = %+v, %v", got, err)
		}
	})
}

func TestFindRunStopsAtMatchAfterEmptyPage(t *testing.T) {
	t.Parallel()
	next := "more"
	c := pagedClient(t, "/v1/sessions", testPage{"", "200", gen.SessionList{NextCursor: &next}}, testPage{next, "200", gen.SessionList{Items: []gen.Session{{Id: id(2), Runs: []gen.Run{{Id: id(3)}}}}, NextCursor: &next}})
	s, r, err := c.FindRun(t.Context(), id(3))
	if err != nil || s.Id != id(2) || r.Id != id(3) {
		t.Fatalf("session %s, run %s, %v", s.Id, r.Id, err)
	}
}

func TestFindTaskStopsAtMatchAfterEmptyPage(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		next := "more"
		q := r.URL.Query()
		switch n := calls.Add(1); {
		case n == 1 && r.URL.Path == "/v1/tasks" && q.Get("q") == "12" && !q.Has("cursor"):
			_ = json.NewEncoder(w).Encode(gen.TaskList{NextCursor: &next})
		case n == 2 && r.URL.Path == "/v1/tasks" && q.Get("q") == "12" && q.Get("cursor") == next:
			_ = json.NewEncoder(w).Encode(gen.TaskList{Items: []gen.TaskSummary{{Id: id(1), Number: 12}}, NextCursor: &next})
		case n == 3 && r.URL.Path == "/v1/tasks/"+id(1).String():
			_ = json.NewEncoder(w).Encode(gen.Task{Id: id(1), Number: 12})
		default:
			t.Errorf("unexpected request %d: %s", n, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	task, err := c.FindTask(t.Context(), "#12")
	if err != nil || task.Id != id(1) {
		t.Fatalf("task %s, %v", task.Id, err)
	}
}

func TestZeroLimits(t *testing.T) {
	t.Parallel()
	c := pagedClient(t, "/v1/inbox")
	if got, err := c.ListInbox(t.Context(), 0, "person"); err != nil || got != nil {
		t.Fatalf("inbox = %+v, %v", got, err)
	}
	c = pagedClient(t, "/v1/incoming", testPage{"", "0", gen.IncomingItemList{WaitingCount: 3}})
	if got, err := c.ListIncomingItems(t.Context(), "waiting", 0); err != nil || got.WaitingCount != 3 {
		t.Fatalf("incoming = %+v, %v", got, err)
	}
}
