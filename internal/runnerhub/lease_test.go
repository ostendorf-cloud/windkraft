// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestStartFrameCarriesTheLeaseThePushFlagAndThePushRule(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "starting")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	e.waitReady()

	err := e.hub.StartRun(t.Context(), e.runnerID, engine.RunStart{
		RunID: s.RunID, Lease: 7, Push: true, SessionID: s.SessionID, TaskID: s.TaskID, TaskNumber: s.Number, Branch: "windkraft/1", StepKey: "implement",
		PushRule:      gen.PushRule{RequireSignoff: true, RequireSignature: false, BlockedPaths: []string{"secrets/", "*.pem"}},
		RepositoryURL: "https://github.com/o/r", DefaultBranch: "main", AgentType: "claude", Model: "m",
		Brief: "do it", TimeoutSeconds: 60, Cols: 200, Rows: 50,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	start := expect[*wire.Start](c)
	if start.Lease != 7 || !start.Push || !start.PushRule.RequireSignoff || start.PushRule.RequireSignature {
		t.Errorf("start = %+v", start)
	}
	if got := strings.Join(start.PushRule.BlockedPaths, ","); got != "secrets/,*.pem" {
		t.Errorf("blocked paths = %q", got)
	}
	if err := start.Validate(wire.Policy{}); err != nil {
		t.Errorf("the frame is not valid for a runner: %v", err)
	}

	// A step that does not push and a project without a rule: the lists are never null.
	other := uuid.New()
	err = e.hub.StartRun(t.Context(), e.runnerID, engine.RunStart{
		RunID: other, Lease: 1, SessionID: uuid.New(), TaskID: s.TaskID, TaskNumber: s.Number, Branch: "windkraft/1", StepKey: "plan",
		RepositoryURL: "https://github.com/o/r", DefaultBranch: "main", AgentType: "claude", Model: "m",
		Brief: "plan it", TimeoutSeconds: 60, Cols: 200, Rows: 50,
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	plain := expect[*wire.Start](c)
	if plain.Push || plain.PushRule.BlockedPaths == nil || plain.PushRule.Active() {
		t.Errorf("start = %+v", plain)
	}
}

func TestStartedAndFinishedCarryTheLeaseToTheEngine(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "starting")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	c.sendJSON(wire.Started{Type: wire.TypeStarted, RunID: s.RunID, Lease: 4})
	if got := recv(t, e.reports.startedLease, "RunStarted"); got.RunID != s.RunID || got.Lease != 4 {
		t.Errorf("RunStarted = %+v", got)
	}
	pushed := true
	c.sendJSON(wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, Lease: 4, Pushed: &pushed})
	got := recv(t, e.reports.finished, "RunFinished")
	if got.Info.Lease != 4 || got.Info.Pushed == nil || !*got.Info.Pushed {
		t.Errorf("RunFinished = %+v", got)
	}
}

func TestCheckFrameCarriesTheLeaseAndTheAnswerComesBack(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	check := e.queryID(`INSERT INTO checks (task_id, runner_id, step_key, action, timeout_seconds) VALUES ($1, $2, 'ci', 'wait_for_ci', 60) RETURNING id`, s.TaskID, e.runnerID)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	err := e.hub.StartCheck(t.Context(), e.runnerID, engine.CheckStart{
		CheckID: check, TaskID: s.TaskID, Lease: 3, Action: "wait_for_ci",
		RepositoryURL: "https://github.com/o/r", PullRequestURL: "https://github.com/o/r/pull/1", TimeoutSeconds: 60,
	})
	if err != nil {
		t.Fatalf("StartCheck: %v", err)
	}
	if got := expect[*wire.Check](c); got.Lease != 3 {
		t.Errorf("check = %+v", got)
	}
	c.sendJSON(wire.CheckFinished{Type: wire.TypeCheckFinished, CheckID: check, Lease: 3, Outcome: wire.OutcomeOK})
	if got := recv(t, e.reports.checksFinished, "CheckFinished"); got.Lease != 3 {
		t.Errorf("CheckFinished = %+v", got)
	}
}

func TestConfirmIsAnsweredByTheEngine(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	id := uuid.New()
	ask := wire.Confirm{Type: wire.TypeConfirm, ConfirmID: id, TaskID: s.TaskID, Lease: 5, Effect: wire.EffectPush, RunID: &s.RunID, Branch: "fix/test", Commit: strings.Repeat("a", 40)}

	// The engine says no: the runner gets the reason.
	c.sendJSON(ask)
	call := recv(t, e.reports.confirms, "Confirm")
	if call.Intent.RunID == nil || *call.Intent.RunID != s.RunID || call.Intent.Branch != ask.Branch || call.Intent.Commit != ask.Commit || call.RunnerID != e.runnerID || call.TaskID != s.TaskID || call.Lease != 5 || call.Effect != wire.EffectPush {
		t.Errorf("Confirm = %+v", call)
	}
	no := expect[*wire.Confirmed](c)
	if no.ConfirmID != id || no.OK || no.Reason == "" {
		t.Errorf("answer = %+v", no)
	}

	// The engine says yes.
	e.reports.setConfirmAnswer(true)
	ask.Effect = wire.EffectMerge
	c.sendJSON(ask)
	recv(t, e.reports.confirms, "Confirm")
	if yes := expect[*wire.Confirmed](c); yes.ConfirmID != id || !yes.OK {
		t.Errorf("answer = %+v", yes)
	}
}

func TestConfirmThatIsNotValidIsAnsweredWithNoAndNeverAsksTheEngine(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	e.reports.setConfirmAnswer(true)

	id := uuid.New()
	c.sendJSON(wire.Confirm{Type: wire.TypeConfirm, ConfirmID: id, TaskID: s.TaskID, Lease: 5, Effect: "delete"})
	got := expect[*wire.Confirmed](c)
	if got.ConfirmID != id || got.OK || got.Reason == "" {
		t.Errorf("answer = %+v", got)
	}
	noRecv(t, e.reports.confirms, "a Confirm call for an invalid frame")
}

func TestRunnerOfTheOldProtocolIsToldToUpdate(t *testing.T) {
	e := newEnv(t)
	c, _, err := e.dial(e.token)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	c.sendJSON(wire.Hello{Type: wire.TypeHello, Protocol: 4, Version: "0.5.0"})
	code, reason := c.closeFrame()
	if code != wire.CloseProtocol {
		t.Errorf("close code = %d, want %d", code, wire.CloseProtocol)
	}
	// The upgrade page quotes this reason.
	want := fmt.Sprintf("protocol 4 is not supported, this server needs %d: update the runner", wire.Protocol)
	if reason != want {
		t.Errorf("reason = %q, want %q", reason, want)
	}
}

func TestPreReviewRequiresTheSameLease(t *testing.T) {
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1", Features: []string{wire.TypePreReview}})
	recv(t, e.reports.hellos, "hello")
	e.waitReady()
	req := gen.RunnerPreReview{Type: wire.TypePreReview, CheckId: uuid.New(), TaskId: uuid.New(), Lease: 4, TimeoutSeconds: 60}
	poll := func() (gen.RunnerPreReviewFinished, bool) { return e.hub.PreReview(e.runnerID, "entry", req) }
	if _, ready := poll(); ready {
		t.Fatal("unexpected comparison")
	}
	if got := expect[*gen.RunnerPreReview](c); *got != req {
		t.Fatal(got)
	}
	c.sendJSON(gen.RunnerPreReviewFinished{Type: wire.TypePreReviewFinished, Lease: 3, CheckId: req.CheckId, Status: "clean"})
	c.sendJSON(gen.RunnerPreReviewFinished{Type: wire.TypePreReviewFinished, Lease: 4, CheckId: req.CheckId, Status: "confirmed"})
	for range 500 {
		if result, ready := poll(); ready {
			if result.Status != "confirmed" || result.Lease != 4 {
				t.Fatal(result)
			}
			return
		}
		select {
		case <-t.Context().Done():
			t.Fatal("no reply")
		case <-time.After(time.Millisecond):
		}
	}
	t.Fatal("no comparison received")
}

func TestPreReviewTimeout(t *testing.T) {
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1", Features: []string{wire.TypePreReview}})
	recv(t, e.reports.hellos, "hello")
	e.waitReady()
	req := gen.RunnerPreReview{Type: wire.TypePreReview, CheckId: uuid.New(), TaskId: uuid.New(), TimeoutSeconds: 5}
	e.hub.PreReview(e.runnerID, "entry", req)
	expect[*gen.RunnerPreReview](c)
	e.clock.Advance(6 * time.Second)
	if r, ready := e.hub.PreReview(e.runnerID, "entry", req); !ready || r.Status != "indeterminate" {
		t.Fatal(r, ready)
	}
	if cancel := expect[*wire.CheckCancel](c); cancel.CheckID != req.CheckId {
		t.Fatal(cancel)
	}
}

func TestPreReviewDiscardsAChangedEntry(t *testing.T) {
	e := newEnv(t)
	c, _ := e.connect(wire.Hello{Version: "1", Features: []string{wire.TypePreReview}})
	recv(t, e.reports.hellos, "hello")
	e.waitReady()
	req := gen.RunnerPreReview{Type: wire.TypePreReview, CheckId: uuid.New(), TaskId: uuid.New(), TimeoutSeconds: 60}
	e.hub.PreReview(e.runnerID, "old", req)
	first := expect[*gen.RunnerPreReview](c)
	req.CheckId = uuid.New()
	req.Branch = "another"
	if _, ready := e.hub.PreReview(e.runnerID, "new", req); ready {
		t.Fatal("old comparison reused")
	}
	if got := expect[*wire.CheckCancel](c); got.CheckID != first.CheckId {
		t.Fatal(got)
	}
	if got := expect[*gen.RunnerPreReview](c); *got != req {
		t.Fatal(got)
	}
}

func TestPreReviewUnsupported(t *testing.T) {
	e := newEnv(t)
	e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	e.waitReady()
	if r, ready := e.hub.PreReview(e.runnerID, "entry", gen.RunnerPreReview{TaskId: uuid.New()}); !ready || r.Status != "indeterminate" {
		t.Fatal("older runner blocked")
	}
}

func TestPreReviewReconnect(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	hello := wire.Hello{Version: "1", Features: []string{wire.TypePreReview}}
	c, _ := e.connect(hello)
	recv(t, e.reports.hellos, "hello")
	e.waitReady()
	req := gen.RunnerPreReview{Type: wire.TypePreReview, CheckId: uuid.New(), TaskId: uuid.New(), TimeoutSeconds: 60}
	poll := func() (gen.RunnerPreReviewFinished, bool) { return e.hub.PreReview(e.runnerID, "entry", req) }
	poll()
	old := expect[*gen.RunnerPreReview](c)
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")
	c, _ = e.connect(hello)
	recv(t, e.reports.hellos, "hello")
	e.waitReady()
	req.CheckId = uuid.New()
	if _, ready := poll(); ready {
		t.Fatal("old comparison survived reconnect")
	}
	fresh := expect[*gen.RunnerPreReview](c)
	if fresh.CheckId != req.CheckId {
		t.Fatal(fresh)
	}
	c.sendJSON(gen.RunnerPreReviewFinished{Type: wire.TypePreReviewFinished, CheckId: old.CheckId, Status: "confirmed", Conflicts: []string{"stale"}})
	c.sendJSON(gen.RunnerPreReviewFinished{Type: wire.TypePreReviewFinished, CheckId: fresh.CheckId, Status: "clean"})
	for range 500 {
		if r, ready := poll(); ready {
			if r.Status != "clean" || r.CheckId != fresh.CheckId {
				t.Fatal(r)
			}
			return
		}
		<-time.After(time.Millisecond)
	}
	t.Fatal("no fresh comparison")
}

func TestTokenWarningRejectsStaleLeaseAndKeepsFirstCrossing(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	e.exec("UPDATE runs SET run_warning_tokens=20 WHERE id=$1", s.RunID)
	e.exec("UPDATE tasks SET current_run_id=$1, lease=4 WHERE id=$2", s.RunID, s.TaskID)
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	for _, w := range []struct{ lease, used int64 }{{3, 25}, {4, 19}, {4, 26}, {4, 30}} {
		c.sendJSON(wire.TokenWarning{Type: wire.TypeTokenWarning, RunID: s.RunID, Lease: w.lease, Used: w.used})
	}
	c.sendJSON(wire.Started{Type: wire.TypeStarted, RunID: s.RunID, Lease: 4})
	recv(t, e.reports.startedLease, "after warnings")
	got := e.sessionRun(s)
	if got.WarningTokensUsed == nil || *got.WarningTokensUsed != 26 || got.WarningReached == nil || !*got.WarningReached {
		t.Fatalf("missing first warning: %+v", got)
	}
}

func TestPublicationRequiresAnExactCommit(t *testing.T) {
	id := uuid.New()
	ask := wire.Confirm{Type: wire.TypeConfirm, ConfirmID: uuid.New(), TaskID: uuid.New(), Lease: 1, Effect: wire.EffectPublish, RunID: &id, Branch: "fix/test"}
	if ask.Validate() == nil {
		t.Fatal("confirmed publication without a tip")
	}
	ask.Commit = strings.Repeat("a", 40)
	if err := ask.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestPublicationReconnectAfterWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	hello := wire.Hello{Version: "1", Features: []string{wire.FeaturePublication}}
	c, _ := e.connect(hello)
	recv(t, e.reports.hellos, "hello")
	ask := wire.Confirm{Type: wire.TypeConfirm, ConfirmID: uuid.New(), TaskID: s.TaskID, Lease: 4, Effect: wire.EffectPublish, RunID: &s.RunID, Branch: "fix/test", Commit: strings.Repeat("a", 40)}
	for _, lease := range []int64{4, 5} {
		ask.Lease, ask.ConfirmID = lease, uuid.New()
		e.reports.setConfirmAnswer(lease == 5)
		c.sendJSON(ask)
		call := recv(t, e.reports.confirms, "Confirm")
		if call.Effect != wire.EffectPublish || call.Lease != lease || call.Intent.Commit != ask.Commit {
			t.Fatalf("publication intent changed: %+v", call)
		}
		if answer := expect[*wire.Confirmed](c); answer.ConfirmID != ask.ConfirmID || answer.OK != (lease == 5) {
			t.Fatalf("answer for lease %d = %+v", lease, answer)
		}
	}

	// GitHub accepted the write before the connection dropped.
	_ = c.ws.CloseNow()
	recv(t, e.reports.disconnected, "disconnect")
	hello.Runs = []wire.RunReport{{RunID: s.RunID, State: wire.RunFinished}}
	c, _ = e.connect(hello)
	recv(t, e.reports.hellos, "second hello")
	result := `{"outcome":"opened","pull_request_url":"https://github.com/example/shop/pull/7"}`
	fin := wire.Finished{Type: wire.TypeFinished, RunID: s.RunID, Lease: ask.Lease, CheckedHead: ask.Commit, Result: &result}
	c.sendJSON(fin)
	got := recv(t, e.reports.finished, "RunFinished")
	if got.Info.Lease != ask.Lease || got.Info.CheckedHead != ask.Commit || got.Info.Result == nil || *got.Info.Result != result {
		t.Fatalf("publication lost on reconnect: %+v", got)
	}
	expect[*wire.FinishedAck](c)
	c.sendJSON(fin)
	expect[*wire.FinishedAck](c)
	noRecv(t, e.reports.confirms, "another publication")
}
