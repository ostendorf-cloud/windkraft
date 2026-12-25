// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

var (
	firstCommit  = strings.Repeat("a1", 20)
	secondCommit = strings.Repeat("b2", 32) // SHA-256
)

// finishPushed ends a run whose branch is on the remote and names the commit there.
func (e *schedEnv) finishPushed(run uuid.UUID, result string, commit *string) {
	e.t.Helper()
	zero, pushed := 0, true
	if err := e.run(engine.RunFinished{ExitCode: &zero, Result: &result, Pushed: &pushed, PushedCommit: commit}, run); err != nil {
		e.t.Fatalf("RunFinished: %v", err)
	}
}

func (e *schedEnv) storedCommit(task uuid.UUID) string {
	e.t.Helper()
	var commit string
	if err := e.pool.QueryRow(e.t.Context(), "SELECT coalesce(pushed_commit, '') FROM tasks WHERE id = $1", task).Scan(&commit); err != nil {
		e.t.Fatalf("pushed commit of the task: %v", err)
	}
	return commit
}

func TestTheHandoverOfANewTaskIsEmpty(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task := e.newTask(project.Id, "Add invoices")
	for _, h := range []gen.TaskHandover{task.Handover, e.getTask(task.Id).Handover} {
		if h.RunnerId != nil || h.Lease == nil || h.LastStep != nil || h.PushedCommit != nil || h.Usage != nil ||
			h.PullRequestUrl != nil || h.ReleaseUrl != nil || h.DeploymentUrl != nil || h.Rules != nil {
			t.Errorf("handover = %+v", h)
		}
	}
	body := e.do(http.MethodGet, "/tasks/"+task.Id.String(), nil).Body.String()
	for _, field := range []string{"runner_id", "lease", "last_step", "pushed_commit", "usage", "pull_request_url", "release_url", "deployment_url", "rules"} {
		if _, after, ok := strings.Cut(body, `"handover":{`); !ok || !strings.Contains(after, `"`+field+`":`) {
			t.Errorf("handover lacks %s: %s", field, body)
		}
	}
}

