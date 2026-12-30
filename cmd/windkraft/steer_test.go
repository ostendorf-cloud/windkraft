// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

var (
	requestID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000aa")
	commentID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000bb")
)

// steer answers the calls of the steering commands. It reports whether it did.
func (f *fakeServer) steer(w http.ResponseWriter, r *http.Request, body []byte, reply func(int, any)) bool {
	page := func(n, total int) (start, end int, next *string) {
		if c := r.URL.Query().Get("cursor"); c != "" {
			start, _ = strconv.Atoi(c)
		}
		end = min(start+n, total)
		if end < total {
			s := strconv.Itoa(end)
			next = &s
		}
		return start, end, next
	}
	if r.Method == http.MethodGet && r.URL.Path == "/v1/inbox" {
		start, end, next := page(2, len(f.inbox))
		reply(http.StatusOK, gen.InboxList{Items: f.inbox[start:end], NextCursor: next, Total: len(f.inbox)})
		return true
	}
	if r.Method == http.MethodGet && r.URL.Path == "/v1/runners" {
		start, end, next := page(2, len(f.runners))
		reply(http.StatusOK, gen.RunnerList{Items: f.runners[start:end], NextCursor: next})
		return true
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/tasks/")
	if !ok {
		return false
	}
	idText, action, hasAction := strings.Cut(rest, "/")
	if !hasAction && r.Method != http.MethodPatch {
		return false
	}
	id, err := uuid.Parse(idText)
	if err != nil {
		return false
	}
	var found *gen.TaskSummary
	for i := range f.tasks {
		if f.tasks[i].Id == id {
			found = &f.tasks[i]
		}
	}
	if found == nil {
		writeProblem(w, http.StatusNotFound, gen.NotFound, "The resource does not exist")
		return true
	}
	switch {
	case r.Method == http.MethodPatch && !hasAction:
		var in gen.TaskUpdate
		_ = json.Unmarshal(body, &in)
		t := f.full(*found)
		if in.Title != nil {
			t.Title = *in.Title
		}
		if in.Description != nil {
			t.Description = *in.Description
		}
		if in.Priority != nil {
			t.Priority = *in.Priority
		}
		reply(http.StatusOK, t)
	case r.Method == http.MethodPost && (action == "defer" || action == "activate"):
		t := f.full(*found)
		t.State = gen.TaskStateBacklog
		if action == "activate" {
			t.State = gen.TaskStateActive
		}
		reply(http.StatusOK, t)
	case r.Method == http.MethodGet && action == "comments":
		start, end, next := page(2, len(f.comments))
		reply(http.StatusOK, gen.CommentList{Items: f.comments[start:end], NextCursor: next})
	case r.Method == http.MethodPost && action == "comments":
		var in gen.CommentCreate
		_ = json.Unmarshal(body, &in)
		reply(http.StatusCreated, gen.Comment{Id: commentID, TaskId: id, Body: in.Body, Kind: "comment", CreatedAt: created})
	case r.Method == http.MethodPost && (action == "respond" || action == "move" || action == "rebind" || action == "retry" || action == "cancel" || action == "pass-on" || action == "start-anyway" || action == "reopen" || action == "hold"):
		t := f.full(*found)
		switch action {
		case "cancel":
			t.State = gen.TaskStateCanceled
		case "retry", "move", "rebind", "start-anyway":
			t.State = gen.TaskStateActive
			step := "implement"
			t.StepKey = &step
		}
		reply(http.StatusOK, t)
	case r.Method == http.MethodDelete && action == "hold":
		reply(http.StatusOK, f.full(*found))
	default:
		return false
	}
	return true
}

func approval() gen.HumanRequest {
	instruction := "Approve the plan\x1b[31m or reject it."
	return gen.HumanRequest{Id: requestID, Kind: gen.Approval, Outcomes: []string{"approve", "reject"}, Instruction: &instruction}
}

func answersRequest() gen.HumanRequest {
	kind := gen.Single
	multiple := gen.Multiple
	opts := []gen.QuestionOption{{Label: "Cursor"}, {Label: "Offset", Description: new("Simple")}}
	recommended := []string{"Cursor"}
	reason := "Stable under inserts"
	return gen.HumanRequest{Id: requestID, Kind: gen.Answers, Outcomes: []string{"answered"}, Questions: &[]gen.Question{
		{Id: "q1", Title: "Pagination\x1b[2J", Body: "How to page?", Kind: &kind, Options: &opts, RecommendedOptions: &recommended, Recommended: &reason},
		{Id: "q2", Title: "Name", Body: "Free text"},
		{Id: "q3", Title: "Tags", Body: "Many", Kind: &multiple, Options: &opts},
	}}
}

func withRequest(f *fakeServer, req gen.HumanRequest) {
	f.edit = func(t *gen.Task) {
		t.PendingRequest = &req
		t.State = gen.TaskStateActive
		step := "plan_approval"
		status := gen.StepStatus("waiting")
		t.StepKey, t.StepStatus = &step, &status
		reason := gen.AttentionReason("agent_blocked")
		detail := "Blocked"
		t.AttentionReason, t.AttentionDetail = &reason, &detail
		t.Actions = []gen.TaskAction{gen.Respond, gen.Cancel}
	}
}

func lastRequestOf(t *testing.T, f *fakeServer) (method, path string) {
	t.Helper()
	r := f.last()
	return r.Method, r.URL.Path
}

func validJSON(t *testing.T, r result) {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("code = %d: %s", r.code, r.errOut)
	}
	var v any
	if err := json.Unmarshal([]byte(r.out), &v); err != nil {
		t.Errorf("stdout is no JSON: %q: %v", r.out, err)
	}
}

