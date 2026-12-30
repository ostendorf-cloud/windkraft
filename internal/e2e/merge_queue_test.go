// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// The queue removes the pull request once although no test failed: the check
// queues it again, and the task is done without another run of an agent.
func TestAnInterruptedMergeQueueCheckIsTriedAgain(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	queue := func(state string, removals string) ghStep {
		return ghStep{Stdout: `{"data":{"repository":{"mergeQueue":{"id":"MQ_1"},"pullRequest":{"state":"` + state + `","mergeQueueEntry":null,"timelineItems":` + removals + `}}}}`}
	}
	const none = `{"filteredCount":0,"nodes":[]}`
	const removed = `{"filteredCount":1,"nodes":[{"reason":"failed_checks","beforeCommit":{"oid":"0123456789abcdef0123456789abcdef01234567"}}]}`
	script := ghScript(openPR())
	script.Repo = []ghStep{{Stdout: "COMMIT_MESSAGES\n"}}
	script.Graphql = []ghStep{queue("OPEN", none), queue("OPEN", removed), queue("OPEN", removed), queue("MERGED", removed)}
	script.Runs = []ghStep{{Stdout: `{"workflow_runs":[{"id":11,"workflow_id":1,"event":"merge_group","run_number":1,"status":"completed","conclusion":"failure"}]}`}}
	// The values of conclusion are the ones GitHub sends.
	script.Jobs = []ghStep{{Stdout: `{"total_count":2,"jobs":[{"id":22,"name":"e2e","status":"completed","conclusion":"cancelled","steps":[{"conclusion":"cancelled"}]},` + // spelling-ok: the values GitHub sends
		`{"id":23,"name":"web","status":"completed","conclusion":"cancelled","steps":[{"conclusion":"cancelled"}]}]}`}} // spelling-ok: the values GitHub sends
	testutil.WriteGHScript(t, w.ghDir, script)
	w.script(
		ok(result("no_questions", "Nothing to ask.")), ok(namedPlanResult),
		ok(result("implemented", "Built it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	)

	task := w.newTask("Add cursor pagination")
	w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	w.waitState(task.Id, "done")

	var all strings.Builder
	for _, c := range w.comments(task.Id) {
		all.WriteString(c.Body + "\n")
	}
	for _, want := range []string{
		"https://github.com/example/shop/actions/runs/11/job/22\n",
		"https://github.com/example/shop/actions/runs/11/job/23\n",
		// The whole line: a run link is also the start of its job links.
		"\n- Merge queue run: https://github.com/example/shop/actions/runs/11\n",
		"The same head went into the queue a second time.",
		"The merge queue merged it.",
	} {
		if !strings.Contains(all.String(), want) {
			t.Errorf("the comments lack %q:\n%s", want, all.String())
		}
	}
}
