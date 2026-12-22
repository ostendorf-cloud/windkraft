// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// An agent result that creates tasks locks its task and then takes the project
// with FOR SHARE. A publication that waits for that task must hold nothing the
// result needs, or one of the two dies in a deadlock.
func TestPublishDoesNotBlockAnAgentResult(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, project := e.taskFlow()
	id := e.task(project.Id, "new", "")
	e.target("next", id)

	ctx := t.Context()
	report, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = report.Rollback(ctx) }()
	if _, err := report.Exec(ctx, "SELECT id FROM tasks WHERE id = $1 FOR UPDATE", id); err != nil {
		t.Fatalf("lock the task: %v", err)
	}

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- e.do(http.MethodPost, "/projects/"+project.Id.String()+"/releases/1.0.0/publish", map[string]any{})
	}()
	// The publication now waits for the lock of the task.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := e.pool.QueryRow(ctx,
			"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'",
		).Scan(&waiting); err != nil {
			t.Fatalf("count the waiting: %v", err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the publication does not wait for the task")
		}
	}

	// The query of createAgentTask.
	if _, err := report.Exec(ctx, "SELECT id, archived FROM projects WHERE id = $1 FOR SHARE", project.Id); err != nil {
		t.Fatalf("share the project: %v", err)
	}
	if err := report.Commit(ctx); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if res := <-done; res.Code != http.StatusOK {
		t.Fatalf("publish: status %d: %s", res.Code, res.Body)
	}
	e.expectRelease("the locked task", id, "1.0.0", "")
}