func TestTasksShowPendingRequest(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	withRequest(f, answersRequest())
	r := run(t, envFor(srv), "", "tasks", "show", "42")
	if r.code != 0 {
		t.Fatalf("code = %d: %s", r.code, r.errOut)
	}
	for _, want := range []string{
		"attention reason:  agent_blocked", "actions:", "respond, cancel", "step:", "plan_approval (waiting)",
		"Waiting for: answers", "request: " + requestID.String(), "outcomes: answered",
		"[q1] Pagination", "(single)", "* Cursor", "  Offset: Simple", "recommended: Stable under inserts",
		"[q2] Name (text)", "[q3] Tags (multiple)",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("output lacks %q:\n%s", want, r.out)
		}
	}
	if strings.ContainsAny(r.out, "\x1b") {
		t.Errorf("the output holds an escape sequence: %q", r.out)
	}

	withRequest(f, approval())
	r = run(t, envFor(srv), "", "tasks", "show", "42")
	if !strings.Contains(r.out, "Waiting for: approval") || !strings.Contains(r.out, "outcomes: approve, reject") || !strings.Contains(r.out, "Approve the plan") || strings.ContainsAny(r.out, "\x1b") {
		t.Errorf("output = %q", r.out)
	}
}

func TestTasksShowComments(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	for i := range 5 {
		f.comments = append(f.comments, gen.Comment{
			Id: uuid.New(), TaskId: task42, Kind: gen.CommentKind("comment"), Body: "comment " + strconv.Itoa(i) + "\x1b[31m",
			CreatedAt: created.Add(time.Duration(i) * time.Hour), User: &gen.User{GithubLogin: "octocat"},
		})
	}
	r := run(t, envFor(srv), "", "tasks", "show", "42", "--comments")
	if r.code != 0 {
		t.Fatalf("code = %d: %s", r.code, r.errOut)
	}
	last := -1
	for i := range 5 {
		at := strings.Index(r.out, "comment "+strconv.Itoa(i))
		if at < 0 || at < last {
			t.Fatalf("comment %d is missing or out of order:\n%s", i, r.out)
		}
		last = at
	}
	if !strings.Contains(r.out, "octocat") || strings.ContainsAny(r.out, "\x1b") {
		t.Errorf("output = %q", r.out)
	}

	r = run(t, envFor(srv), "", "tasks", "show", "42", "--comments", "-o", "json")
	var both struct {
		Task     gen.Task      `json:"task"`
		Comments []gen.Comment `json:"comments"`
	}
	if err := json.Unmarshal([]byte(r.out), &both); err != nil || both.Task.Number != 42 || len(both.Comments) != 5 {
		t.Errorf("json = %q, %v", r.out, err)
	}

	f.comments = nil
	r = run(t, envFor(srv), "", "tasks", "show", "42", "--comments", "-o", "json")
	if !strings.Contains(r.out, `"comments": []`) {
		t.Errorf("no comments = %q", r.out)
	}

	r = run(t, envFor(srv), "", "tasks", "show", "42", "-o", "json")
	var plain map[string]any
	if err := json.Unmarshal([]byte(r.out), &plain); err != nil || plain["number"] != float64(42) || plain["task"] != nil {
		t.Errorf("plain json = %q, %v", r.out, err)
	}
}

func decodeBody(t *testing.T, f *fakeServer) gen.HumanResponse {
	t.Helper()
	var got gen.HumanResponse
	if err := json.Unmarshal([]byte(f.lastBody()), &got); err != nil {
		t.Fatalf("body %q: %v", f.lastBody(), err)
	}
	return got
}

