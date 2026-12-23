// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// standingOn is the orchestrator that is on and uses every key alone, without
// the ones named.
func standingOn(without ...gen.OrchestratorKey) engine.Standing {
	s := engine.Standing{On: true, Alone: map[gen.OrchestratorKey]bool{}}
	for _, k := range []gen.OrchestratorKey{gen.KeyTriage, gen.KeyPlan, gen.KeyAnswers, gen.KeyRuns} {
		s.Alone[k] = !slices.Contains(without, k)
	}
	return s
}

func personOnly(s gen.Step) gen.Step {
	yes := true
	s.Human.PersonOnly = &yes
	return s
}

func reasonOf(r *gen.PersonReason) gen.PersonReason {
	if r == nil {
		return ""
	}
	return *r
}

// waits is a task of an agent that begins to wait on the step, or that needs
// attention for the fault.
func waits(t *testing.T, step *gen.Step, fault string, standing engine.Standing) engine.Change {
	t.Helper()
	if step == nil {
		c := cmd(engine.CmdAttention)
		c.Reason, c.Standing = fault, standing
		return decide(t, task("active", "plan", "waiting"), flow(), c)
	}
	tk := task("new", "", "")
	tk.CreatedBy = engine.CreatorAgent
	// A task of a chat: its approval follows the authority like every other.
	c := cmd(engine.CmdStart)
	c.Standing = standing
	return decide(t, tk, []gen.Step{*step}, c)
}

