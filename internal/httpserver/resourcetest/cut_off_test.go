// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

const (
	cutOffHeading = "# Your earlier run was cut off"
	cutOffHere    = "may still be in the worktree"
	cutOffAway    = "It ran on another runner"
)

// cutOffRun starts the first run of a task on the step build, which has a time
// limit of 90 seconds. The step test after it can send the task back.
func cutOffRun(t *testing.T) (*schedEnv, gen.Task, engine.RunStart, uuid.UUID) {
	t.Helper()
	e := newSchedEnv(t)
	build, check := agentStep("build"), agentStep("test")
	build["agent"] = map[string]any{"instruction": "Do it.", "timeout_seconds": 90}
	check["outcomes"] = []map[string]any{{"key": "ok", "to": "next"}, {"key": "back", "to": "build"}}
	w := decode[gen.Workflow](t, e.do(http.MethodPost, "/workflows", map[string]any{"name": "flow", "steps": []map[string]any{build, check}}), http.StatusCreated)
	project := e.project("shop", w.Id)
	runner := e.runnerOf("r1", "personal", 4, true)
	task, start := e.running(project.Id)
	return e, task, start, runner
}

func (e *schedEnv) end(run uuid.UUID, finished engine.RunFinished) {
	e.t.Helper()
	if err := e.run(finished, run); err != nil {
		e.t.Fatalf("RunFinished: %v", err)
	}
}

// next ticks and returns the start of the run that followed the run.
func (e *schedEnv) next(after engine.RunStart) engine.RunStart {
	e.t.Helper()
	e.tick()
	start := e.hub.lastStart(e.t)
	if start.RunID == after.RunID {
		e.t.Fatal("no further run was started")
	}
	return start
}

// twoTimeouts lets the run and its repeat run into the time limit.
func (e *schedEnv) twoTimeouts(task uuid.UUID, start engine.RunStart) engine.RunStart {
	e.t.Helper()
	e.end(start.RunID, engine.RunFinished{TimedOut: true})
	second := e.next(start)
	e.end(second.RunID, engine.RunFinished{TimedOut: true})
	e.needsAttention(task, "run_failed")
	return second
}

// wantCutOff checks the note of the brief: cutOffHere, cutOffAway or "" for none.
func wantCutOff(t *testing.T, brief, want string) {
	t.Helper()
	if want == "" {
		if strings.Contains(brief, cutOffHeading) {
			t.Errorf("the brief says that a run was cut off:\n%s", brief)
		}
		return
	}
	if !strings.Contains(brief, cutOffHeading) || !strings.Contains(brief, want) {
		t.Errorf("the brief lacks the note with %q:\n%s", want, brief)
	}
}

func TestTheBriefAfterATimeoutSaysThatTheRunWasCutOff(t *testing.T) {
	t.Parallel()
	e, _, first, _ := cutOffRun(t)
	wantCutOff(t, first.Brief, "")

	e.end(first.RunID, engine.RunFinished{TimedOut: true})
	second := e.next(first)
	wantCutOff(t, second.Brief, cutOffHere)
	for _, start := range []engine.RunStart{first, second} {
		if start.TimeoutSeconds != 90 || !strings.Contains(start.Brief, "\nTime limit of this run: 90 seconds. ") {
			t.Errorf("limit of the start frame = %d, the brief says:\n%s", start.TimeoutSeconds, start.Brief)
		}
	}
}

// afterTheStepFinished ends the step build with a result and lets the step test
// send the task back to it. afterFirst, when set, runs after the first run ended.
func afterTheStepFinished(afterFirst func(e *schedEnv, first engine.RunStart)) func(*schedEnv, uuid.UUID, uuid.UUID, engine.RunStart) engine.RunStart {
	return func(e *schedEnv, _, _ uuid.UUID, first engine.RunStart) engine.RunStart {
		e.end(first.RunID, engine.RunFinished{TimedOut: true})
		if afterFirst != nil {
			afterFirst(e, first)
		}
		second := e.next(first)
		e.finishRun(second.RunID, okResult("ok"))
		check := e.next(second)
		e.finishRun(check.RunID, okResult("back"))
		again := e.next(check)
		if again.StepKey != "build" {
			e.t.Fatalf("the run is of the step %s, want build", again.StepKey)
		}
		return again
	}
}