func TestTasksRespond(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	dir := t.TempDir()
	answersFile := filepath.Join(dir, "answers.json")
	raw := `[{"question_id":"q1","selected":["Cursor"]},{"question_id":"q2","answer":"x"}]`
	if err := os.WriteFile(answersFile, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("approve", func(t *testing.T) {
		withRequest(f, approval())
		r := run(t, envFor(srv), "", "tasks", "respond", "42", "--approve")
		if r.code != 0 || !strings.Contains(r.out, "Answered task #42: approve") || !strings.Contains(r.out, "state:") {
			t.Fatalf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
		}
		if m, p := lastRequestOf(t, f); m != http.MethodPost || p != "/v1/tasks/"+task42.String()+"/respond" {
			t.Errorf("request = %s %s", m, p)
		}
		got := decodeBody(t, f)
		if got.Outcome != "approve" || got.RequestId != requestID || got.Comment != nil || got.Answers != nil {
			t.Errorf("body = %+v", got)
		}
	})
	t.Run("reject with a comment from stdin", func(t *testing.T) {
		withRequest(f, approval())
		r := run(t, envFor(srv), "Too big\n", "tasks", "respond", "42", "--reject", "--comment-file", "-")
		if r.code != 0 {
			t.Fatalf("code = %d: %s", r.code, r.errOut)
		}
		got := decodeBody(t, f)
		if got.Outcome != "reject" || got.Comment == nil || *got.Comment != "Too big" {
			t.Errorf("body = %+v", got)
		}
	})
	t.Run("outcome and comment flag", func(t *testing.T) {
		withRequest(f, approval())
		r := run(t, envFor(srv), "", "tasks", "respond", "#42", "--outcome", "reject", "--comment", "no")
		got := decodeBody(t, f)
		if r.code != 0 || got.Outcome != "reject" || *got.Comment != "no" {
			t.Errorf("code = %d, body = %+v", r.code, got)
		}
	})
	t.Run("answers by flag, merged per question", func(t *testing.T) {
		withRequest(f, answersRequest())
		r := run(t, envFor(srv), "", "tasks", "respond", "42",
			"--answer", "q2=Alice=Bob", "--select", "q1=Cursor", "--answer", "q1=because", "--select", "q3=Cursor", "--select", "q3=Offset")
		if r.code != 0 {
			t.Fatalf("code = %d: %s", r.code, r.errOut)
		}
		got := decodeBody(t, f)
		want := []gen.Answer{
			{QuestionId: "q2", Answer: new("Alice=Bob")},
			{QuestionId: "q1", Answer: new("because"), Selected: &[]string{"Cursor"}},
			{QuestionId: "q3", Selected: &[]string{"Cursor", "Offset"}},
		}
		if got.Outcome != "answered" || got.Answers == nil || !reflect.DeepEqual(*got.Answers, want) {
			t.Errorf("body = %s", f.lastBody())
		}
	})
	t.Run("none selected, alone and with a note", func(t *testing.T) {
		withRequest(f, answersRequest())
		r := run(t, envFor(srv), "", "tasks", "respond", "42",
			"--select-none", "q3", "--select-none", "q1", "--answer", "q1=because")
		if r.code != 0 {
			t.Fatalf("code = %d: %s", r.code, r.errOut)
		}
		got := decodeBody(t, f)
		want := []gen.Answer{
			{QuestionId: "q1", Answer: new("because"), NoneSelected: new(true)},
			{QuestionId: "q3", NoneSelected: new(true)},
		}
		if got.Answers == nil || !reflect.DeepEqual(*got.Answers, want) {
			t.Errorf("body = %s", f.lastBody())
		}
	})
	t.Run("answers file", func(t *testing.T) {
		withRequest(f, answersRequest())
		r := run(t, envFor(srv), "", "tasks", "respond", "42", "--answers-file", answersFile, "--comment", "note")
		got := decodeBody(t, f)
		if r.code != 0 || got.Answers == nil || len(*got.Answers) != 2 || *got.Comment != "note" {
			t.Errorf("code = %d, err = %q, body = %s", r.code, r.errOut, f.lastBody())
		}
		r = run(t, envFor(srv), raw, "tasks", "respond", "42", "--answers-file", "-")
		if r.code != 0 || len(*decodeBody(t, f).Answers) != 2 {
			t.Errorf("stdin: code = %d, err = %q", r.code, r.errOut)
		}
	})
	t.Run("the request that was read", func(t *testing.T) {
		withRequest(f, approval())
		r := run(t, envFor(srv), "", "tasks", "respond", "42", "--approve", "--request", requestID.String())
		if r.code != 0 || decodeBody(t, f).RequestId != requestID {
			t.Errorf("code = %d, err = %q, body = %s", r.code, r.errOut, f.lastBody())
		}
	})
	t.Run("json", func(t *testing.T) {
		withRequest(f, approval())
		validJSON(t, run(t, envFor(srv), "", "tasks", "respond", "42", "--approve", "-o", "json"))
	})
}

func TestTasksRespondRefusals(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "a.json")
	if err := os.WriteFile(file, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	withRequest(f, approval())

	usage := []struct {
		name string
		args []string
		want string
	}{
		{"no outcome", []string{"42"}, "approve, reject"},
		{"request is no ID", []string{"42", "--approve", "--request", "abc"}, "not the ID of a request"},
		{"empty request", []string{"42", "--approve", "--request", ""}, "not the ID of a request"},
		{"approve and reject", []string{"42", "--approve", "--reject"}, "only one of"},
		{"outcome and approve", []string{"42", "--outcome", "approve", "--approve"}, "only one of"},
		{"outcome outside the list", []string{"42", "--outcome", "maybe"}, "approve, reject"},
		{"answer without =", []string{"42", "--approve", "--answer", "q1"}, "<question id>=<value>"},
		{"answer without an ID", []string{"42", "--approve", "--answer", "=x"}, "<question id>=<value>"},
		{"select without =", []string{"42", "--approve", "--select", "q1"}, "<question id>=<value>"},
		{"answers file with answer", []string{"42", "--approve", "--answers-file", file, "--answer", "q1=x"}, "not both"},
		{"answers file with select", []string{"42", "--approve", "--answers-file", file, "--select", "q1=x"}, "not both"},
		{"answers file with select none", []string{"42", "--approve", "--answers-file", file, "--select-none", "q1"}, "not both"},
		{"select none without an ID", []string{"42", "--approve", "--select-none", " "}, "needs a question ID"},
		{"two stdin flags", []string{"42", "--approve", "--comment-file", "-", "--answers-file", "-"}, "standard input"},
		{"comment and comment file", []string{"42", "--approve", "--comment", "a", "--comment-file", file}, "not both"},
		{"too long a comment", []string{"42", "--reject", "--comment", strings.Repeat("a", cli.MaxComment+1)}, "20000"},
		{"answers file is no array", []string{"42", "--approve", "--answers-file", bad}, "JSON array"},
	}
	for _, tt := range usage {
		t.Run(tt.name, func(t *testing.T) {
			r := run(t, envFor(srv), "", append([]string{"tasks", "respond"}, tt.args...)...)
			if r.code != exitUsage || !strings.Contains(r.errOut, tt.want) {
				t.Errorf("code = %d, stderr = %q; want 2 with %q", r.code, r.errOut, tt.want)
			}
		})
	}
	// The answers kind with more than one outcome needs one too.
	req := answersRequest()
	req.Outcomes = []string{"answered", "skipped"}
	withRequest(f, req)
	if r := run(t, envFor(srv), "", "tasks", "respond", "42"); r.code != exitUsage || !strings.Contains(r.errOut, "answered, skipped") {
		t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
	}

	t.Run("no pending request", func(t *testing.T) {
		f.edit = nil
		r := run(t, envFor(srv), "", "tasks", "respond", "42", "--approve")
		if r.code != exitFailed || !strings.Contains(r.errOut, "task #42 waits for no answer") {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
	})
	t.Run("another request than the one that was read", func(t *testing.T) {
		withRequest(f, approval())
		before := f.count()
		r := run(t, envFor(srv), "", "tasks", "respond", "42", "--approve", "--request", uuid.NewString())
		if r.code != exitFailed || !strings.Contains(r.errOut, "nothing was sent") || !strings.Contains(r.errOut, "run `windkraft tasks show` again") {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
		for _, c := range changesSince(f, before) {
			t.Errorf("sent %s", c)
		}
	})
	t.Run("conflict", func(t *testing.T) {
		withRequest(f, approval())
		f.answer = func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasSuffix(r.URL.Path, "/respond") {
				return false
			}
			writeProblem(w, http.StatusConflict, gen.Conflict, "The request changed")
			return true
		}
		defer func() { f.answer = nil }()
		r := run(t, envFor(srv), "", "tasks", "respond", "42", "--approve")
		if r.code != exitFailed || !strings.Contains(r.errOut, "409 conflict") || !strings.Contains(r.errOut, "run `windkraft tasks show` again") {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
	})
	t.Run("a refused answer names its question by the ID", func(t *testing.T) {
		withRequest(f, answersRequest())
		f.answer = func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasSuffix(r.URL.Path, "/respond") {
				return false
			}
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(gen.Problem{
				Type: "about:blank", Title: "The answers are not valid", Status: 400, Code: gen.ValidationFailed,
				Errors: &[]gen.FieldError{
					{Field: "answers[1].selected", Code: gen.InvalidFormat},
					{Field: "answers[7].selected", Code: gen.Required},
					{Field: "answers", Code: gen.Required},
				},
			})
			return true
		}
		defer func() { f.answer = nil }()
		r := run(t, envFor(srv), "", "tasks", "respond", "42", "--answer", "q1=x", "--select", "q3=Unknown")
		want := "answers[q3].selected: invalid_format; answers[7].selected: required; answers: required"
		if r.code != exitFailed || !strings.Contains(r.errOut, want) || strings.Contains(r.errOut, "answers[1]") {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
	})
	t.Run("validation of the content is the server's", func(t *testing.T) {
		withRequest(f, answersRequest())
		f.answer = func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasSuffix(r.URL.Path, "/respond") {
				return false
			}
			writeProblem(w, http.StatusBadRequest, gen.ValidationFailed, "The answers are not valid")
			return true
		}
		defer func() { f.answer = nil }()
		r := run(t, envFor(srv), "", "tasks", "respond", "42", "--answer", "q9=x")
		if r.code != exitFailed || !strings.Contains(r.errOut, "validation_failed") {
			t.Errorf("code = %d, stderr = %q", r.code, r.errOut)
		}
	})
}

func TestTasksComment(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	file := filepath.Join(t.TempDir(), "c.md")
	if err := os.WriteFile(file, []byte("from a file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	post := func(r result, want string) {
		t.Helper()
		if r.code != 0 {
			t.Fatalf("code = %d: %s", r.code, r.errOut)
		}
		var in gen.CommentCreate
		if err := json.Unmarshal([]byte(f.lastBody()), &in); err != nil || in.Body != want {
			t.Errorf("body = %q, %v; want %q", f.lastBody(), err, want)
		}
		if m, p := lastRequestOf(t, f); m != http.MethodPost || p != "/v1/tasks/"+task42.String()+"/comments" {
			t.Errorf("request = %s %s", m, p)
		}
	}
	r := run(t, envFor(srv), "", "tasks", "comment", "42", "--body", "  hi  ")
	post(r, "hi")
	if !strings.Contains(r.out, "Commented on task #42") || !strings.Contains(r.out, commentID.String()) {
		t.Errorf("out = %q", r.out)
	}
	post(run(t, envFor(srv), "", "tasks", "comment", "42", "--body-file", file), "from a file")
	post(run(t, envFor(srv), "from stdin\n", "tasks", "comment", "42", "--body-file", "-"), "from stdin")
	validJSON(t, run(t, envFor(srv), "", "tasks", "comment", "42", "--body", "x", "-o", "json"))

	for name, args := range map[string][]string{
		"empty":     {"--body", ""},
		"blank":     {"--body", "  \n"},
		"too long":  {"--body", strings.Repeat("a", cli.MaxComment+1)},
		"both":      {"--body", "a", "--body-file", file},
		"none":      {},
		"empty std": {"--body-file", "-"},
	} {
		r := run(t, envFor(srv), "", append([]string{"tasks", "comment", "42"}, args...)...)
		if r.code != exitUsage {
			t.Errorf("%s = %d: %s", name, r.code, r.errOut)
		}
	}
	if r := run(t, envFor(srv), "", "tasks", "comment", "42", "--body", strings.Repeat("ä", cli.MaxComment)); r.code != 0 {
		t.Errorf("the longest comment = %d: %s", r.code, r.errOut)
	}
}

func TestTasksMove(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	r := run(t, envFor(srv), "", "tasks", "move", "42", "--step", "implement")
	if r.code != 0 || !strings.Contains(r.out, "Moved task #42") || !strings.Contains(r.out, "step:  implement") {
		t.Fatalf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
	}
	if m, p := lastRequestOf(t, f); m != http.MethodPost || p != "/v1/tasks/"+task42.String()+"/move" {
		t.Errorf("request = %s %s", m, p)
	}
	var in gen.TaskMove
	if err := json.Unmarshal([]byte(f.lastBody()), &in); err != nil || in.StepKey != "implement" {
		t.Errorf("body = %q", f.lastBody())
	}
	validJSON(t, run(t, envFor(srv), "", "tasks", "move", "42", "--step", "implement", "-o", "json"))
	if r := run(t, envFor(srv), "", "tasks", "move", "42"); r.code != exitUsage || !strings.Contains(r.errOut, "--step is required") {
		t.Errorf("without --step = %d: %s", r.code, r.errOut)
	}
	expectInvalidState(t, f, srv, "move", "--step", "implement")
}

func runnerNamed(id, name string) gen.Runner {
	return gen.Runner{Id: uuid.MustParse(id), Name: name}
}

func TestTasksRebind(t *testing.T) {
	t.Parallel()
	const workstation = "0192f0a0-0000-7000-8000-0000000000c1"
	f, srv := newFake(t)
	f.runners = []gen.Runner{
		runnerNamed("0192f0a0-0000-7000-8000-0000000000c0", "laptop"),
		runnerNamed("0192f0a0-0000-7000-8000-0000000000c2", "twin"),
		runnerNamed(workstation, "workstation"),
		runnerNamed("0192f0a0-0000-7000-8000-0000000000c3", "twin"),
	}
	rebindPath := "/v1/tasks/" + task42.String() + "/rebind"

	// Without a runner the scheduler chooses: the body has no runner_id.
	r := run(t, envFor(srv), "", "tasks", "rebind", "42")
	if r.code != 0 || !strings.Contains(r.out, "Rebound task #42") || !strings.Contains(r.out, "state: active") {
		t.Fatalf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
	}
	if m, p := lastRequestOf(t, f); m != http.MethodPost || p != rebindPath {
		t.Errorf("request = %s %s", m, p)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(f.lastBody()), &raw); err != nil || len(raw) != 0 {
		t.Errorf("body = %q, want no runner_id", f.lastBody())
	}

	// A UUID passes through without a lookup.
	r = run(t, envFor(srv), "", "tasks", "rebind", "42", "--runner", workstation)
	if r.code != 0 {
		t.Fatalf("by ID: code = %d: %s", r.code, r.errOut)
	}
	if m, p := lastRequestOf(t, f); m != http.MethodPost || p != rebindPath || !strings.Contains(f.lastBody(), `"runner_id":"`+workstation+`"`) {
		t.Errorf("by ID: request = %s %s %q", m, p, f.lastBody())
	}

	// A name is resolved through GET /runners, across its pages.
	r = run(t, envFor(srv), "", "tasks", "rebind", "42", "--runner", "workstation")
	if r.code != 0 {
		t.Fatalf("by name: code = %d: %s", r.code, r.errOut)
	}
	if m, p := lastRequestOf(t, f); m != http.MethodPost || p != rebindPath || !strings.Contains(f.lastBody(), `"runner_id":"`+workstation+`"`) {
		t.Errorf("by name: request = %s %s %q", m, p, f.lastBody())
	}
	validJSON(t, run(t, envFor(srv), "", "tasks", "rebind", "42", "--runner", "workstation", "-o", "json"))

	// An unknown or an ambiguous name is an error, and nothing is rebound.
	for name, want := range map[string]string{"nope": `no runner named "nope"`, "twin": `2 runners are named "twin"`} {
		r = run(t, envFor(srv), "", "tasks", "rebind", "42", "--runner", name)
		if r.code != exitFailed || !strings.Contains(r.errOut, want) {
			t.Errorf("%s: code = %d, stderr = %q", name, r.code, r.errOut)
		}
		if m, p := lastRequestOf(t, f); m != http.MethodGet || p != "/v1/runners" {
			t.Errorf("%s: last request = %s %s, want the runner lookup", name, m, p)
		}
	}
	if r := run(t, envFor(srv), "", "tasks", "rebind", "42", "--runner", " "); r.code != exitUsage {
		t.Errorf("empty --runner = %d: %s", r.code, r.errOut)
	}
	expectInvalidState(t, f, srv, "rebind")
}

func expectInvalidState(t *testing.T, f *fakeServer, srv *httptest.Server, args ...string) {
	t.Helper()
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost {
			return false
		}
		writeProblem(w, http.StatusConflict, gen.InvalidState, "The task is not in this state")
		return true
	}
	defer func() { f.answer = nil }()
	r := run(t, envFor(srv), "", append([]string{"tasks"}, append(args[:1:1], append([]string{"42"}, args[1:]...)...)...)...)
	if r.code != exitFailed || !strings.Contains(r.errOut, "409 invalid_state") || !strings.Contains(r.errOut, "The task is not in this state") {
		t.Errorf("%v: code = %d, stderr = %q", args, r.code, r.errOut)
	}
}

func TestTasksPassOn(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	r := run(t, envFor(srv), "", "tasks", "pass-on", "42", "--reason", "Sign in.")
	if r.code != 0 || !strings.Contains(r.out, "Passed on task #42") {
		t.Fatalf("exit %d: %s %s", r.code, r.out, r.errOut)
	}
	if method, path := lastRequestOf(t, f); method != http.MethodPost || path != "/v1/tasks/"+task42.String()+"/pass-on" ||
		!strings.Contains(f.lastBody(), `"reason":"Sign in."`) {
		t.Errorf("request = %s %s %q", method, path, f.lastBody())
	}
	expectInvalidState(t, f, srv, "pass-on", "--reason", "Sign in.")
	// The old command is gone.
	if old := run(t, envFor(srv), "", "tasks", "escalate", "42"); old.code != exitUsage || !strings.Contains(old.errOut, "unknown command") {
		t.Errorf("old command: exit %d: %s", old.code, old.errOut)
	}
}

func TestTasksRetry(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	r := run(t, envFor(srv), "", "tasks", "retry", "42")
	if r.code != 0 || !strings.Contains(r.out, "Retried task #42") || !strings.Contains(r.out, "state: active") {
		t.Fatalf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
	}
	if m, p := lastRequestOf(t, f); m != http.MethodPost || p != "/v1/tasks/"+task42.String()+"/retry" || f.lastBody() != "" {
		t.Errorf("request = %s %s %q", m, p, f.lastBody())
	}
	validJSON(t, run(t, envFor(srv), "", "tasks", "retry", "42", "-o", "json"))
	expectInvalidState(t, f, srv, "retry")
}

func TestTasksCancel(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	r := run(t, envFor(srv), "", "tasks", "cancel", "42")
	if r.code != 0 || !strings.Contains(r.out, "Canceled task #42") || !strings.Contains(r.out, "state: canceled") {
		t.Fatalf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
	}
	if m, p := lastRequestOf(t, f); m != http.MethodPost || p != "/v1/tasks/"+task42.String()+"/cancel" {
		t.Errorf("request = %s %s", m, p)
	}
	if r := run(t, envFor(srv), "", "tasks", "cancel", "42", "--reason", "not-wanted"); r.code != 0 {
		t.Fatal(r.errOut)
	}
	if body := f.bodies[len(f.bodies)-1]; !strings.Contains(body, `"reason":"not_wanted"`) {
		t.Errorf("the reason is not sent: %s", body)
	}
	validJSON(t, run(t, envFor(srv), "", "tasks", "cancel", "42", "-o", "json"))
	expectInvalidState(t, f, srv, "cancel")
}

func inboxItem(n int, project string, projectID uuid.UUID, reason gen.InboxReason, kind *gen.HumanKind) gen.InboxItem {
	s := summary(n, uuid.MustParse("0192f0a0-0000-7000-8000-"+strings.Repeat("0", 6)+pad(n)), "Wait "+strconv.Itoa(n))
	s.ProjectId = projectID
	if reason == gen.InboxReasonNeedsAttention {
		a := gen.AttentionReason("run_failed")
		s.AttentionReason = &a
	}
	return gen.InboxItem{Id: s.Id, Kind: gen.InboxKindTask, Task: &s, ProjectName: &project, Reason: reason, HumanKind: kind, WaitingSince: created.Add(time.Duration(n) * time.Minute)}
}

func TestInvalidAttentionAudience(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"list", "--attention", "bad"},
		{"list", "--attention", "person", "--state", "active"},
		{"pass-on", "42", "--reason", "  "},
	} {
		if r := run(t, nil, "", append([]string{"tasks"}, args...)...); r.code != exitUsage {
			t.Fatalf("%v: exit %d: %s", args, r.code, r.errOut)
		}
	}
}

