// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/dbtest"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func (h *fakeHub) PreReview(_ uuid.UUID, _ string, req gen.RunnerPreReview) (gen.RunnerPreReviewFinished, bool) {
	if h.compare == nil {
		return gen.RunnerPreReviewFinished{Status: "indeterminate"}, true
	}
	return h.compare(req)
}

func pendingInspection(t *testing.T) (*walker, uuid.UUID) {
	t.Helper()
	e := newSchedEnv(t)
	runner := e.runnerWith("r1", true, capacity{"codex", "codex-a", 2})
	e.signIn(runner, "codex", "signed_in", "subscription")
	inspect := agentStep("inspect")
	inspect["agent"].(map[string]any)["independent"] = true
	inspect["outcomes"] = []map[string]any{{"key": "pass", "to": "done"}, {"key": "repair", "to": "ready"}}
	steps := []map[string]any{
		{"key": "ready", "name": "Ready", "type": "queue", "outcomes": []map[string]any{{"key": "go", "to": "next"}}},
		agentStep("implement"), inspect,
	}
	flow := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "Inspect", "steps": steps}), http.StatusCreated)
	project := e.project("inspect", flow.Id)
	task := e.started(project.Id)
	w := &walker{t: t, e: e, task: task.Id, project: project}
	w.settle()
	w.at("implement", "running")
	e.finishPushed(e.hub.lastStart(t).RunID, okResult("ok"), &firstCommit)
	e.put(flow.Id, func(b *gen.WorkflowReplace) { b.Steps[2].Outcomes[1].To = "implement" })
	pending := false
	e.hub.compare = func(gen.RunnerPreReview) (gen.RunnerPreReviewFinished, bool) {
		pending = true
		return gen.RunnerPreReviewFinished{}, false
	}
	e.tick()
	w.at("inspect", "waiting")
	if !pending {
		t.Fatal("comparison not enqueued")
	}
	return w, runner
}

func (w *walker) comparisonReply(r gen.RunnerPreReviewFinished) {
	w.t.Helper()
	w.e.hub.compare = func(req gen.RunnerPreReview) (gen.RunnerPreReviewFinished, bool) {
		r.CheckId, r.Lease, r.Type = req.CheckId, req.Lease, wire.TypePreReviewFinished
		r.TaskTip, r.TargetTip = firstCommit, secondCommit
		data, err := wire.Marshal(r)
		if err != nil {
			w.t.Fatal(err)
		}
		var got gen.RunnerPreReviewFinished
		if err = json.Unmarshal(data, &got); err != nil {
			w.t.Fatal(err)
		}
		return got, true
	}
}

func TestPreReviewQueue(t *testing.T) {
	t.Parallel()
	w, _ := pendingInspection(t)
	w.comparisonReply(gen.RunnerPreReviewFinished{Status: "confirmed", Conflicts: []string{"both.txt"}, Collisions: []gen.NumberCollision{{Number: "8", Path: "8_task.sql", CompetingPath: "8_live.sql"}}, Truncated: new(true)})
	w.e.tick()
	w.at("ready", "waiting")
	w.settle()
	w.at("implement", "running")
	start := w.e.hub.lastStart(t)
	for _, want := range []string{firstCommit, secondCommit, "both.txt", "8_live.sql", "sample"} {
		if !strings.Contains(start.Brief, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if len(w.e.hub.started()) != 2 || w.count("SELECT count(*) FROM comments WHERE task_id=$1 AND code='pre_review_return'", w.task) != 1 {
		t.Fatal("expected only one repair")
	}
}

func TestPreReviewFallback(t *testing.T) {
	for name, r := range map[string]gen.RunnerPreReviewFinished{
		"unavailable history": {Status: "indeterminate"},
		"clean":               {Status: "clean"},
		"empty path":          {Status: "confirmed", Conflicts: []string{""}},
		"empty pair":          {Status: "confirmed", Collisions: []gen.NumberCollision{{}}},
		"nondecimal":          {Status: "confirmed", Collisions: []gen.NumberCollision{{Number: "8a", Path: "8_task.sql", CompetingPath: "8_live.sql"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, _ := pendingInspection(t)
			w.comparisonReply(r)
			w.settle()
			w.at("inspect", "running")
			if w.count("SELECT count(*) FROM comments WHERE task_id=$1 AND code='pre_review_return'", w.task) != 0 || w.count("SELECT count(*) FROM task_step_counters WHERE task_id=$1 AND conflict_returns>0", w.task) != 0 {
				t.Fatal("automatic return recorded")
			}
		})
	}
}

func TestPreReviewRejectedLogin(t *testing.T) {
	t.Parallel()
	w, runner := pendingInspection(t)
	e := w.e
	flow := e.workflow("other", "build")
	_, start := e.running(e.project("other", flow.Id).Id)
	w.comparisonReply(gen.RunnerPreReviewFinished{Status: "clean"})
	ctx := t.Context()
	tx := e.holdTask(w.task)
	defer func() { _ = tx.Rollback(ctx) }()
	ticked := make(chan error, 1)
	go func() { ticked <- e.svc.Tick(ctx) }()
	dbtest.WaitForWaiter(t, tx)
	e.end(start.RunID, engine.RunFinished{SignedOut: true})
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-ticked; err != nil {
		t.Fatal(err)
	}
	w.at("inspect", "waiting")
	if e.count("SELECT count(*) FROM sessions WHERE task_id=$1", w.task) != 1 {
		t.Fatal("session allocated after rejection")
	}
	e.signIn(runner, "codex", "signed_in", "subscription")
	w.settle()
	w.at("inspect", "running")
}

func TestPreReviewConcurrentReplay(t *testing.T) {
	t.Parallel()
	w, _ := pendingInspection(t)
	e := w.e
	w.comparisonReply(gen.RunnerPreReviewFinished{Status: "confirmed", Conflicts: []string{"both.txt"}})
	ctx := t.Context()
	lock := e.holdTask(w.task)
	defer func() { _ = lock.Rollback(ctx) }()
	ticked, replayed := make(chan error, 1), make(chan error, 1)
	go func() { ticked <- e.svc.Tick(ctx) }()
	dbtest.WaitForWaiter(t, lock)
	go func() {
		replayed <- e.svc.Do(ctx, func(tx *engine.Tx) error {
			_, err := tx.Transition(ctx, w.task, engine.Command{Kind: engine.CmdPreReview, Outcome: "repair", Comment: firstCommit + " " + secondCommit + "\nboth.txt"})
			return err
		})
	}()
	e.waitForLocks(lock, 2)
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-ticked; err != nil {
		t.Fatal(err)
	}
	var pe *problem.Error
	if err := <-replayed; !errors.As(err, &pe) || pe.Code != gen.InvalidState {
		t.Fatalf("expected stale transition refusal, got %v", err)
	}
	if w.count("SELECT count(*) FROM comments WHERE task_id=$1 AND code='pre_review_return'", w.task) != 1 || w.count("SELECT count(*) FROM task_step_counters WHERE task_id=$1 AND conflict_returns=1", w.task) != 1 {
		t.Fatal("expected one transition")
	}
}
