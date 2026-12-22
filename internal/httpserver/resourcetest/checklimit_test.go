// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestCheckThatWaitedForTheLimitIsNotOverdue(t *testing.T) {
	t.Parallel()
	e := newSchedEnv(t)
	steps := []map[string]any{
		agentStep("build"),
		{
			"key": "ci", "name": "CI", "type": "check", "check": map[string]any{"action": "wait_for_ci", "timeout_seconds": 600},
			"outcomes": []map[string]any{{"key": "ok", "to": "next"}, {"key": "failed", "to": "build"}},
		},
	}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "c", "steps": steps}), http.StatusCreated)
	project := e.project("shop", w.Id)
	e.runnerOf("r1", "a", 1, true)
	task := e.started(project.Id)
	e.tick()
	e.finishRun(e.hub.lastStart(t).RunID, `{"outcome":"ok","comment":"Done.","pull_request_url":"https://github.com/example/shop/pull/7"}`)
	e.tick()
	if got := e.getTask(task.Id); got.CheckLimitedUntil != nil {
		t.Fatalf("check_limited_until = %v before any wait", got.CheckLimitedUntil)
	}

	until := time.Now().Add(time.Hour).Truncate(time.Second)
	e.exec("UPDATE checks SET limited_until = $1, limit_waited_seconds = 3600, created_at = now() - make_interval(secs => $2::int)",
		until, int32((10*time.Minute+engine.CheckMargin+time.Minute)/time.Second))
	e.tick()
	got := e.getTask(task.Id)
	if _, status := e.state(task.Id); status != "checking" || got.CheckLimitedUntil == nil || !got.CheckLimitedUntil.Equal(until) {
		t.Fatalf("a check that waited: %s, %v", status, got.CheckLimitedUntil)
	}

	e.exec("UPDATE checks SET limited_until = now() - interval '1 second'")
	if got := e.getTask(task.Id); got.CheckLimitedUntil != nil {
		t.Errorf("check_limited_until = %v after the wait", got.CheckLimitedUntil)
	}

	e.exec("UPDATE checks SET limit_waited_seconds = 0")
	e.tick()
	if got := e.getTask(task.Id); got.State != gen.TaskState("needs_attention") || *got.AttentionReason != gen.AttentionReason("check_timeout") {
		t.Errorf("a check that did not wait: %+v", got)
	}
}
