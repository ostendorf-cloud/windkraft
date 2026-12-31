// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type publishingHub struct{ *fakeHub }

func (publishingHub) CanPublish(uuid.UUID) bool { return true }

func TestSchedulerReinspectsPictures(t *testing.T) {
	t.Parallel()
	for _, point := range []string{"before publication", "after inspection"} {
		t.Run(point, func(t *testing.T) {
			t.Parallel()
			hub, clk := newFakeHub(), newClock()
			env := newEnvOptions(t, publishingHub{hub}, clk.Now, nil, func(o *engine.Options) { o.AppURL = "https://app.example.org" })
			e := &schedEnv{env: env, hub: hub, clock: clk}
			w := walkerOn(t, e, false)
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
			if point == "after inspection" {
				inspect("old")
			}
			e.disableRunner(*e.runnerOfTask(w.task))
			second := e.runnerOf("r2", "second", 1, true)
			inspect("fresh")
			if in := publish(); in.Missing != "" || in.PictureNote != "fresh" || *e.runnerOfTask(w.task) != second || e.releasedNotes(w.task) != 1 {
				t.Fatalf("missing %q, note %q after release", in.Missing, in.PictureNote)
			}
		})
	}
}