func TestTheHandoverNamesTheLastFinishedRun(t *testing.T) {
	t.Parallel()
	e, project, runner := reportsEnv(t)
	task, start := e.running(project.Id)
	e.exec(`UPDATE runs SET usage_requests = 2, usage_costed_requests = 2, usage_input_tokens = 100, usage_output_tokens = 50,
		usage_cache_read_tokens = 10, usage_cache_creation_tokens = 20, usage_cost_micros = 1500000 WHERE id = $1`, start.RunID)
	e.finishPushed(start.RunID, okResult("no_questions"), &firstCommit)

	got := e.getTask(task.Id)
	h := got.Handover
	if h.RunnerId == nil || *h.RunnerId != runner || h.Lease == nil || *h.Lease != start.Lease {
		t.Errorf("responsibility = %v %v, want %s %d", h.RunnerId, h.Lease, runner, start.Lease)
	}
	if h.LastStep == nil || h.LastStep.Key != start.StepKey || h.LastStep.Name == "" || h.LastStep.FinishedAt.IsZero() {
		t.Fatalf("last step = %+v", h.LastStep)
	}
	if h.PushedCommit == nil || *h.PushedCommit != firstCommit {
		t.Errorf("pushed commit = %v", h.PushedCommit)
	}
	usage := decode[gen.TaskUsage](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/usage", nil), http.StatusOK)
	if h.Usage == nil || !reflect.DeepEqual(*h.Usage, usage.Total) || h.Usage.CostUsd != 1.5 {
		t.Errorf("usage = %+v, want %+v", h.Usage, usage.Total)
	}
	if h.Rules == nil || h.Rules.WorkflowId == nil || *h.Rules.WorkflowId != got.WorkflowId || h.Rules.WorkflowRevision == nil ||
		*h.Rules.WorkflowRevision != got.WorkflowRevision || h.Rules.RulesHash == nil {
		t.Errorf("rules = %+v", h.Rules)
	}

	// A later failed run changes neither the step nor the rules, and an opinion run is no step.
	e.exec(`INSERT INTO runs (session_id, attempt, state, started_at, ended_at, release, rules_hash)
		SELECT session_id, attempt + 1, 'failed', now() + interval '1 hour', now() + interval '1 hour', 'other', 'other' FROM runs WHERE id = $1`, start.RunID)
	decode[gen.OpinionRound](t, e.do(http.MethodPost, "/tasks/"+task.Id.String()+"/opinions",
		map[string]any{"models": modelChoices("alpha", "beta")}), http.StatusCreated)
	e.tick()
	opinion := e.hub.lastStart(t)
	if opinion.OpinionJobID == uuid.Nil {
		t.Fatalf("no opinion run: %+v", opinion)
	}
	e.finishRun(opinion.RunID, opinionText("Yes."))
	after := e.getTask(task.Id).Handover
	if after.LastStep == nil || *after.LastStep != *h.LastStep || after.Rules == nil || after.Rules.RulesHash == nil || *after.Rules.RulesHash != *h.Rules.RulesHash {
		t.Errorf("after a failed run: step %+v, rules %+v", after.LastStep, after.Rules)
	}
	usage = decode[gen.TaskUsage](t, e.do(http.MethodGet, "/tasks/"+task.Id.String()+"/usage", nil), http.StatusOK)
	if after.Usage == nil || !reflect.DeepEqual(*after.Usage, usage.Total) || usage.Total.Runs != 3 {
		t.Errorf("usage with the opinion run = %+v, want %+v", after.Usage, usage.Total)
	}
}

func TestAFailedRunReportsThePushedCommit(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task, start := e.running(project.Id)
	exit, pushed := 1, true
	if err := e.run(engine.RunFinished{ExitCode: &exit, Pushed: &pushed, PushedCommit: &secondCommit}, start.RunID); err != nil {
		t.Fatalf("RunFinished: %v", err)
	}
	h := e.getTask(task.Id).Handover
	if h.PushedCommit == nil || *h.PushedCommit != secondCommit || h.LastStep != nil || h.Rules != nil {
		t.Errorf("handover = %+v", h)
	}
}

func TestThePushedCommitFollowsTheReportsOfTheCurrentLease(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		report *string
		stale  bool
		want   string
	}{
		"a new commit": {report: &secondCommit, want: secondCommit},
		"no commit":    {want: firstCommit},
		"not a commit": {report: ptr("HEAD"), want: firstCommit},
		"an old lease": {report: &secondCommit, stale: true, want: firstCommit},
		"a short ID":   {report: ptr("abc123"), want: firstCommit},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, project, _ := reportsEnv(t)
			task, start := e.running(project.Id)
			e.exec("UPDATE tasks SET branch_pushed = true, pushed_commit = $2 WHERE id = $1", task.Id, firstCommit)
			if tt.stale {
				e.exec("UPDATE tasks SET lease = lease + 1 WHERE id = $1", task.Id)
			}
			zero := 0
			// The lease of the run is the one of its start frame.
			if err := e.svc.Reports().RunFinished(t.Context(), start.RunID, engine.RunFinished{
				Lease: start.Lease, ExitCode: &zero, Result: ptr(okResult("no_questions")), PushedCommit: tt.report,
			}); err != nil {
				t.Fatalf("RunFinished: %v", err)
			}
			if got := e.storedCommit(task.Id); got != tt.want {
				t.Errorf("commit = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestThePushedCommitShowsOnlyForAPushedBranchAndARenameClearsIt(t *testing.T) {
	t.Parallel()
	e, project, _ := reportsEnv(t)
	task := e.newTask(project.Id, "Add invoices")
	e.exec("UPDATE tasks SET pushed_commit = $2 WHERE id = $1", task.Id, firstCommit)
	if got := e.getTask(task.Id).Handover.PushedCommit; got != nil {
		t.Errorf("pushed commit of a branch that is not pushed = %v", *got)
	}
	decode[gen.Task](t, e.do(http.MethodPatch, "/tasks/"+task.Id.String(), map[string]any{"branch": "feat/invoices"}), http.StatusOK)
	if got := e.storedCommit(task.Id); got != "" {
		t.Errorf("commit after a rename = %q", got)
	}
}
