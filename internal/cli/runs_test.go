// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestPlainText(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ in, want string }{
		"colors":         {"\x1b[1;31mred\x1b[0m plain", "red plain"},
		"cursor moves":   {"a\x1b[2K\x1b[1Gb\x1b[?25l\x1b[10;20Hc", "abc"},
		"title bel":      {"\x1b]0;my title\x07text", "text"},
		"title st":       {"\x1b]2;my title\x1b\\text", "text"},
		"hyperlink":      {"\x1b]8;;https://example.com\x07link\x1b]8;;\x07", "link"},
		"charset":        {"\x1b(Bplain\x1b=\x1b>", "plain"},
		"dcs":            {"\x1bPq#0;2;0;0;0\x1b\\after", "after"},
		"controls":       {"a\x00b\x07c\x7fd\x0be\x0ff", "abcdef"},
		"tab and lines":  {"a\tb\r\nc\nd", "a\tb\nc\nd"},
		"carriage":       {"progress 10%\rprogress 50%\rprogress 100%\n", "progress 100%\n"},
		"carriage short": {"abcdef\rxy\n", "xycdef\n"},
		"backspace":      {"abc\b\bX\n", "aXc\n"},
		"c1":             {"a\u0085b\u009bc", "abc"},
		"invalid utf8":   {"a\xffb\xc3", "ab"},
		"unicode":        {"grün ✓", "grün ✓"},
		"cut escape":     {"text\x1b[3", "text"},
		"lone escape":    {"text\x1b", "text"},
	} {
		if got := PlainText([]byte(tc.in)); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestPlainPrefixLeavesACutSequenceUnread(t *testing.T) {
	t.Parallel()
	in := []byte("ab\x1b[3")
	if text, n := PlainPrefix(in); text != "ab" || n != 2 {
		t.Errorf("escape: %q, %d", text, n)
	}
	in = []byte("ab\xc3")
	if text, n := PlainPrefix(in); text != "ab" || n != 2 {
		t.Errorf("rune: %q, %d", text, n)
	}
	in = []byte("ab\x1b[0mcd")
	if text, n := PlainPrefix(in); text != "abcd" || n != len(in) {
		t.Errorf("whole: %q, %d", text, n)
	}
}

func TestTailLines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"a\nb\nc\n", 2, "b\nc\n"},
		{"a\nb\nc", 2, "b\nc"},
		{"a\nb\nc\n", 3, "a\nb\nc\n"},
		{"a\nb\nc\n", 10, "a\nb\nc\n"},
		{"a\nb\nc\n", 0, "a\nb\nc\n"},
		{"a\n\n\nb\n", 2, "\nb\n"},
		{"", 5, ""},
	} {
		if got := TailLines(tc.in, tc.n); got != tc.want {
			t.Errorf("TailLines(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestListSessionsQueryAndPaging(t *testing.T) {
	task, runner, project := id(1), id(2), id(3)
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
		items := []gen.Session{{Id: id(10)}, {Id: id(11)}, {Id: id(12)}}
		page := gen.SessionList{Items: items[start:min(start+2, len(items))]}
		if start+2 < len(items) {
			next := strconv.Itoa(start + 2)
			page.NextCursor = &next
		}
		_ = json.NewEncoder(w).Encode(page)
	})
	got, err := c.ListSessions(t.Context(), SessionFilter{TaskID: &task, RunnerID: &runner, ProjectID: &project, Running: true}, 3)
	if err != nil || len(got) != 3 {
		t.Fatalf("ListSessions = %d, %v", len(got), err)
	}
	for _, want := range []string{"task_id=" + task.String(), "runner_id=" + runner.String(), "project_id=" + project.String(), "running=true"} {
		if !strings.Contains(seen()[0], want) {
			t.Errorf("query %q lacks %q", seen()[0], want)
		}
	}
	if len(seen()) != 2 || !strings.Contains(seen()[1], "cursor=2") {
		t.Errorf("calls = %v", seen())
	}
	if got, err := c.ListSessions(t.Context(), SessionFilter{}, 1); err != nil || len(got) != 1 {
		t.Errorf("limit 1 = %d, %v", len(got), err)
	}
}

func TestFindRunWalksThePages(t *testing.T) {
	want := id(30)
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "" {
			next := "p2"
			_ = json.NewEncoder(w).Encode(gen.SessionList{Items: []gen.Session{{Id: id(10), Runs: []gen.Run{{Id: id(20)}}}}, NextCursor: &next})
			return
		}
		_ = json.NewEncoder(w).Encode(gen.SessionList{Items: []gen.Session{{Id: id(11), Runs: []gen.Run{{Id: id(21)}, {Id: want}}}}})
	})
	s, run, err := c.FindRun(t.Context(), want)
	if err != nil || s.Id != id(11) || run.Id != want || len(seen()) != 2 {
		t.Fatalf("FindRun = %v %v %v, calls %v", s.Id, run.Id, err, seen())
	}
	if _, _, err := c.FindRun(t.Context(), id(99)); err == nil || !strings.Contains(err.Error(), "no run with the ID") {
		t.Errorf("a missing run: %v", err)
	}
}