func TestTasksListAttention(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	approvalKind := gen.Approval
	f.inbox = []gen.InboxItem{
		inboxItem(7, "shop-api", shopID, gen.InboxReasonHumanStep, &approvalKind),
		inboxItem(8, "Blog", blogID, gen.InboxReasonNeedsAttention, nil),
		inboxItem(9, "shop-api", shopID, gen.InboxReasonHumanStep, &approvalKind),
		inboxItem(10, "Blog\x1b[2J", blogID, gen.InboxReasonNeedsAttention, nil),
		inboxItem(11, "shop-api", shopID, gen.InboxReasonHumanStep, &approvalKind),
	}
	r := run(t, envFor(srv), "", "tasks", "list", "--attention")
	if r.code != 0 {
		t.Fatalf("code = %d: %s", r.code, r.errOut)
	}
	for _, p := range f.requests {
		if strings.HasPrefix(p.URL.Path, "/v1/tasks") {
			t.Errorf("the command called %s", p.URL.Path)
		}
	}
	for _, want := range []string{"NUMBER", "PROJECT", "REASON", "WAITING", "human_step/approval", "needs_attention/run_failed", "#11", "Wait 7", created.Add(7 * time.Minute).Format(time.RFC3339)} {
		if !strings.Contains(r.out, want) {
			t.Errorf("output lacks %q:\n%s", want, r.out)
		}
	}
	if strings.ContainsAny(r.out, "\x1b") {
		t.Errorf("escape in %q", r.out)
	}

	r = run(t, envFor(srv), "", "tasks", "list", "--attention", "--project", "Blog")
	if strings.Contains(r.out, "Wait 7") || !strings.Contains(r.out, "Wait 8") || !strings.Contains(r.out, "Wait 10") {
		t.Errorf("project filter: %q", r.out)
	}
	r = run(t, envFor(srv), "", "tasks", "list", "--attention", "--project", "shop-api", "--limit", "2", "-o", "json")
	var items []gen.InboxItem
	if err := json.Unmarshal([]byte(r.out), &items); err != nil || len(items) != 2 || items[1].Task.Number != 9 {
		t.Errorf("limit after the filter: %q, %v", r.out, err)
	}
	if r := run(t, envFor(srv), "", "tasks", "list", "--attention", "--state", "active"); r.code != exitUsage {
		t.Errorf("with --state = %d: %s", r.code, r.errOut)
	}
	for _, audience := range []string{"person", "orchestrator", "all"} {
		r = run(t, envFor(srv), "", "tasks", "list", "--attention", audience)
		if r.code != 0 || f.requests[len(f.requests)-1].URL.Query().Get("audience") != audience {
			t.Fatalf("list %s: %s", audience, r.errOut)
		}
	}
	f.inbox = nil
	r = run(t, envFor(srv), "", "tasks", "list", "--attention", "-o", "json")
	if strings.TrimSpace(r.out) != "[]" {
		t.Errorf("empty json = %q", r.out)
	}
}

