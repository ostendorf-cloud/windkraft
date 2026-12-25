// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// ruleOf is a rule of a kind without parameters.
func ruleOf(kind string) map[string]any { return map[string]any{"type": kind} }

// scanningRule is a rule for CodeQL with its two thresholds.
func scanningRule(alerts, security string) map[string]any {
	return map[string]any{"type": "code_scanning", "parameters": map[string]any{"code_scanning_tools": []map[string]any{
		{"tool": "CodeQL", "alerts_threshold": alerts, "security_alerts_threshold": security},
	}}}
}

func alertOf(number int, tool, severity, security string) map[string]any {
	return map[string]any{
		"number": number,
		"rule":   map[string]any{"id": "py/header", "severity": severity, "security_severity_level": security},
		"tool":   map[string]any{"name": tool},
		"most_recent_instance": map[string]any{
			"location": map[string]any{"path": "src/app.py", "start_line": 10 + number},
		},
	}
}

const policyRefusal = "X Pull request example/shop#42 is not mergeable: the base branch policy prohibits the merge."

// blockedScript is a green pull request whose merge GitHub refuses.
func blockedScript(review string, rules []map[string]any, alerts step) script {
	return script{
		View: []step{openOnMain("OPEN")}, Checks: []step{list("c", "pass")},
		Merge: []step{{Stderr: policyRefusal, Exit: 1}}, Rules: []step{jsonStep(rules)}, Alerts: []step{alerts},
		MergeState: []step{jsonStep(map[string]any{"state": "OPEN", "mergeable": "MERGEABLE", "mergeStateStatus": "BLOCKED", "reviewDecision": review})},
	}
}

func TestMergeBlockedByAnOpenAlert(t *testing.T) {
	const link = "https://github.com/example/shop/security/code-scanning/"
	rules := []map[string]any{ruleOf("deletion"), scanningRule("errors", "high_or_higher")}
	s := blockedScript("", rules, jsonStep([]any{
		alertOf(1, "CodeQL", "error", "medium"), alertOf(2, "CodeQL", "warning", "high"),
		alertOf(3, "CodeQL", "warning", "medium"), alertOf(4, "Other", "error", "critical"),
	}))
	res, all := mergeOnFakeClock(t, s, newChecker(), checkTimeout)
	want := "Checks failed: code scanning (CodeQL)\n\n" +
		"GitHub blocks the merge into main because of open code scanning alerts:\n\n" +
		"- py/header in src/app.py, line 11: " + link + "1\n" +
		"- py/header in src/app.py, line 12: " + link + "2\n\n" +
		"Fix the code of each alert. An agent never dismisses an alert."
	if res.Outcome != wire.OutcomeFailed || res.Conflict || res.Detail != want {
		t.Fatalf("got %+v", res)
	}
	parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonRed, Red: []string{"code scanning (CodeQL)"}})
	if findCall(all, "/code-scanning/alerts?state=open&pr=42&per_page=100&page=1") == nil {
		t.Errorf("no read of the alerts: %q", all)
	}
	for _, call := range all {
		if strings.Contains(strings.Join(call, " "), "PATCH") {
			t.Errorf("a call that changes something: %q", call)
		}
	}
}

// One transient error at the read of the merge state does not hide the alerts.
func TestMergeRepeatsTheReadOfTheBlockedState(t *testing.T) {
	s := blockedScript("", []map[string]any{scanningRule("errors", "none")}, jsonStep([]any{alertOf(1, "CodeQL", "error", "")}))
	s.MergeState = []step{{Stderr: "HTTP 502", Exit: 1}, s.MergeState[0]}
	res, all := mergeOnFakeClock(t, s, newChecker(), checkTimeout)
	if res.Outcome != wire.OutcomeFailed || !strings.HasPrefix(res.Detail, "Checks failed: code scanning (CodeQL)\n\n") {
		t.Fatalf("got %+v", res)
	}
	if n := countCalls(all, "pr merge"); n != 2 {
		t.Errorf("%d merges, want the 2 attempts before the reason is read", n)
	}
}

func TestMergeWithoutABlockReadsNoAlert(t *testing.T) {
	s := blockedScript("", []map[string]any{scanningRule("all", "all")}, jsonStep([]any{alertOf(1, "CodeQL", "error", "high")}))
	s.View = []step{openOnMain("OPEN"), openOnMain("MERGED")}
	s.Merge = []step{{}}
	res, all := mergeOnFakeClock(t, s, newChecker(), checkTimeout)
	if res.Outcome != wire.OutcomeOK || countCalls(all, "code-scanning") != 0 {
		t.Fatalf("got %+v, calls %q", res, all)
	}
}

