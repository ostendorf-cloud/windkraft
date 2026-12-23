// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

var initiative7 = uuid.MustParse("0192f0a0-0000-7000-8000-000000000107")

func initiativeID(n int) uuid.UUID {
	if n == 7 {
		return initiative7
	}
	return uuid.MustParse("0192f0a0-0000-7000-8000-000000000" + strconv.Itoa(100+n))
}

func initiativeSummary(n int, state gen.InitiativeState) gen.InitiativeSummary {
	return gen.InitiativeSummary{Id: initiativeID(n), Number: n, Title: "Initiative " + strconv.Itoa(n), State: state, StateChangedAt: created, CreatedAt: created, UpdatedAt: created}
}

// fullInitiative is initiative 7 with two rounds: an answered one and an open one, and a concept.
func fullInitiative() gen.Initiative {
	version := 2
	kind := gen.Single
	opts := []gen.QuestionOption{{Label: "Cursor"}, {Label: "Offset"}}
	answered := created
	return gen.Initiative{
		Id: initiative7, Number: 7, Title: "Initiative 7", Idea: "Page the lists\x1b[2J", State: gen.InitiativeStateConceptReady,
		CurrentVersion: &version, CreatedAt: created, UpdatedAt: created, StateChangedAt: created,
		Concept: &gen.ConceptVersion{Version: 2, Concept: "Use cursors", AcceptanceCriteria: []string{"A list pages"}, OutOfScope: []string{"Export"}, CostFrame: gen.CostFrame{Text: "Small"}},
		Rounds: []gen.Round{
			{Number: 1, CreatedAt: created, AnsweredAt: &answered, Questions: []gen.InitiativeQuestion{{Id: "q1", Title: "Old", Body: "Old question", Answer: new("Old answer")}}},
			{Number: 2, CreatedAt: created, Questions: []gen.InitiativeQuestion{
				{Id: "q1", Title: "Paging", Body: "Which?", Kind: &kind, Options: &opts},
				{Id: "q2", Title: "Name", Body: "Free text"},
			}},
		},
	}
}

// initiativeFake answers the calls of the initiative commands on top of the fake server.
func initiativeFake(t *testing.T, summaries int) (*fakeServer, *httptest.Server) {
	t.Helper()
	f, srv := newFake(t)
	f.inbox = nil
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/initiatives":
			// Paged by 2, newest first: the cursor is the index to start at.
			start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
			var all []gen.InitiativeSummary
			for n := summaries; n >= 1; n-- {
				all = append(all, initiativeSummary(n, gen.InitiativeStateAsking))
			}
			end := min(start+2, len(all))
			page := gen.InitiativeList{Items: all[start:end]}
			if end < len(all) {
				next := strconv.Itoa(end)
				page.NextCursor = &next
			}
			reply(http.StatusOK, page)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/initiatives":
			var in gen.CreateInitiative
			_ = json.NewDecoder(strings.NewReader(f.lastBody())).Decode(&in)
			i := fullInitiative()
			i.Title, i.Idea, i.Rounds, i.Concept, i.CurrentVersion, i.State = in.Title, in.Idea, []gen.Round{}, nil, nil, gen.InitiativeStateAsking
			reply(http.StatusCreated, i)
		case strings.HasPrefix(r.URL.Path, "/v1/initiatives/"+initiative7.String()):
			reply(http.StatusOK, fullInitiative())
		case strings.HasPrefix(r.URL.Path, "/v1/initiatives/"):
			writeProblem(w, http.StatusNotFound, gen.NotFound, "The resource does not exist")
		default:
			return false
		}
		return true
	}
	return f, srv
}

func TestInitiativesList(t *testing.T) {
	f, srv := initiativeFake(t, 5)
	r := run(t, envFor(srv), "", "initiatives", "list", "--state", "asking,concept_ready", "--limit", "3")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if !strings.Contains(r.out, "#5") || !strings.Contains(r.out, "#3") || strings.Contains(r.out, "#2 ") {
		t.Errorf("want the three newest initiatives, got:\n%s", r.out)
	}
	req := f.requests[len(f.requests)-1]
	if got := req.URL.Query()["state"]; len(got) != 2 || got[0] != "asking" || got[1] != "concept_ready" {
		t.Errorf("state query = %v, want asking and concept_ready as repeated parameters", got)
	}
	if r := run(t, envFor(srv), "", "initiatives", "list", "--state", "nonsense"); r.code != exitUsage {
		t.Errorf("an unknown state exits %d, want %d", r.code, exitUsage)
	}
	var list []gen.InitiativeSummary
	if r := run(t, envFor(srv), "", "initiatives", "list", "-o", "json"); r.code != 0 || json.Unmarshal([]byte(r.out), &list) != nil || len(list) != 5 {
		t.Errorf("json list: exit %d, %d items, err %q", r.code, len(list), r.errOut)
	}
}

