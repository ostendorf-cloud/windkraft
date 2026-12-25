// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// TestARunnerOutsideItsHoursStaysConnectedAndTakesNoWork gives a runner a window three days away
// and removes the hours again.
func TestARunnerOutsideItsHoursStaysConnectedAndTakesNoWork(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "gate_ok", Result: questionsResult, NoCommit: true})

	write := func(hours any) gen.Runner {
		t.Helper()
		status, data := w.do(http.MethodPut, "/runners/"+w.runner.Id.String(), map[string]any{
			"name": "local", "enabled": true, "read_access": true, "hours": hours,
			"capacity": []map[string]any{{"agent_type": string(w.program), "slots": 1}},
		})
		if status != http.StatusOK {
			t.Fatalf("write the runner = %d: %s", status, data)
		}
		var out gen.Runner
		mustJSON(t, data, &out)
		return out
	}
	day := strings.ToLower(time.Now().UTC().AddDate(0, 0, 3).Weekday().String()[:3])
	if got := write(map[string]any{"time_zone": "UTC", "windows": []map[string]any{{"days": []string{day}, "from": "12:00", "to": "13:00"}}}); got.OutsideHoursUntil == nil {
		t.Fatal("the runner is not outside its hours")
	}
	task := w.newTask("Waiting for the window")
	w.waitAt(task.Id, "research", "waiting")
	// A few ticks of the scheduler.
	time.Sleep(time.Second)
	if got := w.task(task.Id); statusOf(got) != "waiting" || !got.WaitsForPausedRunner || w.starts() != 0 {
		t.Fatalf("outside the hours: %+v, starts %d", got, w.starts())
	}
	if got := get[gen.Runner](w, "/runners/"+w.runner.Id.String()); !got.Connected || !got.Enabled {
		t.Fatalf("runner outside its hours: connected %v, enabled %v", got.Connected, got.Enabled)
	}

	write(nil)
	w.eventually("the agent has started", func() bool { return w.starts() == 1 })
}
