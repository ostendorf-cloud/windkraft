// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func runOf(provider, account, model, thinking string) *gen.RunChoice {
	r, err := RunChoiceOf(provider, account, model, thinking)
	if err != nil {
		panic(err)
	}
	return &r
}

// testWorkflow has an agent step with a run and fallbacks, an agent step without, and a human step.
func testWorkflow() gen.Workflow {
	fallbacks := []gen.RunChoice{*runOf("codex", "", "", ""), *runOf("claude", "a", "opus", "high")}
	return gen.Workflow{
		Id: id(1), Name: "Default", Version: 7,
		Steps: []gen.Step{
			{Key: "implement", Name: "Implement", Type: "agent", Agent: &gen.AgentStep{Run: runOf("claude", "", "sonnet", ""), Fallbacks: &fallbacks}},
			{Key: "review", Name: "Review", Type: "agent", Agent: &gen.AgentStep{RunnerPublication: new(false)}},
			{Key: "approve", Name: "Approve", Type: "human", Human: &gen.HumanStep{Kind: gen.Approval}},
		},
	}
}

// workflowServer serves one workflow and records the PUT bodies. conflict answers the PUT with a conflict.
func workflowServer(t *testing.T, w gen.Workflow, puts *[]string, conflict bool) *Client {
	t.Helper()
	c, _ := newClient(t, func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/workflows" && r.Method == http.MethodGet:
			_ = json.NewEncoder(rw).Encode(gen.WorkflowList{Items: []gen.Workflow{{Id: w.Id, Name: w.Name, Version: w.Version}, {Id: id(2), Name: "Other"}}})
		case r.URL.Path == "/v1/workflows/"+w.Id.String() && r.Method == http.MethodGet:
			_ = json.NewEncoder(rw).Encode(w)
		case r.URL.Path == "/v1/workflows/"+w.Id.String() && r.Method == http.MethodPut:
			raw, _ := io.ReadAll(r.Body)
			*puts = append(*puts, string(raw))
			if conflict {
				writeProblem(rw, http.StatusConflict, gen.Conflict)
				return
			}
			_ = json.NewEncoder(rw).Encode(w)
		default:
			writeProblem(rw, http.StatusNotFound, gen.NotFound)
		}
	})
	return c
}

func decodePut(t *testing.T, raw string) gen.WorkflowReplace {
	t.Helper()
	var in gen.WorkflowReplace
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatalf("decode the PUT: %v", err)
	}
	return in
}

func TestSetStepRunSendsTheVersionAndKeepsTheRest(t *testing.T) {
	var puts []string
	c := workflowServer(t, testWorkflow(), &puts, false)
	if _, err := c.SetStepRun(t.Context(), "default", "implement", runOf("codex", "", "", "high")); err != nil {
		t.Fatal(err)
	}
	if len(puts) != 1 {
		t.Fatalf("%d PUTs", len(puts))
	}
	in := decodePut(t, puts[0])
	want := testWorkflow()
	if in.Version != 7 || in.Name != "Default" || len(in.Steps) != 3 {
		t.Fatalf("PUT = %s", puts[0])
	}
	run := in.Steps[0].Agent.Run
	if run.Provider != "codex" || run.Model != nil || run.Thinking == nil || *run.Thinking != "high" {
		t.Errorf("run = %+v", run)
	}
	if got := in.Steps[0].Agent.Fallbacks; got == nil || len(*got) != 2 || (*got)[1].Provider != "claude" {
		t.Errorf("fallbacks = %+v", got)
	}
	for i := 1; i < 3; i++ {
		a, _ := json.Marshal(in.Steps[i])
		b, _ := json.Marshal(want.Steps[i])
		if string(a) != string(b) {
			t.Errorf("step %d changed: %s, was %s", i, a, b)
		}
	}
}