func TestParseRunID(t *testing.T) {
	t.Parallel()
	if _, err := ParseRunID(" " + id(1).String() + " "); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "42", "#42", "not-a-uuid"} {
		if _, err := ParseRunID(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestGetRunRecordingReadsBytesAndTheSize(t *testing.T) {
	raw := []byte("a\x1b[0m\xff\x00b")
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Recording-Size", strconv.Itoa(len(raw)))
		_, _ = w.Write(raw[off:])
	})
	got, size, err := c.GetRunRecording(t.Context(), id(5), 0)
	if err != nil || string(got) != string(raw) || size != int64(len(raw)) {
		t.Fatalf("GetRunRecording = %q, %d, %v", got, size, err)
	}
	got, size, err = c.GetRunRecording(t.Context(), id(5), 2)
	if err != nil || string(got) != string(raw[2:]) || size != int64(len(raw)) {
		t.Fatalf("with offset = %q, %d, %v", got, size, err)
	}
	if !strings.HasPrefix(seen()[0], "/v1/runs/"+id(5).String()+"/recording?") || !strings.Contains(seen()[1], "offset=2") {
		t.Errorf("calls = %v", seen())
	}
}

func TestStopRunAndProblem(t *testing.T) {
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/runs/"+id(6).String()+"/stop" && r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(gen.Run{Id: id(6), State: gen.RunStateStopped})
			return
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(gen.Problem{Title: "The run ended", Status: 409, Code: gen.Conflict})
	})
	run, err := c.StopRun(t.Context(), id(6))
	if err != nil || run.State != gen.RunStateStopped || len(seen()) != 1 {
		t.Fatalf("StopRun = %+v, %v", run, err)
	}
	var p *ProblemError
	if _, err := c.StopRun(t.Context(), uuid.New()); err == nil || !strings.Contains(err.Error(), "The run ended") {
		t.Errorf("a problem: %v %v", err, p)
	}
}

func TestAcknowledgeCalls(t *testing.T) {
	var method, path string
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.AcknowledgeTask(t.Context(), id(1)); err != nil || method != http.MethodPost || path != "/v1/tasks/"+id(1).String()+"/acknowledge" {
		t.Errorf("AcknowledgeTask = %v, %s %s", err, method, path)
	}
	if err := c.AcknowledgeAllInboxDone(t.Context()); err != nil || method != http.MethodPost || path != "/v1/inbox/done/acknowledge" {
		t.Errorf("AcknowledgeAllInboxDone = %v, %s %s", err, method, path)
	}
}

func TestAcknowledgeReturnsTheProblemText(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: "Nothing to repeat", Status: 409, Code: gen.Conflict})
	})
	if err := c.AcknowledgeTask(t.Context(), id(1)); err == nil || !strings.Contains(err.Error(), "Nothing to repeat") {
		t.Errorf("AcknowledgeTask error = %v", err)
	}
	if err := c.AcknowledgeAllInboxDone(t.Context()); err == nil || !strings.Contains(err.Error(), "Nothing to repeat") {
		t.Errorf("AcknowledgeAllInboxDone error = %v", err)
	}
}

func TestFindWalksPastPage100(t *testing.T) {
	t.Parallel()
	const last = 101
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		page := 1
		if s := r.URL.Query().Get("cursor"); s != "" {
			page, _ = strconv.Atoi(s)
		}
		var next *string
		if page < last {
			s := strconv.Itoa(page + 1)
			next = &s
		}
		switch r.URL.Path {
		case "/v1/sessions":
			run := gen.Run{Id: id(1)}
			if page == last {
				run.Id = id(2)
			}
			_ = json.NewEncoder(w).Encode(gen.SessionList{Items: []gen.Session{{Runs: []gen.Run{run}}}, NextCursor: next})
		case "/v1/tasks":
			_ = json.NewEncoder(w).Encode(gen.TaskList{Items: []gen.TaskSummary{{Id: id(3), Number: 1000 - page}}, NextCursor: next})
		default:
			_ = json.NewEncoder(w).Encode(gen.Task{Id: id(3), Number: 1000 - last})
		}
	})
	if _, run, err := c.FindRun(t.Context(), id(2)); err != nil || run.Id != id(2) {
		t.Errorf("FindRun = %v, %v", run.Id, err)
	}
	if task, err := c.FindTask(t.Context(), strconv.Itoa(1000-last)); err != nil || task.Number != 1000-last {
		t.Errorf("FindTask = %d, %v", task.Number, err)
	}
}

func TestFindStopsAtARepeatedCursor(t *testing.T) {
	t.Parallel()
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		next := "same"
		if r.URL.Path == "/v1/sessions" {
			_ = json.NewEncoder(w).Encode(gen.SessionList{Items: []gen.Session{{}}, NextCursor: &next})
			return
		}
		_ = json.NewEncoder(w).Encode(gen.TaskList{Items: []gen.TaskSummary{{Number: 1}}, NextCursor: &next})
	})
	if _, _, err := c.FindRun(t.Context(), id(2)); err == nil || !strings.Contains(err.Error(), "same page twice") {
		t.Errorf("FindRun: %v", err)
	}
	if _, err := c.FindTask(t.Context(), "2"); err == nil || !strings.Contains(err.Error(), "same page twice") {
		t.Errorf("FindTask: %v", err)
	}
	if len(seen()) != 4 {
		t.Errorf("calls = %d, want 4", len(seen()))
	}
}
