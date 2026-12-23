// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const settingsRead = `{
 "default_run": {"provider":"claude"},
 "initiative_run": {"provider":"codex","model":"gpt-5"},
 "initiative_turns": true,
 "independent_family": true,
 "suggestion_projects": {"tool":"0192f0a0-0000-7000-8000-000000000101","prompt":null,"skill":null},
 "task_limits": {"cost_usd": 5, "run_seconds": null, "runs": 12}
}`

func settingsServer(t *testing.T, put *map[string]json.RawMessage) *Client {
	t.Helper()
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/settings" {
			writeProblem(w, http.StatusNotFound, gen.NotFound)
			return
		}
		if r.Method == http.MethodPut {
			raw, _ := io.ReadAll(r.Body)
			*put = map[string]json.RawMessage{}
			if err := json.Unmarshal(raw, put); err != nil {
				t.Errorf("decode the PUT: %v", err)
			}
		}
		_, _ = w.Write([]byte(settingsRead))
	})
	return c
}

func checkPassedOn(t *testing.T, put map[string]json.RawMessage) {
	t.Helper()
	for k, want := range map[string]string{
		"independent_family":  `true`,
		"suggestion_projects": `{"prompt":null,"skill":null,"tool":"0192f0a0-0000-7000-8000-000000000101"}`,
		"task_limits":         `{"cost_usd":5,"run_seconds":null,"runs":12}`,
	} {
		var a, b any
		_ = json.Unmarshal(put[k], &a)
		_ = json.Unmarshal([]byte(want), &b)
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		if string(x) != string(y) || put[k] == nil {
			t.Errorf("%s = %s, want %s", k, put[k], want)
		}
	}
	if _, ok := put["initiative_turns"]; ok {
		t.Errorf("initiative_turns is sent: %s", put["initiative_turns"])
	}
}

func TestSetRunsSetsOnlyTheDefault(t *testing.T) {
	var put map[string]json.RawMessage
	c := settingsServer(t, &put)
	run := runOf("codex", "", "", "high")
	if _, err := c.SetRuns(t.Context(), RunChange{Set: run}, RunChange{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := put["initiative_run"]; ok {
		t.Errorf("initiative_run is sent: %s", put["initiative_run"])
	}
	if string(put["default_run"]) != `{"provider":"codex","thinking":"high"}` {
		t.Errorf("default_run = %s", put["default_run"])
	}
	checkPassedOn(t, put)
}

func TestSetRunsClearsWithNull(t *testing.T) {
	var put map[string]json.RawMessage
	c := settingsServer(t, &put)
	if _, err := c.SetRuns(t.Context(), RunChange{Clear: true}, RunChange{}); err != nil {
		t.Fatal(err)
	}
	if string(put["default_run"]) != "null" {
		t.Errorf("default_run = %s", put["default_run"])
	}
	checkPassedOn(t, put)
}

func TestSetRunsInitiativeChangesOnlyInitiativeRun(t *testing.T) {
	var put map[string]json.RawMessage
	c := settingsServer(t, &put)
	if _, err := c.SetRuns(t.Context(), RunChange{}, RunChange{Set: runOf("claude", "", "opus", "")}); err != nil {
		t.Fatal(err)
	}
	if _, ok := put["default_run"]; ok {
		t.Errorf("default_run is sent: %s", put["default_run"])
	}
	if string(put["initiative_run"]) != `{"model":"opus","provider":"claude"}` {
		t.Errorf("initiative_run = %s", put["initiative_run"])
	}
	checkPassedOn(t, put)

	if _, err := c.SetRuns(t.Context(), RunChange{}, RunChange{Clear: true}); err != nil {
		t.Fatal(err)
	}
	if string(put["initiative_run"]) != "null" {
		t.Errorf("initiative_run = %s", put["initiative_run"])
	}
	if _, ok := put["default_run"]; ok {
		t.Error("default_run is sent")
	}
}

func TestSetRunsNeedsAChange(t *testing.T) {
	var put map[string]json.RawMessage
	c := settingsServer(t, &put)
	if _, err := c.SetRuns(t.Context(), RunChange{}, RunChange{}); err == nil || put != nil {
		t.Errorf("err = %v, PUT %v", err, put)
	}
}

func TestRunOf(t *testing.T) {
	if r, err := RunOf(nil); r != nil || err != nil {
		t.Errorf("nil = %v, %v", r, err)
	}
	if r, err := RunOf(json.RawMessage("null")); r != nil || err != nil {
		t.Errorf("null = %v, %v", r, err)
	}
	if r, err := RunOf(json.RawMessage(`{"provider":"claude"}`)); err != nil || r == nil || r.Provider != gen.Claude {
		t.Errorf("run = %v, %v", r, err)
	}
}

func TestSetOpinionRunsSendsNoOtherChoice(t *testing.T) {
	for name, c := range map[string]struct {
		runs []gen.RunChoice
		want string
	}{
		"set":   {[]gen.RunChoice{*runOf("claude", "", "opus", ""), *runOf("codex", "", "", "")}, `[{"model":"opus","provider":"claude"},{"provider":"codex"}]`},
		"clear": {nil, `[]`},
	} {
		t.Run(name, func(t *testing.T) {
			var put map[string]json.RawMessage
			client := settingsServer(t, &put)
			if _, err := client.SetOpinionRuns(t.Context(), c.runs); err != nil {
				t.Fatal(err)
			}
			var got any
			_ = json.Unmarshal(put["opinion_runs"], &got)
			if raw, _ := json.Marshal(got); string(raw) != c.want {
				t.Errorf("opinion_runs = %s, want %s", raw, c.want)
			}
			for _, k := range []string{"default_run", "initiative_run"} {
				if _, ok := put[k]; ok {
					t.Errorf("%s is sent: %s", k, put[k])
				}
			}
			checkPassedOn(t, put)
		})
	}
}