func TestTheNoteOfACutOffRunOnLaterRuns(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		// then leads from the first run, which is still live, to the run to check.
		then func(e *schedEnv, task, runner uuid.UUID, first engine.RunStart) engine.RunStart
		want string
	}{
		"after a second timeout and a retry": {
			then: func(e *schedEnv, task, _ uuid.UUID, first engine.RunStart) engine.RunStart {
				second := e.twoTimeouts(task, first)
				e.do(http.MethodPost, "/tasks/"+task.String()+"/retry", nil)
				return e.next(second)
			},
			want: cutOffHere,
		},
		"after a lost run": {
			then: func(e *schedEnv, _, _ uuid.UUID, first engine.RunStart) engine.RunStart {
				e.end(first.RunID, engine.RunFinished{TimedOut: true})
				second := e.next(first)
				shutdown := "the runner shut down"
				e.end(second.RunID, engine.RunFinished{Interrupted: true, Error: &shutdown})
				return e.next(second)
			},
			want: cutOffHere,
		},
		"after a usage limit": {
			then: func(e *schedEnv, _, _ uuid.UUID, first engine.RunStart) engine.RunStart {
				e.end(first.RunID, engine.RunFinished{TimedOut: true})
				second := e.next(first)
				e.end(second.RunID, engine.RunFinished{UsageLimit: true})
				e.clock.Advance(2 * time.Hour)
				return e.next(second)
			},
			want: cutOffHere,
		},
		"in a new session": {
			then: func(e *schedEnv, _, runner uuid.UUID, first engine.RunStart) engine.RunStart {
				e.end(first.RunID, engine.RunFinished{TimedOut: true})
				e.putAccount(runner, "claude", "other")
				e.exec("UPDATE provider_accounts SET billing = 'subscription' WHERE name = 'other'")
				second := e.next(first)
				if second.SessionID == first.SessionID || second.Resume {
					e.t.Errorf("the run continues the session %s", first.SessionID)
				}
				return second
			},
			want: cutOffHere,
		},
		"on another runner": {
			then: func(e *schedEnv, task, _ uuid.UUID, first engine.RunStart) engine.RunStart {
				second := e.twoTimeouts(task, first)
				other := e.runnerOf("r2", "personal", 4, true)
				e.do(http.MethodPost, "/tasks/"+task.String()+"/rebind", map[string]any{"runner_id": other})
				return e.next(second)
			},
			want: cutOffAway,
		},
		"not after a run with an exit code": {
			then: func(e *schedEnv, _, _ uuid.UUID, first engine.RunStart) engine.RunStart {
				one := 1
				e.end(first.RunID, engine.RunFinished{ExitCode: &one})
				return e.next(first)
			},
		},
		"not after the step finished with a result": {
			then: afterTheStepFinished(nil),
		},
		// The first run is stamped later than every run after it.
		"not after the step finished with a result, after the clock stepped back": {
			then: afterTheStepFinished(func(e *schedEnv, first engine.RunStart) {
				e.exec("UPDATE runs SET created_at = created_at + interval '1 hour' WHERE id = $1", first.RunID)
			}),
		},
		"not in another step": {
			then: func(e *schedEnv, task, _ uuid.UUID, first engine.RunStart) engine.RunStart {
				second := e.twoTimeouts(task, first)
				e.do(http.MethodPost, "/tasks/"+task.String()+"/move", map[string]any{"step_key": "test"})
				check := e.next(second)
				if check.StepKey != "test" {
					e.t.Fatalf("the run is of the step %s, want test", check.StepKey)
				}
				return check
			},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, task, first, runner := cutOffRun(t)
			wantCutOff(t, tc.then(e, task.Id, runner, first).Brief, tc.want)
		})
	}
}