// changesSince returns the requests since n that change something.
func changesSince(f *fakeServer, n int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for i := n; i < len(f.requests); i++ {
		if r := f.requests[i]; r.Method != http.MethodGet {
			out = append(out, r.Method+" "+r.URL.Path+" "+f.bodies[i])
		}
	}
	return out
}

func (f *fakeServer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func TestTasksUpdate(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	path := "/v1/tasks/" + task42.String()

	t.Run("branch only", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "update", "42", "--branch", "fix/save")
		if r.code != 0 || f.lastBody() != `{"branch":"fix/save"}` {
			t.Fatalf("update: %s %s", r.errOut, f.lastBody())
		}
	})
	t.Run("priority only", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "update", "42", "--priority", "low")
		if r.code != 0 || !strings.Contains(r.out, "Updated task #42") || !strings.Contains(r.out, "state: new") {
			t.Fatalf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
		}
		if m, p := lastRequestOf(t, f); m != http.MethodPatch || p != path || f.lastBody() != `{"priority":"low"}` {
			t.Errorf("request = %s %s %q", m, p, f.lastBody())
		}
	})
	t.Run("title and description from stdin", func(t *testing.T) {
		r := run(t, envFor(srv), "New plan\n", "tasks", "update", "42", "--branch", "fix/save", "--title", " X ", "--description-file", "-")
		if r.code != 0 {
			t.Fatalf("code = %d, err = %q", r.code, r.errOut)
		}
		var in gen.TaskUpdate
		if err := json.Unmarshal([]byte(f.lastBody()), &in); err != nil || in.Branch == nil || *in.Branch != "fix/save" || in.Title == nil || *in.Title != "X" || in.Description == nil || *in.Description != "New plan" || in.Priority != nil {
			t.Errorf("body = %q", f.lastBody())
		}
	})
	t.Run("empty description clears it", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "update", "42", "--description", "")
		if r.code != 0 || f.lastBody() != `{"description":""}` {
			t.Errorf("code = %d, body = %q, err = %q", r.code, f.lastBody(), r.errOut)
		}
	})
	t.Run("several tasks print an array", func(t *testing.T) {
		before := f.count()
		r := run(t, envFor(srv), "", "tasks", "update", "11", "12", "15", "--priority", "low", "-o", "json")
		var got []gen.Task
		if err := json.Unmarshal([]byte(r.out), &got); r.code != 0 || err != nil || len(got) != 3 {
			t.Fatalf("code = %d, out = %q, err = %v", r.code, r.out, err)
		}
		if n := len(changesSince(f, before)); n != 3 {
			t.Errorf("PATCH calls = %d, want 3", n)
		}
	})
	t.Run("one task prints the object", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "update", "42", "--priority", "high", "-o", "json")
		var got gen.Task
		if err := json.Unmarshal([]byte(r.out), &got); r.code != 0 || err != nil || got.Number != 42 {
			t.Errorf("code = %d, out = %q, err = %v", r.code, r.out, err)
		}
	})
	t.Run("one failure does not stop the others", func(t *testing.T) {
		before := f.count()
		r := run(t, envFor(srv), "", "tasks", "update", "11", "999", "15", "--priority", "low")
		if r.code != exitFailed || !strings.Contains(r.errOut, "error: task 999:") || !strings.Contains(r.errOut, "1 of 3 tasks failed") {
			t.Errorf("code = %d, err = %q", r.code, r.errOut)
		}
		if !strings.Contains(r.out, "Updated task #11") || !strings.Contains(r.out, "Updated task #15") {
			t.Errorf("out = %q", r.out)
		}
		if n := len(changesSince(f, before)); n != 2 {
			t.Errorf("PATCH calls = %d, want 2", n)
		}
	})
	t.Run("the server refuses one", func(t *testing.T) {
		f.answer = func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "000012") {
				writeProblem(w, http.StatusConflict, gen.InvalidState, "The task is finished")
				return true
			}
			return false
		}
		defer func() { f.answer = nil }()
		r := run(t, envFor(srv), "", "tasks", "update", "11", "12", "15", "--priority", "low", "-o", "json")
		var got []gen.Task
		if err := json.Unmarshal([]byte(r.out), &got); r.code != exitFailed || err != nil || len(got) != 2 || !strings.Contains(r.errOut, "error: task 12:") {
			t.Errorf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
		}
	})
	t.Run("all fail prints an empty array", func(t *testing.T) {
		r := run(t, envFor(srv), "", "tasks", "update", "998", "999", "--priority", "low", "-o", "json")
		if r.code != exitFailed || strings.TrimSpace(r.out) != "[]" {
			t.Errorf("code = %d, out = %q", r.code, r.out)
		}
	})
}

