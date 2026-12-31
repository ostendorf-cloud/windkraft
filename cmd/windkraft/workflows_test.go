// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func choice(provider, model string) gen.RunChoice {
	r := gen.RunChoice{Provider: gen.AgentType(provider)}
	if model != "" {
		r.Model = &model
	}
	return r
}

// workflowsFake serves one workflow and the settings, and records every PUT body by path.
type workflowsFake struct {
	mu       sync.Mutex
	workflow gen.Workflow
	puts     map[string]string
	settings string
	problem  *gen.FieldErrorCode
}

func (w *workflowsFake) refuse(rw http.ResponseWriter) {
	rw.Header().Set("Content-Type", "application/problem+json")
	rw.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(rw).Encode(gen.Problem{
		Type: "about:blank", Title: "refused", Status: 400, Code: gen.ValidationFailed,
		Errors: &[]gen.FieldError{{Field: "steps[1].agent.run.thinking", Code: *w.problem}},
	})
}

func workflowsServer(t *testing.T) (*workflowsFake, *httptest.Server) {
	t.Helper()
	high := gen.ThinkingLevel("high")
	run := choice("claude", "opus")
	run.Thinking = &high
	fallbacks := []gen.RunChoice{choice("codex", ""), choice("claude", "sonnet")}
	w := &workflowsFake{
		puts: map[string]string{},
		workflow: gen.Workflow{
			Id: workflowID, Name: "Default", Version: 4,
			Steps: []gen.Step{
				{Key: "implement", Name: "Implement", Type: "agent", Agent: &gen.AgentStep{Run: &run, Fallbacks: &fallbacks}},
				{Key: "review", Name: "Review", Type: "agent", Agent: &gen.AgentStep{}},
				{Key: "approve", Name: "Approve plan", Type: "human", Human: &gen.HumanStep{Kind: gen.Approval}},
			},
		},
		settings: `{"default_run":{"provider":"claude"},"independent_family":false,` +
			`"suggestion_projects":{"tool":null,"prompt":null,"skill":null}}`,
	}
	f, srv := newFake(t)
	f.answer = func(rw http.ResponseWriter, r *http.Request) bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		reply := func(v any) {
			rw.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(rw).Encode(v)
		}
		body := func() string { return f.lastBody() }
		switch p := r.URL.Path; {
		case p == "/v1/workflows":
			reply(gen.WorkflowList{Items: []gen.Workflow{w.workflow}})
		case p == "/v1/workflows/"+workflowID.String() && r.Method == http.MethodGet:
			reply(w.workflow)
		case p == "/v1/workflows/"+workflowID.String() && r.Method == http.MethodPut:
			w.puts[p] = body()
			if w.problem != nil {
				w.refuse(rw)
				return true
			}
			reply(w.workflow)
		case p == "/v1/settings":
			if r.Method == http.MethodPut {
				w.puts[p] = body()
				if w.problem != nil {
					w.refuse(rw)
					return true
				}
			}
			rw.Header().Set("Content-Type", "application/json")
			_, _ = rw.Write([]byte(w.settings))
		default:
			return false
		}
		return true
	}
	return w, srv
}

func TestWorkflowsList(t *testing.T) {
	t.Parallel()
	_, srv := workflowsServer(t)
	r := run(t, envFor(srv), "", "workflows", "list")
	if r.code != 0 || !strings.Contains(r.out, workflowID.String()) || !strings.Contains(strings.Join(strings.Fields(r.out), " "), "Default 4 3") {
		t.Fatalf("code %d: %q %q", r.code, r.out, r.errOut)
	}
	var list []gen.Workflow
	r = run(t, envFor(srv), "", "workflows", "list", "--output", "json")
	if err := json.Unmarshal([]byte(r.out), &list); err != nil || len(list) != 1 {
		t.Errorf("json = %q, %v", r.out, err)
	}
}