func TestWhoActsNext(t *testing.T) {
	t.Parallel()
	type item struct {
		name  string
		step  *gen.Step
		fault string
		// key is the key of authority of the item.
		key gen.OrchestratorKey
		// person is the reason of an item that needs a person in every mode.
		person gen.PersonReason
	}
	step := func(s gen.Step) *gen.Step { return &s }
	items := []item{
		{name: "action", step: step(human("release", gen.Action)), person: gen.PersonReasonAction},
		{name: "person only", step: step(personOnly(human("concept", gen.Approval))), person: gen.PersonReasonPersonOnly},
		{name: "person only triage", step: step(personOnly(skip(human("triage", gen.Approval)))), person: gen.PersonReasonPersonOnly},
		{name: "limit", fault: engine.ReasonLimitReached, person: gen.PersonReasonLimit},
		{name: "triage", step: step(skip(human("triage", gen.Approval))), key: gen.KeyTriage},
		{name: "plan", step: step(human("plan", gen.Approval)), key: gen.KeyPlan},
		{name: "answers", step: step(human("ask", gen.Answers)), key: gen.KeyAnswers},
	}
	for _, fault := range []string{
		engine.ReasonRunFailed, engine.ReasonVisitLimit, engine.ReasonStepMissing, engine.ReasonStopped, engine.ReasonRunnerLost,
		engine.ReasonCheckTimeout, engine.ReasonCheckError, engine.ReasonAgentBlocked, engine.ReasonDependencyCanceled, "future_reason",
	} {
		items = append(items, item{name: fault, fault: fault, key: gen.KeyRuns})
	}
	check := func(t *testing.T, i item, standing engine.Standing, audience gen.AttentionAudience, reason gen.PersonReason) {
		t.Helper()
		got := waits(t, i.step, i.fault, standing)
		if got.Task.AttentionAudience != audience || reasonOf(got.Task.PersonReason) != reason || !got.Effects.Inbox {
			t.Errorf("%+v: %s %q, want %s %q", standing, got.Task.AttentionAudience, reasonOf(got.Task.PersonReason), audience, reason)
		}
	}
	for _, i := range items {
		t.Run(i.name, func(t *testing.T) {
			t.Parallel()
			if i.person != "" {
				check(t, i, engine.Standing{}, gen.AttentionAudiencePerson, i.person)
				check(t, i, standingOn(), gen.AttentionAudiencePerson, i.person)
				return
			}
			check(t, i, engine.Standing{}, gen.AttentionAudiencePerson, "")
			check(t, i, standingOn(), gen.AttentionAudienceOrchestrator, "")
			check(t, i, standingOn(i.key), gen.AttentionAudiencePerson, gen.PersonReasonAuthority)
			// A new item goes to a person while the orchestrator does not react,
			// and keeps the reason it would have anyway.
			silent := func(cause gen.OrchestratorNotReactingCause, ask ...gen.OrchestratorKey) engine.Standing {
				s := standingOn(ask...)
				s.NotReacting = &cause
				return s
			}
			check(t, i, silent(gen.CauseNoCall), gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
			check(t, i, silent(gen.CauseFailedTurns), gen.AttentionAudiencePerson, gen.PersonReasonNoReaction)
			check(t, i, silent(gen.CauseDailyLimit), gen.AttentionAudiencePerson, gen.PersonReasonOrchestratorLimit)
			check(t, i, silent(gen.CauseNoCall, i.key), gen.AttentionAudiencePerson, gen.PersonReasonAuthority)
		})
	}
}

func TestPassOn(t *testing.T) {
	t.Parallel()
	tk := task("active", "triage", "running")
	tk.CreatedBy = engine.CreatorAgent
	outcome := cmd(engine.CmdOutcome)
	outcome.Outcome, outcome.Standing = "judged", standingOn()
	wait := decide(t, tk, flow(), outcome).Task
	if !slices.Contains(engine.Actions(wait), gen.PassOn) || wait.OpenRequestID == nil {
		t.Fatalf("request of the orchestrator = %+v", wait)
	}
	c := cmd(engine.CmdPassOn)
	for _, reason := range []string{"  ", strings.Repeat("a", 501)} {
		c.Reason = reason
		if _, err := engine.Decide(wait, flow(), c); err == nil {
			t.Fatal("accepted invalid reason")
		}
	}
	c.Reason, c.Standing = "  Approve the scope?  ", standingOn()
	got := decide(t, wait, flow(), c)
	if !got.Effects.Inbox || got.Effects.CloseRequest != nil || got.Task.OpenRequestID == nil ||
		*got.Task.OpenRequestID != *wait.OpenRequestID || got.Task.AttentionAudience != gen.AttentionAudiencePerson ||
		reasonOf(got.Task.PersonReason) != gen.PersonReasonPassedOn ||
		got.Task.PassedOnReason == nil || *got.Task.PassedOnReason != "Approve the scope?" {
		t.Fatalf("passed on = %+v", got)
	}
	for _, invalid := range []engine.Task{tk, got.Task} {
		if _, err := engine.Decide(invalid, flow(), c); !isInvalidState(err) {
			t.Fatalf("invalid pass on = %v", err)
		}
	}
	// The next step of the task is decided anew.
	respond := cmd(engine.CmdRespond)
	respond.Response = &engine.Response{RequestID: *got.Task.OpenRequestID, Outcome: "approve"}
	respond.Standing = standingOn()
	next := decide(t, got.Task, flow(), respond).Task
	if next.PassedOnReason != nil || next.PersonReason != nil {
		t.Fatalf("next step = %+v", next)
	}
}

// A fault that comes back from the backlog begins to wait anew.
func TestAFaultFromTheBacklogIsDecidedAnew(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		before, after engine.Standing
		passedOn      bool
		audience      gen.AttentionAudience
		reason        gen.PersonReason
	}{
		{name: "switched off", before: standingOn(), audience: gen.AttentionAudiencePerson},
		{name: "switched on", after: standingOn(), audience: gen.AttentionAudienceOrchestrator},
		{name: "passed on", before: standingOn(), after: standingOn(), passedOn: true, audience: gen.AttentionAudiencePerson, reason: gen.PersonReasonPassedOn},
	} {
		wait := waits(t, nil, engine.ReasonRunFailed, tc.before).Task
		if tc.passedOn {
			c := cmd(engine.CmdPassOn)
			c.Reason, c.Standing = "Decide the scope.", tc.before
			wait = decide(t, wait, flow(), c).Task
		}
		deferred := cmd(engine.CmdDefer)
		deferred.Standing = tc.before
		activate := cmd(engine.CmdActivate)
		activate.Standing = tc.after
		back := decide(t, decide(t, wait, flow(), deferred).Task, flow(), activate)
		if back.Task.AttentionAudience != tc.audience || reasonOf(back.Task.PersonReason) != tc.reason || !back.Effects.Inbox {
			t.Errorf("%s: %s %q, want %s %q", tc.name, back.Task.AttentionAudience, reasonOf(back.Task.PersonReason), tc.audience, tc.reason)
		}
	}
}

func TestReassign(t *testing.T) {
	t.Parallel()
	step := human("ask", gen.Answers)
	wait := waits(t, &step, "", standingOn()).Task
	steps := []gen.Step{step}
	for _, tc := range []struct {
		name     string
		standing engine.Standing
		moves    bool
		reason   gen.PersonReason
	}{
		{"the orchestrator keeps it", standingOn(), false, ""},
		{"another key", standingOn(gen.KeyPlan), false, ""},
		{"its key asks first", standingOn(gen.KeyAnswers), true, gen.PersonReasonAuthority},
		{"off", engine.Standing{}, true, ""},
	} {
		c := cmd(engine.CmdReassign)
		c.Standing = tc.standing
		got := decide(t, wait, steps, c)
		if got.Changed != tc.moves || got.Effects.Inbox || len(got.Effects.Comments) != 0 {
			t.Fatalf("%s: %+v", tc.name, got)
		}
		if !tc.moves {
			continue
		}
		if got.Task.AttentionAudience != gen.AttentionAudiencePerson || reasonOf(got.Task.PersonReason) != tc.reason {
			t.Errorf("%s: %+v", tc.name, got.Task)
		}
		// Back on, nothing moves the other way.
		c.Standing = standingOn()
		if back := decide(t, got.Task, steps, c); back.Changed {
			t.Errorf("%s: moved back: %+v", tc.name, back.Task)
		}
	}
}
