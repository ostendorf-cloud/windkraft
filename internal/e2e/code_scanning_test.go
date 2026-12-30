// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// GitHub refuses the merge because of an open alert of code scanning: the task
// goes back to Implement with the alert, and no person is called for the merge.
func TestAnOpenCodeScanningAlertSendsTheTaskBack(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	script := ghScript(ghStep{Stdout: `{"state":"OPEN","headRefOid":"abc123","body":"Why.","title":"feat: x","baseRefName":"main"}`})
	script.Merge = []ghStep{{Stderr: "the base branch policy prohibits the merge", Exit: 1}}
	script.MergeState = []ghStep{{Stdout: `{"state":"OPEN","mergeable":"MERGEABLE","mergeStateStatus":"BLOCKED"}`}}
	script.Rules = []ghStep{{Stdout: `[{"type":"code_scanning","parameters":{"code_scanning_tools":[{"tool":"CodeQL","alerts_threshold":"errors","security_alerts_threshold":"high_or_higher"}]}}]`}}
	script.Alerts = []ghStep{{Stdout: `[{"number":7,"rule":{"id":"go/path-injection","severity":"error","security_severity_level":"high"},"tool":{"name":"CodeQL"},"most_recent_instance":{"location":{"path":"main.go","start_line":3}}}]`}}
	testutil.WriteGHScript(t, w.ghDir, script)
	w.script(
		ok(result("no_questions", "Nothing to ask.")), ok(namedPlanResult),
		ok(result("implemented", "Built it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
		// The second run of Implement ends the test.
		ok(result("blocked", "Seen the alert.")),
	)

	task := w.newTask("Add cursor pagination")
	w.respond(w.waitAt(task.Id, "plan_approval", "waiting_for_person"), map[string]any{"outcome": "approve"})
	got := w.waitState(task.Id, "needs_attention")
	if stepOf(got) != "implement" || got.AttentionReason == nil || *got.AttentionReason != gen.AttentionReason("agent_blocked") {
		t.Fatalf("step %q, reason %v", stepOf(got), got.AttentionReason)
	}
	const alert = "- go/path-injection in main.go, line 3: https://github.com/example/shop/security/code-scanning/7"
	if !slices.ContainsFunc(w.comments(task.Id), func(c gen.Comment) bool { return strings.Contains(c.Body, alert) }) {
		t.Error("no comment names the alert")
	}
	if !strings.Contains(w.brief(7), alert) {
		t.Error("the brief of the second run of Implement lacks the alert")
	}
}