func TestTasksUpdateRefusals(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"no flag", []string{"42"}, "give --priority, --title, --branch, --description, --description-file, --blocked-by or --remove-blocked-by"},
		{"title with two refs", []string{"11", "12", "--title", "x"}, "one task at a time"},
		{"description with two refs", []string{"11", "12", "--description", "x"}, "one task at a time"},
		{"description file with two refs", []string{"11", "12", "--description-file", "-"}, "one task at a time"},
		{"both descriptions", []string{"42", "--description", "a", "--description-file", "-"}, "not both"},
		{"empty description file", []string{"42", "--description-file", ""}, "--description-file is empty"},
		{"empty branch", []string{"42", "--branch", ""}, "--branch needs"},
		{"multiple branches", []string{"11", "12", "--branch", "fix/save"}, "one task at a time"},
		{"empty title", []string{"42", "--title", "  "}, "--title is empty"},
		{"bad priority", []string{"42", "--priority", "bogus"}, "use urgent, high, normal or low"},
		{"description too long", []string{"42", "--description", strings.Repeat("a", cli.MaxDescription+1)}, "more than 100000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := f.count()
			r := run(t, envFor(srv), "", append([]string{"tasks", "update"}, tt.args...)...)
			if r.code != exitUsage || !strings.Contains(r.errOut, tt.wantErr) {
				t.Errorf("code = %d, stderr = %q; want %d with %q", r.code, r.errOut, exitUsage, tt.wantErr)
			}
			if n := f.count() - before; n != 0 {
				t.Errorf("calls to the server = %d, want none", n)
			}
		})
	}
}