func TestWorkflowsShow(t *testing.T) {
	t.Parallel()
	_, srv := workflowsServer(t)
	r := run(t, envFor(srv), "", "workflows", "show", "default")
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.errOut)
	}
	flat := strings.Join(strings.Fields(r.out), " ")
	for _, want := range []string{
		"version 4",
		"implement Implement agent provider=claude,model=opus,thinking=high provider=codex > provider=claude,model=sonnet",
		"review Review agent default -",
		"approve Approve plan human - -",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("missing %q in\n%s", want, r.out)
		}
	}
}

func lastPut(t *testing.T, w *workflowsFake) gen.WorkflowReplace {
	t.Helper()
	var in gen.WorkflowReplace
	if err := json.Unmarshal([]byte(w.puts["/v1/workflows/"+workflowID.String()]), &in); err != nil {
		t.Fatalf("decode the PUT: %v", err)
	}
	return in
}

func TestWorkflowsSetRun(t *testing.T) {
	t.Parallel()
	w, srv := workflowsServer(t)
	r := run(t, envFor(srv), "", "workflows", "set-run", "Default", "review", "--provider", "codex", "--account", "codex-a", "--model", "gpt-5", "--thinking", "high")
	if r.code != 0 || !strings.Contains(r.out, "set the run: provider=codex,account=codex-a,model=gpt-5,thinking=high") {
		t.Fatalf("code %d: %q %q", r.code, r.out, r.errOut)
	}
	in := lastPut(t, w)
	got := in.Steps[1].Agent.Run
	if in.Version != 4 || got.Provider != "codex" || *got.Account != "codex-a" || *got.Model != "gpt-5" || *got.Thinking != "high" {
		t.Errorf("PUT = %s", w.puts["/v1/workflows/"+workflowID.String()])
	}
	if in.Steps[0].Agent.Run == nil || len(*in.Steps[0].Agent.Fallbacks) != 2 {
		t.Errorf("the other step changed")
	}

	for name, args := range map[string][]string{
		"no provider":      {"workflows", "set-run", "Default", "review"},
		"unknown provider": {"workflows", "set-run", "Default", "review", "--provider", "gpt"},
		"human step":       {"workflows", "set-run", "Default", "approve", "--provider", "claude"},
		"unknown step":     {"workflows", "set-run", "Default", "nope", "--provider", "claude"},
	} {
		w.puts = map[string]string{}
		if r := run(t, envFor(srv), "", args...); r.code == 0 || len(w.puts) != 0 {
			t.Errorf("%s: code %d, %d PUTs", name, r.code, len(w.puts))
		}
	}
}

func TestWorkflowsSetRunShowsTheServerError(t *testing.T) {
	t.Parallel()
	w, srv := workflowsServer(t)
	code := gen.InvalidThinking
	w.problem = &code
	r := run(t, envFor(srv), "", "workflows", "set-run", "Default", "review", "--provider", "claude", "--thinking", "extreme")
	if r.code == 0 || !strings.Contains(r.errOut, "invalid_thinking") {
		t.Errorf("code %d: %q", r.code, r.errOut)
	}
}