func TestSetStepFallbacksKeepsTheOrderAndTheRun(t *testing.T) {
	var puts []string
	c := workflowServer(t, testWorkflow(), &puts, false)
	list := []gen.RunChoice{*runOf("opencode", "", "", ""), *runOf("claude", "", "opus", ""), *runOf("codex", "", "", "low")}
	if _, err := c.SetStepFallbacks(t.Context(), id(1).String(), "implement", list); err != nil {
		t.Fatal(err)
	}
	a := decodePut(t, puts[0]).Steps[0].Agent
	var order []string
	for _, f := range *a.Fallbacks {
		order = append(order, string(f.Provider))
	}
	if !slices.Equal(order, []string{"opencode", "claude", "codex"}) {
		t.Errorf("order = %v", order)
	}
	if a.Run == nil || *a.Run.Model != "sonnet" {
		t.Errorf("the run changed: %+v", a.Run)
	}

	// An empty list removes the fallbacks.
	puts = nil
	if _, err := c.SetStepFallbacks(t.Context(), "Default", "implement", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(puts[0], `"fallbacks"`) {
		t.Errorf("fallbacks still in %s", puts[0])
	}

	// A fourth is refused before any request.
	puts = nil
	four := append(slices.Clone(list), *runOf("claude", "", "", ""))
	if _, err := c.SetStepFallbacks(t.Context(), "Default", "implement", four); err == nil || !strings.Contains(err.Error(), "at most 3") || len(puts) != 0 {
		t.Errorf("err = %v, %d PUTs", err, len(puts))
	}
}

func TestClearStepRunDropsOnlyTheRun(t *testing.T) {
	var puts []string
	c := workflowServer(t, testWorkflow(), &puts, false)
	if _, err := c.ClearStepRun(t.Context(), "Default", "implement"); err != nil {
		t.Fatal(err)
	}
	a := decodePut(t, puts[0]).Steps[0].Agent
	if a.Run != nil || a.Fallbacks == nil || len(*a.Fallbacks) != 2 {
		t.Errorf("agent = %+v", a)
	}
}

func TestStepErrorsSendNoPut(t *testing.T) {
	var puts []string
	c := workflowServer(t, testWorkflow(), &puts, false)
	for name, tc := range map[string]struct{ ref, key, want string }{
		"unknown key": {"Default", "nope", `no step with the key "nope"`},
		"human step":  {"Default", "approve", "not an agent step"},
		"no workflow": {"Missing", "implement", `no workflow named "Missing"`},
	} {
		if _, err := c.ClearStepRun(t.Context(), tc.ref, tc.key); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := c.SetStepRun(t.Context(), "Default", "implement", nil); err == nil {
		t.Error("a run without a provider is accepted")
	}
	if len(puts) != 0 {
		t.Errorf("%d PUTs", len(puts))
	}
}

func TestConflictComesBackWithoutRetry(t *testing.T) {
	var puts []string
	c := workflowServer(t, testWorkflow(), &puts, true)
	_, err := c.SetStepRun(t.Context(), "Default", "review", runOf("claude", "", "", ""))
	var p *ProblemError
	if !errors.As(err, &p) || p.Code != gen.Conflict {
		t.Fatalf("err = %v", err)
	}
	if len(puts) != 1 {
		t.Errorf("%d PUTs, want 1", len(puts))
	}
}

func TestResolveWorkflow(t *testing.T) {
	var puts []string
	c := workflowServer(t, testWorkflow(), &puts, false)
	for _, ref := range []string{"Default", " default ", id(1).String()} {
		w, err := c.ResolveWorkflow(t.Context(), ref)
		if err != nil || w.Id != id(1) || len(w.Steps) != 3 {
			t.Errorf("%q = %+v, %v", ref, w, err)
		}
	}
	if _, err := c.ResolveWorkflow(t.Context(), id(9).String()); err == nil {
		t.Error("an unknown ID is accepted")
	}
}

func TestParseRunChoice(t *testing.T) {
	s := func(v string) *string { return &v }
	level := func(v string) *gen.ThinkingLevel { l := gen.ThinkingLevel(v); return &l }
	for name, tc := range map[string]struct {
		in      string
		want    gen.RunChoice
		wantErr string
	}{
		"full":           {"provider=claude,account=simon-max,model=opus,thinking=high", gen.RunChoice{Provider: "claude", Account: s("simon-max"), Model: s("opus"), Thinking: level("high")}, ""},
		"provider only":  {"provider=codex", gen.RunChoice{Provider: "codex"}, ""},
		"model, no acc.": {"provider=claude,model=opus", gen.RunChoice{Provider: "claude", Model: s("opus")}, ""},
		"colon in model": {"provider=opencode,model=anthropic/claude-3.5:beta", gen.RunChoice{Provider: "opencode", Model: s("anthropic/claude-3.5:beta")}, ""},
		"spaces":         {" provider=claude , model=opus ", gen.RunChoice{Provider: "claude", Model: s("opus")}, ""},
		"unknown key":    {"provider=claude,effort=high", gen.RunChoice{}, `the key "effort" is unknown`},
		"repeated key":   {"provider=claude,provider=codex", gen.RunChoice{}, "given twice"},
		"no provider":    {"model=opus", gen.RunChoice{}, "needs provider"},
		"unknown prov.":  {"provider=gpt", gen.RunChoice{}, `the provider "gpt" is not one of`},
		"no equals":      {"claude", gen.RunChoice{}, "is not key=value"},
		"colon form":     {"claude:acc:opus", gen.RunChoice{}, "is not key=value"},
		"empty value":    {"provider=claude,model=", gen.RunChoice{}, "has no value"},
		"empty":          {"", gen.RunChoice{}, "is not key=value"},
	} {
		got, err := ParseRunChoice(tc.in)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: err = %v, want %q", name, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(tc.want)
		if string(a) != string(b) {
			t.Errorf("%s: %s, want %s", name, a, b)
		}
		if back, err := ParseRunChoice(FormatRunChoice(got)); err != nil {
			t.Errorf("%s: format does not parse: %v", name, err)
		} else if x, _ := json.Marshal(back); string(x) != string(a) {
			t.Errorf("%s: round trip %s", name, x)
		}
	}
}

func TestParseWorkflowYAMLPublication(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"true", "false"} {
		data := []byte("name: Own\nsteps:\n  - key: open_pr\n    type: agent\n    agent:\n      runner_publication: " + v + "\n")
		w, err := ParseWorkflowYAML(data)
		if err != nil {
			t.Fatal(err)
		}
		if got := w.Steps[0].Agent.RunnerPublication; got == nil || *got != (v == "true") {
			t.Errorf("lost runner_publication: %s", v)
		}
	}
}
