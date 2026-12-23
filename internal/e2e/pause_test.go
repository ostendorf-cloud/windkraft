// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// TestAPausedRunnerFinishesItsRunAndGoesOnAfterTheResume pauses a runner during a run, switches it
// off once nothing is left and starts it again with the resume.
func TestAPausedRunnerFinishesItsRunAndGoesOnAfterTheResume(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "gate_ok", Result: questionsResult, NoCommit: true}, ok(questionsResult))
	running := w.newTask("Running")
	w.eventually("the agent has taken its entry", func() bool { return w.starts() == 1 })

	enable := func(enabled bool) gen.Runner {
		t.Helper()
		status, data := w.do(http.MethodPut, "/runners/"+w.runner.Id.String(), map[string]any{
			"name": "local", "enabled": enabled, "read_access": true,
			"capacity": []map[string]any{{"agent_type": string(w.program), "slots": 1}},
		})
		if status != http.StatusOK {
			t.Fatalf("switch the runner = %d: %s", status, data)
		}
		var out gen.Runner
		mustJSON(t, data, &out)
		return out
	}
	if got := enable(false); got.LiveRuns != 1 {
		t.Errorf("live runs after the pause = %d, want 1", got.LiveRuns)
	}
	waiting := w.newTask("Waiting")
	w.waitAt(waiting.Id, "research", "waiting")

	if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.waitAt(running.Id, "answers", "waiting_for_person")
	w.eventually("no work left", func() bool {
		got := get[gen.Runner](w, "/runners/"+w.runner.Id.String())
		return got.LiveRuns == 0 && got.LiveChecks == 0
	})
	if got := w.task(waiting.Id); statusOf(got) != "waiting" || !got.WaitsForPausedRunner || w.starts() != 1 {
		t.Fatalf("during the pause: %+v, starts %d", got, w.starts())
	}

	w.stopRunner()
	enable(true)
	w.startRunner(w.token)
	w.waitConnected(true)
	w.waitAt(waiting.Id, "answers", "waiting_for_person")
}