func TestWorkflowsSetFallbacks(t *testing.T) {
	t.Parallel()
	w, srv := workflowsServer(t)
	r := run(t, envFor(srv), "", "workflows", "set-fallbacks", "Default", "review",
		"--fallback", "provider=claude,model=opus", "--fallback", "provider=opencode,model=anthropic/x:beta", "--fallback", "provider=codex,thinking=low")
	if r.code != 0 || !strings.Contains(r.out, "set 3 fallbacks") {
		t.Fatalf("code %d: %q %q", r.code, r.out, r.errOut)
	}
	list := *lastPut(t, w).Steps[1].Agent.Fallbacks
	if len(list) != 3 || list[0].Provider != "claude" || *list[1].Model != "anthropic/x:beta" || *list[2].Thinking != "low" {
		t.Errorf("fallbacks = %+v", list)
	}

	// --clear removes them all.
	w.puts = map[string]string{}
	if r := run(t, envFor(srv), "", "workflows", "set-fallbacks", "Default", "implement", "--clear"); r.code != 0 || !strings.Contains(r.out, "removed the fallbacks") {
		t.Fatalf("clear: %d %q %q", r.code, r.out, r.errOut)
	}
	if a := lastPut(t, w).Steps[0].Agent; a.Fallbacks != nil || a.Run == nil {
		t.Errorf("agent = %+v", a)
	}

	for name, args := range map[string][]string{
		"none":             {"workflows", "set-fallbacks", "Default", "review"},
		"four":             {"workflows", "set-fallbacks", "Default", "review", "--fallback", "provider=claude", "--fallback", "provider=claude", "--fallback", "provider=claude", "--fallback", "provider=claude"},
		"both":             {"workflows", "set-fallbacks", "Default", "review", "--clear", "--fallback", "provider=claude"},
		"colon form":       {"workflows", "set-fallbacks", "Default", "review", "--fallback", "claude::opus"},
		"unknown key":      {"workflows", "set-fallbacks", "Default", "review", "--fallback", "provider=claude,speed=fast"},
		"repeated key":     {"workflows", "set-fallbacks", "Default", "review", "--fallback", "provider=claude,provider=codex"},
		"no provider":      {"workflows", "set-fallbacks", "Default", "review", "--fallback", "model=opus"},
		"unknown provider": {"workflows", "set-fallbacks", "Default", "review", "--fallback", "provider=gpt"},
	} {
		w.puts = map[string]string{}
		r := run(t, envFor(srv), "", args...)
		if r.code != 2 || len(w.puts) != 0 {
			t.Errorf("%s: code %d (want a usage error), %d PUTs: %q", name, r.code, len(w.puts), r.errOut)
		}
	}
}

func TestWorkflowsClearRun(t *testing.T) {
	t.Parallel()
	w, srv := workflowsServer(t)
	r := run(t, envFor(srv), "", "workflows", "clear-run", "Default", "implement")
	if r.code != 0 || !strings.Contains(r.out, "removed the run") {
		t.Fatalf("code %d: %q %q", r.code, r.out, r.errOut)
	}
	if a := lastPut(t, w).Steps[0].Agent; a.Run != nil || a.Fallbacks == nil || len(*a.Fallbacks) != 2 {
		t.Errorf("agent = %+v", a)
	}
}

func settingsPut(t *testing.T, w *workflowsFake) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(w.puts["/v1/settings"]), &m); err != nil {
		t.Fatalf("decode the PUT: %v", err)
	}
	return m
}

func TestProvidersDefaultShows(t *testing.T) {
	t.Parallel()
	_, srv := workflowsServer(t)
	r := run(t, envFor(srv), "", "providers", "default")
	want := "default_run: provider=claude\n"
	if r.code != 0 || r.out != want {
		t.Errorf("code %d: %q, want %q", r.code, r.out, want)
	}
	r = run(t, envFor(srv), "", "providers", "default", "--output", "json")
	if !strings.Contains(r.out, `"provider": "claude"`) {
		t.Errorf("json = %s", r.out)
	}
}

func TestProvidersDefaultSetAndClear(t *testing.T) {
	t.Parallel()
	w, srv := workflowsServer(t)
	if r := run(t, envFor(srv), "", "providers", "default", "--set", "--provider", "codex", "--model", "gpt-5", "--thinking", "high"); r.code != 0 {
		t.Fatalf("set: %d %q", r.code, r.errOut)
	}
	m := settingsPut(t, w)
	if string(m["default_run"]) != `{"model":"gpt-5","provider":"codex","thinking":"high"}` {
		t.Errorf("default_run = %s", m["default_run"])
	}
	w.puts = map[string]string{}
	if r := run(t, envFor(srv), "", "providers", "default", "--clear"); r.code != 0 {
		t.Fatalf("clear: %d %q", r.code, r.errOut)
	}
	if m := settingsPut(t, w); string(m["default_run"]) != "null" {
		t.Errorf("default_run = %s", m["default_run"])
	}
}