func TestInitiativesShow(t *testing.T) {
	_, srv := initiativeFake(t, 9)
	for _, ref := range []string{"7", "#7", initiative7.String()} {
		r := run(t, envFor(srv), "", "initiatives", "show", ref)
		if r.code != 0 {
			t.Fatalf("show %s: exit %d: %s", ref, r.code, r.errOut)
		}
		for _, want := range []string{"#7  Initiative 7", "Page the lists", "Use cursors", "A list pages", "Out of scope", "Export", "Round 2, questions, open", "[q1] Paging"} {
			if !strings.Contains(r.out, want) {
				t.Errorf("show %s misses %q:\n%s", ref, want, r.out)
			}
		}
		if strings.Contains(r.out, "Old question") || strings.Contains(r.out, "\x1b") {
			t.Errorf("show %s prints an old round or a control character:\n%q", ref, r.out)
		}
	}
	if r := run(t, envFor(srv), "", "initiatives", "show", "7", "--rounds"); !strings.Contains(r.out, "Old question") || !strings.Contains(r.out, "Round 1, questions, answered") {
		t.Errorf("--rounds misses the first round:\n%s", r.out)
	}
	var in gen.Initiative
	if r := run(t, envFor(srv), "", "initiatives", "show", "7", "-o", "json"); json.Unmarshal([]byte(r.out), &in) != nil || len(in.Rounds) != 1 || in.Rounds[0].Number != 2 {
		t.Errorf("json without --rounds keeps one round, got %d: %s", len(in.Rounds), r.out)
	}
	if r := run(t, envFor(srv), "", "initiatives", "show", "42"); r.code != exitFailed || !strings.Contains(r.errOut, "no initiative with the number 42") {
		t.Errorf("an unknown number: exit %d, %q", r.code, r.errOut)
	}
	if r := run(t, envFor(srv), "", "initiatives", "show", "x"); r.code != exitFailed {
		t.Errorf("a bad ref exits %d", r.code)
	}
}

func TestInitiativesCreate(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	r := run(t, envFor(srv), "", "initiatives", "create", "--title", " Webhooks ", "--idea", "Tell others")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if req := f.last(); req.Method != http.MethodPost || req.URL.Path != "/v1/initiatives" {
		t.Errorf("request %s %s", req.Method, req.URL.Path)
	}
	var body gen.CreateInitiative
	_ = json.Unmarshal([]byte(f.lastBody()), &body)
	if body.Title != "Webhooks" || body.Idea != "Tell others" {
		t.Errorf("body = %+v", body)
	}
	if !strings.Contains(r.out, "Created initiative #7") {
		t.Errorf("output %q", r.out)
	}
	r = run(t, envFor(srv), "An idea\nof two lines\n", "initiatives", "create", "--title", "T", "--idea-file", "-")
	_ = json.Unmarshal([]byte(f.lastBody()), &body)
	if r.code != 0 || body.Idea != "An idea\nof two lines" {
		t.Errorf("idea from the standard input: exit %d, idea %q", r.code, body.Idea)
	}
}

func TestInitiativesCreateRefusals(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	cases := map[string][]string{
		"no title":         {"--idea", "x"},
		"no idea":          {"--title", "T"},
		"both idea flags":  {"--title", "T", "--idea", "x", "--idea-file", "-"},
		"empty idea":       {"--title", "T", "--idea", "  "},
		"long title":       {"--title", strings.Repeat("a", maxTitle+1), "--idea", "x"},
		"missing the file": {"--title", "T", "--idea-file", "/nonexistent/idea"},
	}
	for name, args := range cases {
		before := len(f.requests)
		r := run(t, envFor(srv), "", append([]string{"initiatives", "create"}, args...)...)
		if r.code == 0 {
			t.Errorf("%s: exit 0", name)
		}
		if len(f.requests) != before {
			t.Errorf("%s: the command called the server", name)
		}
	}
}