func TestTasksParkAndStart(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	for _, tt := range []struct{ cmd, verb, state, action string }{
		{"park", "Parked", "backlog", "defer"},
		{"start", "Started", "active", "activate"},
	} {
		t.Run(tt.cmd, func(t *testing.T) {
			r := run(t, envFor(srv), "", "tasks", tt.cmd, "42")
			if r.code != 0 || !strings.Contains(r.out, tt.verb+" task #42") || !strings.Contains(r.out, "state: "+tt.state) {
				t.Fatalf("code = %d, out = %q, err = %q", r.code, r.out, r.errOut)
			}
			if m, p := lastRequestOf(t, f); m != http.MethodPost || p != "/v1/tasks/"+task42.String()+"/"+tt.action || f.lastBody() != "" {
				t.Errorf("request = %s %s %q", m, p, f.lastBody())
			}
			validJSON(t, run(t, envFor(srv), "", "tasks", tt.cmd, "42", "-o", "json"))
			expectInvalidState(t, f, srv, tt.cmd)

			before := f.count()
			r = run(t, envFor(srv), "", "tasks", tt.cmd, "11", "12")
			if n := len(changesSince(f, before)); r.code != 0 || n != 2 {
				t.Errorf("code = %d, calls = %d, err = %q", r.code, n, r.errOut)
			}
			if r := run(t, envFor(srv), "", "tasks", tt.cmd); r.code == 0 || !strings.Contains(r.errOut, "requires at least 1 arg") {
				t.Errorf("without a ref: code = %d", r.code)
			}
		})
	}
}