func TestProvidersDefaultUsageErrors(t *testing.T) {
	t.Parallel()
	w, srv := workflowsServer(t)
	for name, args := range map[string][]string{
		"set without provider": {"providers", "default", "--set"},
		"set and clear":        {"providers", "default", "--set", "--clear", "--provider", "claude"},
		"flags without set":    {"providers", "default", "--provider", "claude"},
		"clear with provider":  {"providers", "default", "--clear", "--provider", "claude"},
		"unknown provider":     {"providers", "default", "--set", "--provider", "gpt"},
	} {
		if r := run(t, envFor(srv), "", args...); r.code != 2 || len(w.puts) != 0 {
			t.Errorf("%s: code %d, %d PUTs: %q", name, r.code, len(w.puts), r.errOut)
		}
	}
}

func TestWorkflowsCopyExportImportReplaceAndDelete(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	wf := gen.Workflow{Id: workflowID, Name: "Mine", Version: 4, Revision: 2, Origin: &gen.WorkflowOrigin{Name: "Default", Revision: 1}, Steps: []gen.Step{}}
	base := "/v1/workflows/" + workflowID.String()
	const exported = "name: Mine\nsteps:\n  - key: a\n"
	var mu sync.Mutex
	var calls []string
	var contentType string
	inUse := false
	f.answer = func(rw http.ResponseWriter, r *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.Method+" "+r.URL.Path)
		reply := func(status int, v any) {
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(status)
			_ = json.NewEncoder(rw).Encode(v)
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/workflows":
			reply(200, gen.WorkflowList{Items: []gen.Workflow{wf}})
		case "GET " + base, "PUT " + base:
			reply(200, wf)
		case "POST " + base + "/copy", "POST /v1/workflows/import":
			contentType = r.Header.Get("Content-Type")
			reply(201, wf)
		case "GET " + base + "/export":
			_, _ = rw.Write([]byte(exported))
		case "GET " + base + "/compare":
			lines := []gen.WorkflowDiffLine{}
			for _, text := range []string{"1", "2", "3", "4", "5"} {
				lines = append(lines, gen.WorkflowDiffLine{Kind: gen.WorkflowDiffSame, Text: text})
			}
			lines = append(lines, gen.WorkflowDiffLine{Kind: gen.WorkflowDiffRemoved, Text: "old"}, gen.WorkflowDiffLine{Kind: gen.WorkflowDiffAdded, Text: "new"})
			key := "implement"
			reply(200, gen.WorkflowComparison{Origin: *wf.Origin, Sections: []gen.WorkflowDiffSection{{Kind: gen.WorkflowDiffStep, Key: &key, Lines: lines}}})
		case "DELETE " + base:
			if inUse {
				writeProblem(rw, http.StatusConflict, gen.Conflict, "The workflow is used by the project shop, the task #3")
				return true
			}
			rw.WriteHeader(http.StatusNoContent)
		default:
			return false
		}
		return true
	}
	ok := func(stdin string, args ...string) string {
		t.Helper()
		r := run(t, envFor(srv), stdin, append([]string{"workflows"}, args...)...)
		if r.code != 0 {
			t.Fatalf("%v: code %d: %s", args, r.code, r.errOut)
		}
		return r.out
	}

	ok("", "copy", "Mine", "--name", "Other")
	if !strings.Contains(f.lastBody(), `"name":"Other"`) {
		t.Errorf("copy = %s", f.lastBody())
	}
	if out := ok("", "export", "Mine"); out != exported {
		t.Errorf("export = %q", out)
	}
	ok(exported, "import", "--file", "-")
	if f.lastBody() != exported || contentType != "application/yaml" {
		t.Errorf("import = %q as %q", f.lastBody(), contentType)
	}
	ok(exported, "replace", "Mine", "--file", "-")
	if !strings.Contains(f.lastBody(), `"version":4`) || !strings.Contains(f.lastBody(), `"key":"a"`) {
		t.Errorf("replace = %s", f.lastBody())
	}
	ok(exported, "replace", "Mine", "--file", "-", "--version", "2")
	if !strings.Contains(f.lastBody(), `"version":2`) {
		t.Errorf("replace = %s", f.lastBody())
	}
	if out, want := ok("", "compare", "Mine"), "== step implement\n  …\n  3\n  4\n  5\n- old\n+ new\n"; out != want {
		t.Errorf("compare = %q, want %q", out, want)
	}
	if out := ok("", "show", "Mine"); !strings.Contains(out, "revision 2") || !strings.Contains(out, "copied from Default, revision 1") {
		t.Errorf("show = %q", out)
	}
	ok("", "delete", "Mine")

	inUse = true
	if r := run(t, envFor(srv), "", "workflows", "delete", "Mine"); r.code == 0 || !strings.Contains(r.errOut, "the project shop, the task #3") {
		t.Errorf("delete: %d %q", r.code, r.errOut)
	}
	for name, args := range map[string][]string{
		"no file":        {"replace", "Mine"},
		"a typo":         {"replace", "Mine", "--file", "-"},
		"no duration":    {"set-timeout", "Mine", "a", "soon"},
		"part of second": {"set-timeout", "Mine", "a", "1500ms"},
	} {
		before := len(calls)
		if r := run(t, envFor(srv), "name: x\nstep: []\n", append([]string{"workflows"}, args...)...); r.code == 0 {
			t.Errorf("%s: no error", name)
		}
		for _, c := range calls[before:] {
			if strings.HasPrefix(c, "PUT") {
				t.Errorf("%s: wrote", name)
			}
		}
	}
}

