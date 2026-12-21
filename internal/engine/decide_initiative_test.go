// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func initiativeTask(state, step, status string) engine.Task {
	t := task(state, step, status)
	t.CreatedBy = engine.CreatorAgent
	t.Initiative = true
	return t
}

// A task of an initiative needs no approval of its own: the owner approved the
// concept once. It skips triage, the approval of the triage and the approval of
// the plan, but not the answers.
func TestATaskOfAnInitiativeSkipsTheApprovals(t *testing.T) {
	t.Parallel()

	t.Run("it starts at research", func(t *testing.T) {
		t.Parallel()
		at(t, decide(t, initiativeTask("new", "", ""), flow(), cmd(engine.CmdStart)), "research", "waiting")
	})

	t.Run("a task without an initiative still starts at triage when an agent made it", func(t *testing.T) {
		t.Parallel()
		tk := task("new", "", "")
		tk.CreatedBy = engine.CreatorAgent
		at(t, decide(t, tk, flow(), cmd(engine.CmdStart)), "triage", "waiting")
	})

	t.Run("the plan leads to the queue, not to the approval of the plan", func(t *testing.T) {
		t.Parallel()
		tk := initiativeTask("active", "plan", "running")
		c := cmd(engine.CmdOutcome)
		c.Outcome = "planned"
		ch := decide(t, tk, flow(), c)
		at(t, ch, "ready", "waiting")
	})

	t.Run("a task of a person keeps the approval of the plan", func(t *testing.T) {
		t.Parallel()
		tk := task("active", "plan", "running")
		c := cmd(engine.CmdOutcome)
		c.Outcome = "planned"
		at(t, decide(t, tk, flow(), c), "plan_ok", "waiting_for_person")
	})

	t.Run("questions still park the task on the answers", func(t *testing.T) {
		t.Parallel()
		tk := initiativeTask("active", "research", "running")
		c := cmd(engine.CmdOutcome)
		c.Outcome = "questions"
		c.Questions = []gen.Question{{Id: "q1", Title: "Which one", Body: "Which one?"}}
		at(t, decide(t, tk, flow(), c), "answers", "waiting_for_person")
	})

	t.Run("without questions the answers are skipped", func(t *testing.T) {
		t.Parallel()
		tk := initiativeTask("active", "research", "running")
		c := cmd(engine.CmdOutcome)
		c.Outcome = "no_questions"
		at(t, decide(t, tk, flow(), c), "plan", "waiting")
	})
}