func TestInitiativesSaveRound(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	round := `{"questions":[{"id":"q1","title":"Paging","body":"Which?"}]}`
	r := run(t, envFor(srv), round, "initiatives", "save-round", "7", "--file", "-")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if req := f.last(); req.Method != http.MethodPost || req.URL.Path != "/v1/initiatives/"+initiative7.String()+"/rounds" {
		t.Errorf("request %s %s", req.Method, req.URL.Path)
	}
	var body gen.SaveRound
	_ = json.Unmarshal([]byte(f.lastBody()), &body)
	if body.Questions == nil || len(*body.Questions) != 1 || body.Concept != nil {
		t.Errorf("body = %s", f.lastBody())
	}
	for name, in := range map[string]string{"both": `{"questions":[],"concept":{}}`, "neither": `{}`, "no JSON": `nope`} {
		if r := run(t, envFor(srv), in, "initiatives", "save-round", "7", "--file", "-"); r.code == 0 {
			t.Errorf("%s: exit 0", name)
		}
	}
	if r := run(t, envFor(srv), "", "initiatives", "save-round", "7"); r.code != exitUsage {
		t.Errorf("no --file exits %d", r.code)
	}
}

func TestInitiativesAnswer(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	r := run(t, envFor(srv), "", "initiatives", "answer", "7", "--round", "2", "--select", "q1=Cursor", "--decide", "q2", "--decide-all-open")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if req := f.last(); req.Method != http.MethodPost || req.URL.Path != "/v1/initiatives/"+initiative7.String()+"/answers" {
		t.Errorf("request %s %s", req.Method, req.URL.Path)
	}
	var body gen.AnswerRound
	_ = json.Unmarshal([]byte(f.lastBody()), &body)
	if body.Round != 2 || len(body.Answers) != 2 || body.DecideAllOpen == nil || !*body.DecideAllOpen {
		t.Fatalf("body = %s", f.lastBody())
	}
	if a := body.Answers[0]; a.QuestionId != "q1" || a.Selected == nil || (*a.Selected)[0] != "Cursor" {
		t.Errorf("first answer = %+v", a)
	}
	if a := body.Answers[1]; a.QuestionId != "q2" || a.DecideYourself == nil || !*a.DecideYourself {
		t.Errorf("second answer = %+v", a)
	}
}

func TestInitiativesAnswerDecideAllOpenAloneSendsAnEmptyArray(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	r := run(t, envFor(srv), "", "initiatives", "answer", "7", "--round", "2", "--decide-all-open")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if body := f.lastBody(); !strings.Contains(body, `"answers":[]`) || !strings.Contains(body, `"decide_all_open":true`) {
		t.Errorf("body = %s, want an empty answers array", body)
	}
}

func TestInitiativesAnswerRefusals(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	cases := map[string][]string{
		"no round":          {"--answer", "q1=x"},
		"nothing to send":   {"--round", "2"},
		"unknown question":  {"--round", "2", "--answer", "q9=x"},
		"unknown decide":    {"--round", "2", "--decide", "q9"},
		"answer and decide": {"--round", "2", "--answer", "q2=x", "--decide", "q2"},
		"bad pair":          {"--round", "2", "--answer", "q2"},
	}
	for name, args := range cases {
		r := run(t, envFor(srv), "", append([]string{"initiatives", "answer", "7"}, args...)...)
		if r.code != exitUsage {
			t.Errorf("%s: exit %d, want %d (%s)", name, r.code, exitUsage, r.errOut)
		}
		for _, req := range f.requests {
			if req.Method == http.MethodPost {
				t.Errorf("%s: the command posted", name)
			}
		}
	}
	if r := run(t, envFor(srv), "", "initiatives", "answer", "7", "--round", "5", "--answer", "q1=x"); r.code != exitFailed || !strings.Contains(r.errOut, "no round 5") {
		t.Errorf("an unknown round: exit %d, %q", r.code, r.errOut)
	}
}

func TestInitiativesRequestChangesSendsTheLatestVersion(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	r := run(t, envFor(srv), "Leave out the export\n", "initiatives", "request-changes", "7", "--comment-file", "-")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if req := f.last(); req.Method != http.MethodPost || req.URL.Path != "/v1/initiatives/"+initiative7.String()+"/request-changes" {
		t.Errorf("request %s %s", req.Method, req.URL.Path)
	}
	var body gen.RequestChanges
	_ = json.Unmarshal([]byte(f.lastBody()), &body)
	if body.Version != 2 || body.Comment != "Leave out the export" {
		t.Errorf("body = %+v, want version 2", body)
	}
	for name, args := range map[string][]string{"no comment": {}, "both": {"--comment", "x", "--comment-file", "-"}, "empty": {"--comment", " "}} {
		if r := run(t, envFor(srv), "", append([]string{"initiatives", "request-changes", "7"}, args...)...); r.code != exitUsage {
			t.Errorf("%s: exit %d, want %d", name, r.code, exitUsage)
		}
	}
}