func TestWorkflowsSetTimeout(t *testing.T) {
	t.Parallel()
	w, srv := workflowsServer(t)
	r := run(t, envFor(srv), "", "workflows", "set-timeout", "Default", "implement", "45m")
	if r.code != 0 || !strings.Contains(r.out, "45m0s") {
		t.Fatalf("code %d: %q %q", r.code, r.out, r.errOut)
	}
	a := lastPut(t, w).Steps[0].Agent
	if a.TimeoutSeconds == nil || *a.TimeoutSeconds != 2700 || a.Run == nil || len(*a.Fallbacks) != 2 {
		t.Errorf("PUT = %+v", a)
	}
}

func TestWorkflowsSetLimits(t *testing.T) {
	t.Parallel()
	w, srv := workflowsServer(t)
	r := run(t, envFor(srv), "", "workflows", "set-limits", "Default", "implement", "--task-limit-tokens", "off", "--run-stop-tokens", "reset")
	if r.code != 0 {
		t.Fatal(r.errOut)
	}
	a := lastPut(t, w).Steps[0].Agent
	if string(a.TaskLimitTokens) != "0" || string(a.RunStopTokens) != "null" || a.Run == nil || len(*a.Fallbacks) != 2 {
		t.Fatalf("step %+v", a)
	}
}

func TestWorkflowsListAfterEmptyPage(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	var requests atomic.Int32
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/workflows" || r.Method != http.MethodGet {
			return false
		}
		cursor := "later"
		page := gen.WorkflowList{NextCursor: &cursor}
		switch n := requests.Add(1); {
		case n == 1 && !r.URL.Query().Has("cursor"):
		case n == 2 && r.URL.Query().Get("cursor") == cursor:
			page = gen.WorkflowList{Items: []gen.Workflow{{Id: workflowID, Name: "Readable"}}}
		default:
			t.Errorf("unexpected request %d: %s", n, r.URL)
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(page)
		return true
	}
	r := run(t, envFor(srv), "", "workflows", "list")
	if r.code != 0 || strings.Count(r.out, "Readable") != 1 {
		t.Fatalf("code %d: %q %q", r.code, r.out, r.errOut)
	}
}