func TestMergeBlockedByAnotherReason(t *testing.T) {
	const undecided = " GitHub does not say which of them is not met."
	scanning := []map[string]any{scanningRule("errors", "high_or_higher")}
	const likely = "\n\nThe likely reason is the code scanning rule of main for CodeQL. "
	for _, tt := range []struct {
		name   string
		script script
		want   string
	}{
		{
			"the token may not read the alerts",
			blockedScript("", scanning, step{Stderr: "gh: Resource not accessible by personal access token (HTTP 403)", Exit: 1}),
			likely + "The alerts of the pull request could not be read: Resource not accessible by personal access token (HTTP 403). The token of gh on the runner needs Code scanning alerts: read.",
		},
		{
			"code scanning is off",
			blockedScript("", scanning, step{Stderr: "gh: no analysis found (HTTP 404)", Exit: 1}),
			likely + "The alerts of the pull request could not be read: no analysis found (HTTP 404).\n\nRules of main",
		},
		{
			"no alert reaches the threshold",
			blockedScript("", scanning, jsonStep([]any{alertOf(1, "CodeQL", "warning", "medium")})),
			likely + "No open alert reaches its threshold, so an analysis may be missing or still running.\n\nRules of main that can block a merge: code_scanning." + undecided,
		},
		{
			"other rules",
			blockedScript("REVIEW_REQUIRED", []map[string]any{ruleOf("deletion"), ruleOf("pull_request"), ruleOf("required_signatures"), ruleOf("pull_request")}, step{Stdout: "[]"}),
			policyRefusal + "\n\nRules of main that can block a merge: pull_request (review decision REVIEW_REQUIRED), required_signatures." + undecided,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, _ := mergeOnFakeClock(t, tt.script, newChecker(), checkTimeout)
			if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, policyRefusal) || !strings.Contains(res.Detail, tt.want) {
				t.Fatalf("got %+v", res)
			}
		})
	}
	t.Run("no rule and no block say nothing more", func(t *testing.T) {
		open := blockedScript("", scanning, step{Stdout: "[]"})
		open.MergeState = []step{mergeStateStep("OPEN", "MERGEABLE", "CLEAN", false)}
		for _, s := range []script{blockedScript("", []map[string]any{ruleOf("deletion")}, step{Stdout: "[]"}), open} {
			res, _ := mergeOnFakeClock(t, s, newChecker(), checkTimeout)
			if res.Outcome != wire.OutcomeError || !strings.HasSuffix(res.Detail, policyRefusal) {
				t.Fatalf("got %+v", res)
			}
		}
	})
}

func TestAlertsAreCounted(t *testing.T) {
	var alerts []any
	for i := range 12 {
		alerts = append(alerts, alertOf(i+1, "CodeQL", "error", ""))
	}
	res, _ := mergeOnFakeClock(t, blockedScript("", []map[string]any{scanningRule("errors", "none")}, jsonStep(alerts)), newChecker(), checkTimeout)
	if res.Outcome != wire.OutcomeFailed || strings.Count(res.Detail, "\n- py/header") != 10 || !strings.Contains(res.Detail, "\n- and 2 more\n\n") {
		t.Fatalf("got %+v", res)
	}
}

func TestBlockedOutsideTheQueueNamesTheAlert(t *testing.T) {
	s := blockedScript("", []map[string]any{scanningRule("errors", "none")}, jsonStep([]any{alertOf(7, "CodeQL", "error", "")}))
	s.Merge, s.Graphql, s.Repo = []step{{}}, []step{queueStep(true, "OPEN", false, 0, "")}, []step{{Stdout: "COMMIT_MESSAGES\n"}}
	res, _ := mergeOnFakeClock(t, s, newChecker(), checkTimeout)
	if res.Outcome != wire.OutcomeFailed || !strings.HasPrefix(res.Detail, notQueuedLine+" GitHub reports it as MERGEABLE, merge state BLOCKED.\n\nChecks failed: code scanning (CodeQL)\n\n") {
		t.Fatalf("got %+v", res)
	}
	parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonRed, Red: []string{"code scanning (CodeQL)"}})
}