func TestInitiativesCancel(t *testing.T) {
	f, srv := initiativeFake(t, 9)
	r := run(t, envFor(srv), "", "initiatives", "cancel", "#7")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if req := f.last(); req.Method != http.MethodPost || req.URL.Path != "/v1/initiatives/"+initiative7.String()+"/cancel" {
		t.Errorf("request %s %s", req.Method, req.URL.Path)
	}
	var in gen.Initiative
	if r := run(t, envFor(srv), "", "initiatives", "cancel", "7", "-o", "json"); json.Unmarshal([]byte(r.out), &in) != nil || in.Number != 7 {
		t.Errorf("json output: %q", r.out)
	}
}

func TestStatus(t *testing.T) {
	f, srv := initiativeFake(t, 3)
	human := gen.HumanKind("approval")
	reason := gen.AttentionReason("agent_blocked")
	f.inbox = []gen.InboxItem{
		{Task: new(summary(42, task42, "Plan the thing")), ProjectName: new("shop-api"), Reason: gen.InboxReasonHumanStep, HumanKind: &human, WaitingSince: created},
		{Task: func() *gen.TaskSummary {
			s := summary(41, uuid.New(), "Stuck\x1b[2J")
			s.AttentionReason = &reason
			return &s
		}(), ProjectName: new("Blog"), Reason: gen.InboxReasonNeedsAttention, WaitingSince: created},
	}
	waitingForSlot := 3
	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/inbox/done" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(gen.InboxDoneList{Total: 6, Items: []gen.InboxDoneItem{{Task: summary(40, uuid.New(), "Done one"), ProjectName: "shop-api", DoneAt: created}}})
			return true
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/scheduler" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(gen.Scheduler{RunningTasks: 24, Waiting: waitingForSlot})
			return true
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/run-blockers" {
			w.Header().Set("Content-Type", "application/json")
			account, runner, version := "claude-a", "build\x1b[2J", "0.5.0"
			apiAccount, bare, laptop, agentType := "codex-api", "bare", "laptop", gen.Codex
			_ = json.NewEncoder(w).Encode(gen.RunBlockerList{Items: []gen.RunBlocker{
				{Kind: gen.RunBlockerKindBillingUnknown, Account: &account},
				{Kind: gen.RunBlockerKindApiWithoutBudget, Account: &apiAccount},
				{Kind: gen.RunBlockerKindCapacityWithoutAccount, RunnerName: &bare, AgentType: &agentType},
				{Kind: gen.RunBlockerKindRunnerNotReady, RunnerName: &laptop, NotReady: &gen.RunnerNotReady{Cause: gen.Disk, Reason: "no space left"}},
				{Kind: gen.RunBlockerKindRunnerOutdated, RunnerName: &runner, Version: &version},
			}})
			return true
		}
		return prev(w, r)
	}
	r := run(t, envFor(srv), "", "status")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if !strings.HasPrefix(r.out, "Runs are blocked: 5\n") {
		t.Errorf("status does not list what blocks runs first:\n%s", r.out)
	}
	// Each line names the place of the fix: budgets are set in Settings, not in Providers.
	for _, want := range []string{
		"  Account claude-a has unknown billing. Set its billing in Providers.\n",
		"  Account codex-api is billed by API and has no budget. Set a daily or monthly budget in Settings.\n",
		"  Runner bare has no account for codex. Put an account on it in Providers.\n",
		"  Runner laptop is not ready: " + cli.NotReadyAdvice(gen.Disk) + " no space left\n",
		"(version 0.5.0) is older than the server. Install the runner of the release of the server.\n",
	} {
		if !strings.Contains(r.out, want) {
			t.Errorf("status misses %q:\n%s", want, r.out)
		}
	}
	for _, want := range []string{"Needs you: 2", "Running: 24 (3 waiting for a slot)\n", "#42  shop-api  human_step/approval  Plan the thing", "needs_attention/agent_blocked", "Finished, not seen: 6", "Done one", "Initiatives open: 2"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("status misses %q:\n%s", want, r.out)
		}
	}
	if strings.Contains(r.out, "\x1b") {
		t.Errorf("status prints a control character: %q", r.out)
	}
	paths := map[string]string{}
	for _, req := range f.requests {
		paths[req.URL.Path] = req.URL.RawQuery
	}
	if q, asked := paths["/v1/scheduler"]; !asked || q != "" {
		t.Errorf("scheduler query = %q, asked %v", q, asked)
	}
	if q := paths["/v1/inbox"]; q != "audience=person&limit=10" {
		t.Errorf("inbox query = %q", q)
	}
	if q := paths["/v1/inbox/done"]; q != "limit=5" {
		t.Errorf("inbox done query = %q", q)
	}
	if q := paths["/v1/initiatives"]; !strings.Contains(q, "state=asking") || !strings.Contains(q, "state=building") || !strings.Contains(q, "limit=20") {
		t.Errorf("initiatives query = %q", q)
	}

	r = run(t, envFor(srv), "", "status", "-o", "json")
	var s struct {
		NeedsYou struct {
			Total int               `json:"total"`
			Items []json.RawMessage `json:"items"`
		} `json:"needs_you"`
		Running        int                 `json:"running"`
		WaitingForSlot int                 `json:"waiting_for_slot"`
		DoneUnseen     struct{ Total int } `json:"done_unseen"`
		Initiatives    []map[string]any    `json:"initiatives"`
	}
	if err := json.Unmarshal([]byte(r.out), &s); err != nil || s.NeedsYou.Total != 2 || len(s.NeedsYou.Items) != 2 || s.DoneUnseen.Total != 6 || s.Running != 24 || s.WaitingForSlot != 3 || len(s.Initiatives) != 2 {
		t.Fatalf("json status: %v, %+v", err, s)
	}
	if strings.Contains(r.out, "description") || strings.Contains(r.out, "rounds") || strings.Contains(r.out, "idea") {
		t.Errorf("status holds more than counts and short items:\n%s", r.out)
	}

	waitingForSlot = 0
	r = run(t, envFor(srv), "", "status")
	if !strings.Contains(r.out, "Running: 24\n") || strings.Contains(r.out, "waiting for a slot") {
		t.Errorf("status with no waiting task:\n%s", r.out)
	}
}

