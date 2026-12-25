// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

var (
	sessionID  = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e1")
	runID      = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e2")
	oldRunID   = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e3")
	runnerID   = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e4")
	runStarted = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
)

func fakeSession() gen.Session {
	number, title := 42, "Task 000042"
	detail := "the agent exited\x1b[31m with 1\x1b]0;title\x07"
	failure, exit, outcome := gen.RunFailure("exit_code"), 1, "implemented"
	ended := runStarted.Add(95 * time.Second)
	return gen.Session{
		Id: sessionID, TaskId: &task42, TaskNumber: &number, TaskTitle: &title, StepKey: "implement", StepName: "Implement",
		RunnerId: runnerID, RunnerName: "workstation", Account: "claude-a", AgentType: gen.Claude, Model: "sonnet",
		CreatedAt: runStarted, UpdatedAt: runStarted,
		Runs: []gen.Run{
			{Id: oldRunID, SessionId: sessionID, Attempt: 1, State: gen.RunStateSucceeded, Outcome: &outcome, CreatedAt: runStarted.Add(-time.Hour), StartedAt: ptrTime(runStarted.Add(-time.Hour)), EndedAt: ptrTime(runStarted.Add(-time.Hour + time.Minute))},
			{Id: runID, SessionId: sessionID, Attempt: 2, State: gen.RunStateFailed, Failure: &failure, FailureDetail: &detail, ExitCode: &exit, CreatedAt: runStarted, StartedAt: &runStarted, EndedAt: &ended, RecordingSize: 64},
		},
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// runsAPI answers the calls of the runs commands. recording is the bytes of the recording, and state the state of the run while it is read.
type runsAPI struct {
	recording []byte
	// session is what the server returns for the session and the list.
	session func() gen.Session
	stopped atomic.Bool
}

func (r *runsAPI) answer(w http.ResponseWriter, req *http.Request) bool {
	reply := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	switch p := req.URL.Path; {
	case p == "/v1/sessions":
		reply(gen.SessionList{Items: []gen.Session{r.session()}})
	case p == "/v1/sessions/"+sessionID.String():
		reply(r.session())
	case p == "/v1/runners":
		reply(gen.RunnerList{Items: []gen.Runner{{Id: runnerID, Name: "workstation"}}})
	case p == "/v1/runs/"+runID.String()+"/recording":
		offset, _ := strconv.Atoi(req.URL.Query().Get("offset"))
		offset = min(offset, len(r.recording))
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Recording-Size", strconv.Itoa(len(r.recording)))
		_, _ = w.Write(r.recording[offset:])
	case p == "/v1/runs/"+runID.String()+"/stop" && req.Method == http.MethodPost:
		r.stopped.Store(true)
		run := r.session().Runs[1]
		run.State = gen.RunStateStopped
		reply(run)
	default:
		return false
	}
	return true
}

func TestRunsListShowsTheRunsOfATask(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	api := &runsAPI{session: fakeSession}
	f.answer = api.answer
	res := run(t, envFor(srv), "", "runs", "list", "42")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	var query string
	for _, r := range f.requests {
		if r.URL.Path == "/v1/sessions" {
			query = r.URL.RawQuery
		}
	}
	if !strings.Contains(query, "task_id="+task42.String()) {
		t.Errorf("query = %q", query)
	}
	lines := strings.Split(strings.TrimSpace(res.out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "RUN") {
		t.Fatalf("output:\n%s", res.out)
	}
	// Newest first.
	if !strings.HasPrefix(lines[1], runID.String()) || !strings.HasPrefix(lines[2], oldRunID.String()) {
		t.Errorf("order:\n%s", res.out)
	}
	for _, want := range []string{"#42", "implement", "failed", "workstation", "1m35s", "implemented"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
}

func TestRunsListFiltersAndPrintsJSON(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.answer = (&runsAPI{session: fakeSession}).answer
	res := run(t, envFor(srv), "", "runs", "list", "--running", "--runner", "workstation", "-o", "json")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	var query string
	for _, r := range f.requests {
		if r.URL.Path == "/v1/sessions" {
			query = r.URL.RawQuery
		}
	}
	if !strings.Contains(query, "running=true") || !strings.Contains(query, "runner_id="+runnerID.String()) || strings.Contains(query, "task_id") {
		t.Errorf("query = %q", query)
	}
	var got []gen.Session
	if err := json.Unmarshal([]byte(res.out), &got); err != nil || len(got) != 1 || len(got[0].Runs) != 2 || got[0].Id != sessionID {
		t.Errorf("json = %s, %v", res.out, err)
	}
	if res := run(t, envFor(srv), "", "runs", "list", "--runner", "nobody"); res.code == 0 || !strings.Contains(res.errOut, "no runner named") {
		t.Errorf("an unknown runner: %d %q", res.code, res.errOut)
	}
}

func TestRunsShowPrintsWhatTheRunStartedWith(t *testing.T) {
	t.Parallel()
	size := int64(49152)
	for _, tt := range []struct {
		name string
		with func(*gen.Run)
		want []string
	}{
		{"unknown", func(*gen.Run) {}, []string{"brief unknown", "plugins unknown", "skills used unknown"}},
		{"none", func(r *gen.Run) { r.Plugins, r.Skills = &[]gen.RunPlugin{}, &[]string{} }, []string{"plugins none", "skills used none"}},
		{"values", func(r *gen.Run) {
			r.BriefBytes = &size
			r.Plugins = &[]gen.RunPlugin{{Id: "a@m", Version: "1.0"}, {Id: "b@m\x1b[31m"}}
			r.Skills = &[]string{"commit", "go\ntest"}
		}, []string{"brief 49152 bytes", "plugins a@m 1.0, b@m [31m", "skills used commit, go test"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, srv := newFake(t)
			f.answer = (&runsAPI{session: func() gen.Session {
				s := fakeSession()
				for i := range s.Runs {
					tt.with(&s.Runs[i])
				}
				return s
			}}).answer
			res := run(t, envFor(srv), "", "runs", "show", runID.String())
			// The table pads its first column.
			var rows []string
			for _, line := range strings.Split(res.out, "\n") {
				rows = append(rows, strings.Join(strings.Fields(line), " "))
			}
			for _, want := range tt.want {
				if !slices.Contains(rows, strings.Join(strings.Fields(want), " ")) {
					t.Errorf("output lacks the row %q:\n%s", want, res.out)
				}
			}
		})
	}
}

func TestRunsShowPrintsTheFailureWithoutEscapes(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	f.answer = (&runsAPI{session: fakeSession}).answer
	res := run(t, envFor(srv), "", "runs", "show", runID.String())
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	for _, want := range []string{"exit_code", "exit code", "the agent exited with 1", "workstation", "Implement (implement)", "failed"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	if strings.ContainsAny(res.out, "\x1b\x07") {
		t.Errorf("the output holds a control character: %q", res.out)
	}
	res = run(t, envFor(srv), "", "runs", "show", runID.String(), "-o", "json")
	var got gen.Run
	if err := json.Unmarshal([]byte(res.out), &got); err != nil || got.Id != runID || got.FailureDetail == nil {
		t.Errorf("json = %s, %v", res.out, err)
	}
	if res := run(t, envFor(srv), "", "runs", "show", uuid.NewString()); res.code != 1 || !strings.Contains(res.errOut, "no run with the ID") {
		t.Errorf("an unknown run: %d %q", res.code, res.errOut)
	}
	if res := run(t, envFor(srv), "", "runs", "show", "42"); res.code != exitUsage {
		t.Errorf("a number is no run ID: %d %q", res.code, res.errOut)
	}
}

func TestRunsRecordingTailRawAndOffset(t *testing.T) {
	t.Parallel()
	var rec strings.Builder
	for i := 1; i <= 300; i++ {
		rec.WriteString("\x1b[32mline " + strconv.Itoa(i) + "\x1b[0m\r\n")
	}
	f, srv := newFake(t)
	f.answer = (&runsAPI{session: fakeSession, recording: []byte(rec.String())}).answer

	res := run(t, envFor(srv), "", "runs", "recording", runID.String())
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	lines := strings.Split(strings.TrimSuffix(res.out, "\n"), "\n")
	if len(lines) != 200 || lines[0] != "line 101" || lines[199] != "line 300" || strings.Contains(res.out, "\x1b") {
		t.Errorf("default tail: %d lines, first %q", len(lines), lines[0])
	}
	if res := run(t, envFor(srv), "", "runs", "recording", runID.String(), "--tail", "2"); res.out != "line 299\nline 300\n" {
		t.Errorf("--tail 2 = %q", res.out)
	}
	if res := run(t, envFor(srv), "", "runs", "recording", runID.String(), "--tail", "0"); strings.Count(res.out, "\n") != 300 {
		t.Errorf("--tail 0 gave %d lines", strings.Count(res.out, "\n"))
	}
	if res := run(t, envFor(srv), "", "runs", "recording", runID.String(), "--raw"); res.out != rec.String() {
		t.Errorf("--raw changed the bytes")
	}
	off := strings.Index(rec.String(), "\x1b[32mline 300")
	res = run(t, envFor(srv), "", "runs", "recording", runID.String(), "--raw", "--offset", strconv.Itoa(off))
	if res.out != "\x1b[32mline 300\x1b[0m\r\n" {
		t.Errorf("--offset gave %q", res.out)
	}
	if res := run(t, envFor(srv), "", "runs", "recording", runID.String(), "--raw", "--tail", "5"); res.code != exitUsage {
		t.Errorf("--raw with --tail: %d", res.code)
	}
	if res := run(t, envFor(srv), "", "runs", "recording", runID.String(), "-o", "json"); res.code != exitUsage {
		t.Errorf("--output json: %d", res.code)
	}
}

func TestRunsRecordingFollowReadsUntilTheRunEnds(t *testing.T) {
	// The test sets the interval of the package, so it does not run in parallel.
	old := followInterval
	followInterval = time.Millisecond
	t.Cleanup(func() { followInterval = old })

	f, srv := newFake(t)
	api := &runsAPI{recording: []byte("first\r\nsecond\r\npart")}
	var polls atomic.Int32
	api.session = func() gen.Session {
		s := fakeSession()
		// The session of the list is read once; every later read is a poll.
		switch polls.Add(1) {
		case 1, 2:
			s.Runs[1].State, s.Runs[1].EndedAt = gen.RunStateRunning, nil
			if polls.Load() == 2 {
				api.recording = append(api.recording, []byte("ial\rpartial done\r\nthird\r\n")...)
			}
		}
		return s
	}
	f.answer = api.answer
	res := run(t, envFor(srv), "", "runs", "recording", runID.String(), "--follow", "--tail", "1")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	// The first read honors --tail 1 and keeps the unfinished line back; later reads print each line once.
	if res.out != "second\npartial done\nthird\n" {
		t.Errorf("output = %q", res.out)
	}
}

func TestRunsStopPostsAndPrintsTheRun(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	api := &runsAPI{session: fakeSession}
	f.answer = api.answer
	res := run(t, envFor(srv), "", "runs", "stop", runID.String())
	if res.code != 0 || !api.stopped.Load() || !strings.Contains(res.out, "state: stopped") {
		t.Fatalf("code %d, stopped %v: %s %s", res.code, api.stopped.Load(), res.out, res.errOut)
	}
	res = run(t, envFor(srv), "", "runs", "stop", runID.String(), "-o", "json")
	var got gen.Run
	if err := json.Unmarshal([]byte(res.out), &got); err != nil || got.State != gen.RunStateStopped {
		t.Errorf("json = %s, %v", res.out, err)
	}
}

func TestRunsHelpHasExamples(t *testing.T) {
	t.Parallel()
	for _, sub := range []string{"list", "show", "recording", "stop"} {
		res := run(t, nil, "", "runs", sub, "--help")
		if res.code != 0 || !strings.Contains(res.out, "Examples:") {
			t.Errorf("runs %s --help: %d\n%s", sub, res.code, res.out)
		}
	}
}

func TestAgentLineShowsTheThinkingLevelOnlyWhenSet(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		s    gen.Session
		want string
	}{
		{"default level", gen.Session{AgentType: gen.Claude, Account: "claude-a", Model: "opus"}, "claude, claude-a, opus"},
		{"a level", gen.Session{AgentType: gen.Claude, Account: "claude-a", Model: "opus", Thinking: "high"}, "claude, claude-a, opus, high thinking"},
		{"a level with the default model", gen.Session{AgentType: gen.Codex, Thinking: "low"}, "codex, default model, low thinking"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := agentLine(tt.s); got != tt.want {
				t.Errorf("agentLine = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunsListAndShowNameTheProjects(t *testing.T) {
	t.Parallel()
	shop := gen.SessionProject{Id: uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f1"), Name: "shop"}
	for name, c := range map[string]struct {
		projects []gen.SessionProject
		want     string
	}{
		"none":    {[]gen.SessionProject{}, "-"},
		"one":     {[]gen.SessionProject{shop}, "shop"},
		"several": {[]gen.SessionProject{{Id: uuid.New(), Name: "app\nweb"}, shop}, "app web, shop"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, srv := newFake(t)
			f.answer = (&runsAPI{session: func() gen.Session {
				s := fakeSession()
				s.Projects = c.projects
				return s
			}}).answer
			list := run(t, envFor(srv), "", "runs", "list")
			lines := strings.Split(strings.TrimSpace(list.out), "\n")
			if list.code != 0 || len(lines) != 3 {
				t.Fatalf("list = %d:\n%s%s", list.code, list.out, list.errOut)
			}
			// The column stands between TASK and STEP.
			from, to := strings.Index(lines[0], "PROJECT"), strings.Index(lines[0], "STEP")
			if from < strings.Index(lines[0], "TASK") || to < from {
				t.Fatalf("header = %s", lines[0])
			}
			if got := strings.TrimSpace(lines[1][from:to]); got != c.want {
				t.Errorf("column = %q, want %q", got, c.want)
			}
			show := run(t, envFor(srv), "", "runs", "show", runID.String())
			var row string
			for _, line := range strings.Split(show.out, "\n") {
				if value, ok := strings.CutPrefix(line, "project "); ok {
					row = strings.TrimSpace(value)
				}
			}
			if row != c.want {
				t.Errorf("row = %q, want %q:\n%s", row, c.want, show.out)
			}
		})
	}
}

func TestRunsListFiltersByProject(t *testing.T) {
	t.Parallel()
	shop := uuid.MustParse("0192f0a0-0000-7000-8000-0000000000f1")
	f, srv := newFake(t)
	api := &runsAPI{session: fakeSession}
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/projects" {
			return api.answer(w, r)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(gen.ProjectList{Items: []gen.Project{{Id: shop, Name: "shop", RunnerIds: []uuid.UUID{}}}})
		return true
	}
	for _, ref := range []string{"shop", shop.String()} {
		res := run(t, envFor(srv), "", "runs", "list", "--project", ref)
		if res.code != 0 {
			t.Fatalf("--project %s: %d %s", ref, res.code, res.errOut)
		}
		f.mu.Lock()
		last := f.requests[len(f.requests)-1]
		f.mu.Unlock()
		if last.URL.Path != "/v1/sessions" || last.URL.Query().Get("project_id") != shop.String() {
			t.Errorf("--project %s asked %s", ref, last.URL)
		}
	}
	if res := run(t, envFor(srv), "", "runs", "list", "--project", "nobody"); res.code == 0 || !strings.Contains(res.errOut, "no project named") {
		t.Errorf("an unknown project: %d %q", res.code, res.errOut)
	}
}

// The usage of a run says when windkraft estimated its cost.
func TestRunsShowNamesAnEstimatedCost(t *testing.T) {
	t.Parallel()
	for name, estimated := range map[string]int64{"estimated": 1, "reported": 0} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session := func() gen.Session {
				s := fakeSession()
				share := 0.25
				s.Runs[1].Usage = &gen.RunUsage{Requests: 1, CostedRequests: 1, EstimatedRequests: estimated, CostUsd: 0.5, CacheShare: &share, Models: []string{"gpt-6-sol"}, Approximate: true}
				return s
			}
			f, srv := newFake(t)
			f.answer = (&runsAPI{session: session}).answer
			res := run(t, envFor(srv), "", "runs", "show", runID.String())
			if res.code != 0 || !strings.Contains(res.out, "(25.0% of the input from the cache), about $0.50") || strings.Contains(res.out, "about $0.50, estimated by windkraft") != (estimated > 0) {
				t.Errorf("%d:\n%s%s", res.code, res.out, res.errOut)
			}
		})
	}
}
