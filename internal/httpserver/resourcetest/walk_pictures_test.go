// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type publishingHub struct{ *fakeHub }

func (publishingHub) CanPublish(uuid.UUID) bool { return true }

// useCustomPublication moves the project to a copy that only the option makes eligible.
func (w *walker) useCustomPublication() {
	w.t.Helper()
	copied := w.e.copyOf(w.project.WorkflowId, map[string]any{"name": "Custom"})
	for _, step := range copied.Steps {
		if step.Key == "open_pr" {
			step.Agent.Instruction = "Publish reviewed work."
		}
	}
	decode[gen.Workflow](w.t, w.e.do(http.MethodPut, "/workflows/"+copied.Id.String(), map[string]any{"name": copied.Name, "steps": copied.Steps, "rules": copied.Rules, "version": copied.Version}), http.StatusOK)
	decode[gen.Project](w.t, w.e.do(http.MethodPatch, "/projects/"+w.project.Id.String(), map[string]any{"workflow_id": copied.Id}), http.StatusOK)
}

func TestSchedulerReinspectsPictures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                       string
		refused, inspected, custom bool
		releases                   int
	}{
		{"release before publication", false, false, false, 1},
		{"release after inspection", false, true, false, 1},
		{"host refusal before publication", true, false, false, 0},
		{"host refusal after inspection", true, true, false, 0},
		{"custom workflow release before publication", false, false, true, 1},
		{"custom workflow release after inspection", false, true, true, 1},
		{"custom workflow host refusal before publication", true, false, true, 0},
		{"custom workflow host refusal after inspection", true, true, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hub, clk := newFakeHub(), newClock()
			env := newEnvOptions(t, publishingHub{hub}, clk.Now, nil, func(o *engine.Options) { o.AppURL = "https://app.example.org" })
			e := &schedEnv{env: env, hub: hub, clock: clk}
			w := walkerOn(t, e, false)
			if tc.custom {
				w.useCustomPublication()
			}
			w.agentStep("research", okResult("no_questions"))
			w.agentStep("plan", `{"outcome":"planned","branch":"feat/cursor","comment":"Plan ready.","description":"Show pagination.\nPR settings: {\"labels\":[]}"}`)
			w.respond(map[string]any{"outcome": "approve"})
			head, diff := strings.Repeat("a", 40), "v1:"+strings.Repeat("b", 64)
			finish := func(outcome, comment string) {
				t.Helper()
				data, err := json.Marshal(map[string]string{"outcome": outcome, "comment": comment})
				if err != nil {
					t.Fatal(err)
				}
				w.finishFrame(engine.RunFinished{ExitCode: new(0), Result: new(string(data)), DiffIdentity: &diff, CheckedHead: head, PushedCommit: &head, Pushed: new(outcome == "implemented"), BranchMoved: new(false)})
			}
			w.settle()
			finish("implemented", `PR public: {"summary":"Pagination","why":"Long lists","tests":"Passed","pictures":true}`)
			w.settle()
			finish("approved", "PR verified")
			w.settle()
			finish("approved", "Secure.")
			publish := func() wire.PublicationInput {
				t.Helper()
				w.settle()
				w.at("open_pr", "running")
				start := hub.lastStart(t)
				var input wire.PublicationInput
				if start.AgentType != wire.Publication || json.Unmarshal([]byte(start.Brief), &input) != nil {
					t.Fatalf("expected publisher, got %q", start.AgentType)
				}
				return input
			}
			inspect := func(note string) {
				t.Helper()
				in := publish()
				if in.Missing != "pictures" || in.PictureNote != "" || len(in.Attachments) != 0 {
					t.Fatalf("missing %q, note %q", in.Missing, in.PictureNote)
				}
				finish("agent_required", "pictures")
				w.settle()
				start := hub.lastStart(t)
				if !start.PublicationHelper || !start.PictureHelper || start.Push || start.Resume {
					t.Fatal("expected isolated picture helper")
				}
				finish("prepared", `{"attachments":[],"note":"`+note+`"}`)
			}
			if tc.inspected {
				inspect("old")
			}
			first := *e.runnerOfTask(w.task)
			if !tc.refused {
				e.disableRunner(first)
			} else {
				e.tickOnly()
				e.refuseHost(first, hub.lastStart(t).RunID)
			}
			second := e.runnerOf("r2", "second", 1, true)
			inspect("fresh")
			if in := publish(); in.Missing != "" || in.PictureNote != "fresh" || *e.runnerOfTask(w.task) != second || e.releasedNotes(w.task) != tc.releases {
				t.Fatalf("missing %q, note %q after move", in.Missing, in.PictureNote)
			}
		})
	}
}