func TestStatusNamesTheInstance(t *testing.T) {
	f, srv := initiativeFake(t, 3)
	answer := func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }
	prev := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/instance":
			answer(w)
		case "/v1/inbox/done", "/v1/scheduler":
			_, _ = w.Write([]byte(`{}`))
		default:
			return prev(w, r)
		}
		return true
	}
	plain := run(t, envFor(srv), "", "status")
	if plain.code != 0 || !strings.HasPrefix(plain.out, "Needs you: ") {
		t.Fatalf("status without the operation: %d %q %q", plain.code, plain.out, plain.errOut)
	}
	for name, a := range map[string]func(http.ResponseWriter){
		"no label": func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"label":null,"color":null}`)) },
		"failure":  func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) },
	} {
		answer = a
		if r := run(t, envFor(srv), "", "status"); r.code != 0 || r.out != plain.out || r.errOut != "" {
			t.Errorf("%s: %d %q %q, want the output of today", name, r.code, r.out, r.errOut)
		}
	}
	answer = func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"label":"st\u001bage","color":"orange"}`)) }
	if r := run(t, envFor(srv), "", "status"); r.out != "st age  "+srv.URL+"\n\n"+plain.out {
		t.Errorf("status with a label:\n%q", r.out)
	}
	if r := run(t, envFor(srv), "", "status", "-o", "json"); !strings.Contains(r.out, `"label": "st\u001bage"`) || !strings.Contains(r.out, `"color": "orange"`) {
		t.Errorf("json status: %s", r.out)
	}
}

func TestNoApproveCommand(t *testing.T) {
	_, srv := initiativeFake(t, 3)
	for _, args := range [][]string{{"initiatives", "approve", "7"}, {"approve"}} {
		r := run(t, envFor(srv), "", args...)
		if r.code != exitUsage || !strings.Contains(r.errOut, "unknown command") {
			t.Errorf("%v: exit %d, %q; want an unknown command", args, r.code, r.errOut)
		}
	}
}

func TestMCPNeedsSettingsBeforeItReadsTheInput(t *testing.T) {
	// The reader fails the test when the command reads it.
	r := run(t, map[string]string{}, "must not be read", "mcp")
	if r.code != exitUsage {
		t.Errorf("exit %d, want %d", r.code, exitUsage)
	}
	if r.out != "" {
		t.Errorf("the command wrote %q to the standard output, which carries the protocol", r.out)
	}
}
