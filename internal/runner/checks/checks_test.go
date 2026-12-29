// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

func TestMain(m *testing.M) { testutil.Main(m) }

const (
	repoURL = "git@github.com:example/shop.git"
	prURL   = "https://github.com/example/shop/pull/42"
)

// checkTimeout only ends a check that hangs. No case may depend on it: every
// call of gh starts a process, which takes long on a loaded host.
const checkTimeout = time.Minute

func TestParsePullRequest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		url  string
		repo string
		ok   bool
	}{
		{"plain", prURL, repoURL, true},
		{"https repository", prURL, "https://github.com/example/shop", true},
		{"case insensitive", "https://github.com/Example/Shop/pull/42", repoURL, true},
		{"other repository", "https://github.com/example/other/pull/42", repoURL, false},
		{"other owner", "https://github.com/evil/shop/pull/42", repoURL, false},
		{"other host", "https://evil.example/example/shop/pull/42", repoURL, false},
		{"lookalike host", "https://github.com.evil.example/example/shop/pull/42", repoURL, false},
		{"user info", "https://example@github.com/example/shop/pull/42", repoURL, false},
		{"user info with host trick", "https://github.com@evil.example/example/shop/pull/42", repoURL, false},
		{"port", "https://github.com:444/example/shop/pull/42", repoURL, false},
		{"http", "http://github.com/example/shop/pull/42", repoURL, false},
		{"ssh", "git@github.com:example/shop/pull/42", repoURL, false},
		{"query", prURL + "?x=1", repoURL, false},
		{"empty query mark", prURL + "?", repoURL, false},
		{"fragment", prURL + "#a", repoURL, false},
		{"trailing slash", prURL + "/", repoURL, false},
		{"trailing path", prURL + "/files", repoURL, false},
		{"issue", "https://github.com/example/shop/issues/42", repoURL, false},
		{"zero", "https://github.com/example/shop/pull/0", repoURL, false},
		{"leading zero", "https://github.com/example/shop/pull/042", repoURL, false},
		{"not a number", "https://github.com/example/shop/pull/4x", repoURL, false},
		{"huge number", "https://github.com/example/shop/pull/12345678901", repoURL, false},
		{"escaped slash", "https://github.com/example/shop%2F..%2Fx/pull/42", repoURL, false},
		{"traversal", "https://github.com/example/shop/../shop/pull/42", repoURL, false},
		{"space", "https://github.com/example/shop/pull/42 --flag", repoURL, false},
		{"newline", prURL + "\n", repoURL, false},
		{"option", "--help", repoURL, false},
		{"empty", "", repoURL, false},
		{"bad repository", prURL, "https://example.org/x/y", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pr, err := checks.ParsePullRequest(tt.url, tt.repo)
			if (err == nil) != tt.ok {
				t.Fatalf("ParsePullRequest(%q) = %+v, %v", tt.url, pr, err)
			}
			if err == nil && (pr.Number != 42 || pr.URL() != "https://github.com/"+pr.Owner+"/"+pr.Repo+"/pull/42") {
				t.Fatalf("unexpected %+v", pr)
			}
		})
	}
}

type (
	step   = testutil.GHStep
	script = testutil.GHScript
)

// notFound is a refusal that the check goes on without.
var notFound = step{Stderr: "gh: Not Found (HTTP 404)", Exit: 1}

// fakeGH installs the fake gh with the defaults of testutil.WithGHDefaults.
func fakeGH(t *testing.T, s script, identity bool) string {
	t.Helper()
	return testutil.FakeGH(t, testutil.WithGHDefaults(s), identity)
}

func calls(t *testing.T, dir string) [][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "calls.log")) //nolint:gosec // a path of the test
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		out = append(out, args)
	}
	return out
}

func hasMergeCall(all [][]string) bool {
	for _, c := range all {
		if strings.Contains(strings.Join(c, " "), "pr merge") && !slices.Contains(c, "--disable-auto") {
			return true
		}
	}
	return false
}

const notQueuedLine = "The pull request is not in the merge queue, and GitHub shows no removal."

func view(state, sha, body string) step {
	b, _ := json.Marshal(map[string]string{"state": state, "headRefOid": sha, "body": body, "baseRefName": "main", "headRefName": "windkraft/1", "title": "feat: x"})
	return step{Stdout: string(b)}
}

// ownSignoff is the line of the git identity that testutil.FakeGH sets.
const ownSignoff = "Signed-off-by: Test Owner <owner@example.com>"

const baseSHA = "0123456789abcdef0123456789abcdef01234567"

func viewOnMain(sha string) step {
	b, _ := json.Marshal(map[string]string{"state": "OPEN", "headRefOid": sha, "body": "", "baseRefName": "main"})
	return step{Stdout: string(b)}
}

func commitStep(sha string) step {
	b, _ := json.Marshal(map[string]string{"sha": sha})
	return step{Stdout: string(b)}
}

func checkRunOf(name, status, conclusion string) map[string]string {
	return map[string]string{"name": name, "status": status, "conclusion": conclusion}
}

func checkRunsStep(runs ...map[string]string) step {
	var all []map[string]any
	for i, r := range runs {
		all = append(all, map[string]any{"id": i + 1, "name": r["name"], "status": r["status"], "conclusion": r["conclusion"]})
	}
	b, _ := json.Marshal(map[string]any{"check_runs": all})
	return step{Stdout: string(b)}
}

// otherEvents are the events of a timeline that are no removal. GitHub counts
// them in totalCount and leaves them out of filteredCount.
const otherEvents = 6

// removals is the timeline of a pull request with the given number of removals.
func removals(n, total int, nodes any) map[string]any {
	return map[string]any{"filteredCount": n, "totalCount": total, "nodes": nodes}
}

// queueStep is the answer of the GraphQL query for the merge queue.
func queueStep(queue bool, state string, inQueue bool, removed int, reason string) step {
	pr := map[string]any{
		"state":           state,
		"mergeQueueEntry": nil,
		"timelineItems":   removals(removed, removed+otherEvents, []map[string]string{}),
	}
	if inQueue {
		pr["mergeQueueEntry"] = map[string]string{"state": "QUEUED"}
	}
	if removed > 0 {
		pr["timelineItems"] = removals(removed, removed+otherEvents, []map[string]string{{"reason": reason}})
	}
	repo := map[string]any{"mergeQueue": nil, "pullRequest": pr}
	if queue {
		repo["mergeQueue"] = map[string]string{"id": "MQ_1"}
	}
	b, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": repo}})
	return step{Stdout: string(b)}
}

// removedStep is a removal the queue tested the commit beforeCommit for.
func removedStep(removed int, reason, beforeCommit string) step {
	return removedStepOf(removed, removed+otherEvents, reason, beforeCommit)
}

// removedStepOf is removedStep on a timeline with total events of any kind.
func removedStepOf(removed, total int, reason, beforeCommit string) step {
	node := map[string]any{"reason": reason}
	if beforeCommit != "" {
		node["beforeCommit"] = map[string]string{"oid": beforeCommit}
	}
	b, _ := json.Marshal(map[string]any{"data": map[string]any{"repository": map[string]any{
		"mergeQueue": map[string]string{"id": "MQ_1"},
		"pullRequest": map[string]any{
			"state": "OPEN", "mergeQueueEntry": nil,
			"timelineItems": removals(removed, total, []any{node}),
		},
	}}})
	return step{Stdout: string(b)}
}

// queueRuns is the run of one workflow in the merge queue.
func queueRuns() step {
	return step{Stdout: `{"workflow_runs":[{"id":11,"workflow_id":1,"event":"merge_group","run_number":1,"status":"completed","conclusion":"failure"}]}`}
}

// jobs is a page of jobs. Every job is completed and given as its conclusion
// and the conclusion of its only step.
func jobs(conclusions ...string) step {
	var all []map[string]any
	for i := 0; i+1 < len(conclusions); i += 2 {
		all = append(all, map[string]any{
			"id": 100 + i/2, "name": "e2e", "status": "completed", "conclusion": conclusions[i],
			"steps": []map[string]string{{"conclusion": conclusions[i+1]}},
		})
	}
	b, _ := json.Marshal(map[string]any{"total_count": len(all), "jobs": all})
	return step{Stdout: string(b)}
}

func noQueue() []step  { return []step{queueStep(false, "OPEN", false, 0, "")} }
func upToDate() []step { return []step{{Stdout: "0\n"}} }
func behind() []step   { return []step{{Stdout: "3\n"}} }

// noRules and noProtection are a base branch that requires no check.
func noRules() []step      { return []step{{Stdout: "[]"}} }
func noProtection() []step { return []step{{Stdout: "{}"}} }

func list(items ...string) step {
	var all []map[string]string
	for i := 0; i+1 < len(items); i += 2 {
		all = append(all, map[string]string{"name": items[i], "bucket": items[i+1]})
	}
	b, _ := json.Marshal(all)
	return step{Stdout: string(b)}
}

func newChecker() *checks.Checker {
	return &checks.Checker{
		Exec: checks.OSExec(os.TempDir()),
		Opts: checks.Options{Poll: 5 * time.Millisecond, NoChecksGrace: 30 * time.Millisecond, MaxErrors: 3},
	}
}

func run(t *testing.T, c *checks.Checker, action gen.CheckAction, timeout time.Duration) checks.Result {
	t.Helper()
	res, err := c.Run(context.Background(), checks.Request{
		Action: action, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: timeout,
		Confirm: func(context.Context) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// confirmYes is a server that says yes to every merge.
func confirmYes(context.Context) error { return nil }

// runConfirm runs a check with the given answer of the server to the confirmation.
func runConfirm(t *testing.T, c *checks.Checker, confirm func(context.Context) error) checks.Result {
	t.Helper()
	res, err := c.Run(context.Background(), checks.Request{
		Action: gen.MergePullRequest, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: checkTimeout, Confirm: confirm,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestWaitForCI(t *testing.T) {
	open := view("OPEN", "abc123", "")
	tests := []struct {
		name        string
		script      script
		wantOutcome string
		wantDetail  string
		exactDetail bool
		timeout     time.Duration
		conflict    bool
	}{
		{
			name:        "pending then green",
			script:      script{View: []step{open}, Checks: []step{list("build", "pending"), list("build", "pass", "lint", "skipping")}},
			wantOutcome: wire.OutcomeOK,
		},
		{
			name:        "red check named after the others ended",
			script:      script{View: []step{open}, Checks: []step{list("b", "fail", "a", "pending"), list("b", "fail", "a", "fail", "c", "pass")}},
			wantOutcome: wire.OutcomeFailed,
			wantDetail:  "Checks failed: a, b",
		},
		{
			name:        "canceled counts as red",
			script:      script{View: []step{open}, Checks: []step{list("e2e", "cancel")}},
			wantOutcome: wire.OutcomeFailed,
			wantDetail:  "e2e",
		},
		{
			name:        "gh message without json counts as no checks",
			script:      script{View: []step{open}, Checks: []step{{Stderr: "no checks reported on the 'a' branch", Exit: 1}}},
			wantOutcome: wire.OutcomeError,
			wantDetail:  "allow_merge_without_checks",
		},
		{
			name:        "a red check outside the required ones fails",
			script:      script{View: []step{open}, Checks: []step{list("build", "pass", "web-e2e-real", "fail")}},
			wantOutcome: wire.OutcomeFailed,
			wantDetail:  "web-e2e-real",
		},
		{
			name:        "a pending check outside the required ones keeps waiting",
			script:      script{View: []step{open}, Checks: []step{list("build", "pass", "web-e2e-real", "pending"), list("build", "pass", "web-e2e-real", "fail")}},
			wantOutcome: wire.OutcomeFailed,
			wantDetail:  "web-e2e-real",
		},
		{
			name:        "skipped and neutral count as passed",
			script:      script{View: []step{open}, Checks: []step{list("build", "pass", "docs", "skipping", "lint", "skipping")}},
			wantOutcome: wire.OutcomeOK,
		},
		{
			name: "a check also red on the base branch is named",
			script: script{
				View:      []step{viewOnMain("abc123")},
				Checks:    []step{list("web-e2e-real", "fail", "lint", "fail")},
				Commit:    []step{commitStep(baseSHA)},
				CheckRuns: []step{checkRunsStep(checkRunOf("web-e2e-real", "completed", "failure"), checkRunOf("lint", "completed", "success"))},
				Statuses:  []step{statusesStep()},
			},
			wantOutcome: wire.OutcomeFailed,
			wantDetail:  "Checks failed: lint, web-e2e-real (also red on main)",
			exactDetail: true,
		},
		{
			name: "a failed lookup of the base branch keeps the failure",
			script: script{
				View:   []step{viewOnMain("abc123")},
				Checks: []step{list("web-e2e-real", "fail")},
				Commit: []step{{Stderr: "gh: Forbidden (HTTP 403)", Exit: 1}},
			},
			wantOutcome: wire.OutcomeFailed,
			wantDetail:  "Checks failed: web-e2e-real",
			exactDetail: true,
		},
		{
			name:        "no checks at all is an error after the grace period",
			script:      script{View: []step{open}, Checks: []step{{Stdout: "[]"}}},
			wantOutcome: wire.OutcomeError,
			wantDetail:  "allow_merge_without_checks",
		},
		{
			name:        "a conflict with the base goes back to the agent",
			script:      script{View: []step{{Stdout: `{"state":"OPEN","headRefOid":"abc","body":"","mergeable":"CONFLICTING"}`}}, Checks: []step{{Stdout: "[]"}}},
			wantOutcome: wire.OutcomeFailed,
			wantDetail:  "Rebase the task branch",
			conflict:    true,
		},
		{
			name:        "closed pull request",
			script:      script{View: []step{view("CLOSED", "abc", "")}},
			wantOutcome: wire.OutcomeFailed,
			wantDetail:  "closed",
		},
		{
			name:        "already merged",
			script:      script{View: []step{view("MERGED", "abc", "")}},
			wantOutcome: wire.OutcomeOK,
		},
		{
			name:        "checks never end",
			script:      script{View: []step{open}, Checks: []step{list("build", "pending")}},
			wantOutcome: wire.OutcomeTimeout,
			timeout:     80 * time.Millisecond,
		},
		{
			name:        "gh keeps failing",
			script:      script{View: []step{{Stderr: "HTTP 502", Exit: 1}}},
			wantOutcome: wire.OutcomeError,
			wantDetail:  "HTTP 502",
		},
		{
			name:        "a single failed look is tolerated",
			script:      script{View: []step{{Stderr: "HTTP 502", Exit: 1}, open}, Checks: []step{list("b", "pass")}},
			wantOutcome: wire.OutcomeOK,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeGH(t, tt.script, true)
			timeout := tt.timeout
			if timeout == 0 {
				timeout = checkTimeout
			}
			res := run(t, newChecker(), gen.WaitForCi, timeout)
			if res.Outcome != tt.wantOutcome || !strings.Contains(res.Detail, tt.wantDetail) || (tt.exactDetail && res.Detail != tt.wantDetail) {
				t.Fatalf("got %+v, want %s containing %q", res, tt.wantOutcome, tt.wantDetail)
			}
			if res.Conflict != tt.conflict {
				t.Errorf("conflict = %v, want %v", res.Conflict, tt.conflict)
			}
			if res.Outcome == wire.OutcomeOK {
				for _, c := range calls(t, dir) {
					if strings.Contains(strings.Join(c, " "), "/commits/") {
						t.Errorf("a green pull request looked at the base branch: %v", c)
					}
				}
			}
		})
	}
}

func TestMergePullRequest(t *testing.T) {
	green := script{
		View: []step{
			view("OPEN", "deadbeef", "Why this.\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\nCo-Authored-By: Claude <noreply@anthropic.com>\nCo-authored-by: Alice <alice@example.com>\nSigned-off-by: Old <o@example.com>"),
			view("MERGED", "deadbeef", ""),
		},
		Checks: []step{list("check / all", "pass")},
		Merge:  []step{{}},
	}
	t.Run("squash merge pinned to the head with a sign-off", func(t *testing.T) {
		dir := fakeGH(t, green, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		all := calls(t, dir)
		var merge []string
		for _, c := range all {
			if len(c) > 1 && c[1] == "merge" {
				merge = c
			}
		}
		if merge == nil {
			t.Fatal("no merge call")
		}
		joined := strings.Join(merge, "\x00")
		for _, want := range []string{prURL, "--squash", "--match-head-commit\x00deadbeef", "--subject=feat: x (#42)", "Why this.", "Signed-off-by: Test Owner <owner@example.com>"} {
			if !strings.Contains(joined, want) {
				t.Errorf("merge call lacks %q: %q", want, merge)
			}
		}
		for _, want := range []string{"--delete-branch", "Co-authored-by: Alice <alice@example.com>", "Signed-off-by: Old <o@example.com>"} {
			if !strings.Contains(joined, want) {
				t.Errorf("merge call lacks %q: %q", want, merge)
			}
		}
		for _, bad := range []string{"Claude", "anthropic", "Generated", "--admin"} {
			if strings.Contains(joined, bad) {
				t.Errorf("merge call holds %q: %q", bad, merge)
			}
		}
	})
	t.Run("a text with the own sign-off keeps it once", func(t *testing.T) {
		s := green
		s.View = []step{view("OPEN", "deadbeef", "Why.\r\n\r\n"+ownSignoff+"\r\n"), view("MERGED", "deadbeef", "")}
		dir := fakeGH(t, s, true)
		if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		all := calls(t, dir)
		merge := findCall(all, "pr merge")
		if want := "--body=Why.\n\n" + ownSignoff; !slices.Contains(merge, want) {
			t.Errorf("merge call lacks %q: %q", want, merge)
		}
		if findCall(all, "PATCH") != nil {
			t.Error("the text was edited without a queue")
		}
	})
	t.Run("a title with a task number is refused", func(t *testing.T) {
		bad := green
		b, _ := json.Marshal(map[string]string{"state": "OPEN", "headRefOid": "deadbeef", "body": "", "title": "feat: x (#584)"})
		bad.View = []step{{Stdout: string(b)}}
		dir := fakeGH(t, bad, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, `never holds "#<digits>"`) {
			t.Fatalf("got %+v", res)
		}
		if hasMergeCall(calls(t, dir)) {
			t.Fatal("merge called with a bad title")
		}
	})
	t.Run("already merged needs no merge call", func(t *testing.T) {
		dir := fakeGH(t, script{View: []step{view("MERGED", "x", "")}}, true)
		if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		if hasMergeCall(calls(t, dir)) {
			t.Fatal("merge called for a merged pull request")
		}
	})
	t.Run("closed", func(t *testing.T) {
		fakeGH(t, script{View: []step{view("CLOSED", "x", "")}}, true)
		if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeFailed || res.Conflict {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("red check blocks the merge", func(t *testing.T) {
		dir := fakeGH(t, script{View: []step{view("OPEN", "abc", "")}, Checks: []step{list("build", "fail")}}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || res.Conflict || !strings.Contains(res.Detail, "build") {
			t.Fatalf("got %+v", res)
		}
		if hasMergeCall(calls(t, dir)) {
			t.Fatal("merge called with a red check")
		}
	})
	t.Run("refuses a red check outside the required ones", func(t *testing.T) {
		dir := fakeGH(t, script{View: []step{view("OPEN", "abc", "")}, Checks: []step{list("build", "pass", "web-e2e-real", "fail")}}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "web-e2e-real") {
			t.Fatalf("got %+v", res)
		}
		if hasMergeCall(calls(t, dir)) {
			t.Fatal("merge called with a red check")
		}
	})
	t.Run("refusal names a check also red on the base branch", func(t *testing.T) {
		dir := fakeGH(t, script{
			View:      []step{viewOnMain("abc")},
			Checks:    []step{list("build", "pass", "web-e2e-real", "fail")},
			Commit:    []step{commitStep(baseSHA)},
			CheckRuns: []step{checkRunsStep(checkRunOf("web-e2e-real", "completed", "failure"))},
			Statuses:  []step{statusesStep()},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || res.Detail != "Checks failed: web-e2e-real (also red on main)" {
			t.Fatalf("got %+v", res)
		}
		parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonRed, Red: []string{"web-e2e-real"}})
		if hasMergeCall(calls(t, dir)) {
			t.Fatal("merge called with a red check")
		}
	})
	t.Run("never asks gh for the required checks only", func(t *testing.T) {
		dir := fakeGH(t, green, true)
		run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		for _, c := range calls(t, dir) {
			if slices.Contains(c, "--"+"required") {
				t.Errorf("call with the flag for required checks only: %v", c)
			}
		}
	})
	t.Run("merge fails and somebody merged meanwhile", func(t *testing.T) {
		s := green
		s.View = []step{view("OPEN", "abc", ""), view("MERGED", "abc", "")}
		s.Merge = []step{{Stderr: "not mergeable", Exit: 1}}
		fakeGH(t, s, true)
		// The view steps are consumed in order: open, then merged after the failed merge.
		s.Checks = []step{list("c", "pass")}
		if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("merge fails for real", func(t *testing.T) {
		s := green
		s.View = []step{view("OPEN", "deadbeef", "")}
		s.Merge = []step{{Stderr: "Head branch was modified", Exit: 1}}
		fakeGH(t, s, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "Head branch was modified") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("no git identity", func(t *testing.T) {
		dir := fakeGH(t, green, false)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "user.name") {
			t.Fatalf("got %+v", res)
		}
		if hasMergeCall(calls(t, dir)) {
			t.Fatal("merge called without identity")
		}
	})
}

func TestMergeWaitsForPendingChecks(t *testing.T) {
	open, merged := view("OPEN", "abc", ""), view("MERGED", "abc", "")
	badTitle, _ := json.Marshal(map[string]string{"state": "OPEN", "headRefOid": "abc", "baseRefName": "main", "title": "feat: x (#584)"})
	pending := list("build", "pending")
	passed := []step{pending, list("build", "pass")}
	tests := []struct {
		name string
		// view is: merge start, the looks of the wait, the look after it.
		view    []step
		checks  []step
		timeout time.Duration
		outcome string
		detail  string
		merges  bool
	}{
		{name: "then passed", view: []step{open, open, open, merged}, checks: passed, outcome: wire.OutcomeOK, merges: true},
		{name: "then red", view: []step{open}, checks: []step{pending, list("build", "fail")}, outcome: wire.OutcomeFailed, detail: "Checks failed: build"},
		{
			name: "red next to pending", view: []step{open},
			checks:  []step{list("build", "fail", "lint", "pending"), list("build", "fail", "lint", "fail")},
			outcome: wire.OutcomeFailed, detail: "Checks failed: build, lint",
		},
		{name: "never finished", view: []step{open}, checks: []step{pending}, timeout: 300 * time.Millisecond, outcome: wire.OutcomeTimeout, detail: "no result after"},
		{
			name: "another head after the wait", view: []step{open, open, view("OPEN", "third", "")}, checks: passed,
			outcome: wire.OutcomeFailed, detail: "somebody else pushed to the branch of the pull request while its checks ran",
		},
		{name: "merged by somebody during the wait", view: []step{open, merged}, checks: passed, outcome: wire.OutcomeOK, detail: "already merged"},
		{name: "closed during the wait", view: []step{open, view("CLOSED", "abc", "")}, checks: passed, outcome: wire.OutcomeFailed, detail: "pull request is closed"},
		{name: "a forbidden title during the wait", view: []step{open, open, {Stdout: string(badTitle)}}, checks: passed, outcome: wire.OutcomeError, detail: `never holds "#<digits>"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeGH(t, script{View: tt.view, Checks: tt.checks, Merge: []step{{}}}, true)
			timeout := tt.timeout
			if timeout == 0 {
				timeout = checkTimeout
			}
			res := run(t, newChecker(), gen.MergePullRequest, timeout)
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, tt.detail) {
				t.Fatalf("got %+v", res)
			}
			merge := strings.Join(findCall(calls(t, dir), "pr merge"), "\x00")
			switch {
			case !tt.merges && merge != "":
				t.Errorf("merge call %q", merge)
			case tt.merges && !strings.Contains(merge, "--match-head-commit\x00abc"):
				t.Errorf("merge call %q", merge)
			}
		})
	}
}

func TestWaitForMerge(t *testing.T) {
	t.Run("merged later", func(t *testing.T) {
		fakeGH(t, script{View: []step{view("OPEN", "a", ""), view("OPEN", "a", ""), view("MERGED", "a", "")}}, true)
		if res := run(t, newChecker(), gen.WaitForMerge, checkTimeout); res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("closed", func(t *testing.T) {
		fakeGH(t, script{View: []step{view("CLOSED", "a", "")}}, true)
		if res := run(t, newChecker(), gen.WaitForMerge, checkTimeout); res.Outcome != wire.OutcomeFailed {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		fakeGH(t, script{View: []step{view("OPEN", "a", "")}}, true)
		if res := run(t, newChecker(), gen.WaitForMerge, 60*time.Millisecond); res.Outcome != wire.OutcomeTimeout {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		fakeGH(t, script{View: []step{view("OPEN", "a", "")}}, true)
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(30*time.Millisecond, cancel)
		_, err := newChecker().Run(ctx, checks.Request{Confirm: confirmYes, Action: gen.WaitForMerge, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: checkTimeout})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error %v", err)
		}
	})
}

func TestForeignPullRequestRefusedBeforeAnyCall(t *testing.T) {
	for _, action := range []gen.CheckAction{gen.WaitForCi, gen.MergePullRequest, gen.WaitForMerge} {
		t.Run(string(action), func(t *testing.T) {
			dir := fakeGH(t, script{View: []step{view("OPEN", "a", "")}}, true)
			res, err := newChecker().Run(context.Background(), checks.Request{
				Confirm: confirmYes,
				Action:  action, RepositoryURL: repoURL,
				PullRequestURL: "https://github.com/evil/other/pull/1", Timeout: time.Second,
			})
			if err != nil || res.Outcome != wire.OutcomeError {
				t.Fatalf("got %+v, %v", res, err)
			}
			if n := len(calls(t, dir)); n != 0 {
				t.Fatalf("%d programs ran for a refused pull request", n)
			}
		})
	}
}

func TestUnknownAction(t *testing.T) {
	dir := fakeGH(t, script{}, true)
	res, err := newChecker().Run(context.Background(), checks.Request{Confirm: confirmYes, Action: "rm_rf", RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: time.Second})
	if err != nil || res.Outcome != wire.OutcomeError || len(calls(t, dir)) != 0 {
		t.Fatalf("got %+v, %v", res, err)
	}
}

func TestMissingGH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	res := run(t, newChecker(), gen.WaitForMerge, checkTimeout)
	if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "gh") {
		t.Fatalf("got %+v", res)
	}
}

func TestWaitForCIWithoutChecksIsOkWhenAllowed(t *testing.T) {
	fakeGH(t, script{View: []step{view("OPEN", "abc", "")}, Checks: []step{{Stdout: "[]"}}}, true)
	c := newChecker()
	c.Opts.AllowMergeWithoutChecks = true
	if res := run(t, c, gen.WaitForCi, checkTimeout); res.Outcome != wire.OutcomeOK {
		t.Fatalf("got %+v", res)
	}
}

func TestMergeWithoutChecksFailsAfterTheGrace(t *testing.T) {
	dir := fakeGH(t, script{View: []step{view("OPEN", "abc", "")}, Checks: []step{{Stdout: "[]"}}}, true)
	res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
	if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "no checks reported") || !strings.Contains(res.Detail, "allow_merge_without_checks") {
		t.Fatalf("got %+v", res)
	}
	if hasMergeCall(calls(t, dir)) {
		t.Fatal("merge called without checks")
	}
}

func TestMergeThatDoesNotMergeIsNotOK(t *testing.T) {
	// Without a queue the command succeeds but the branch rules keep the pull request open.
	s := script{
		View:   []step{view("OPEN", "abc", "")},
		Checks: []step{list("check / all", "pass")},
		Merge:  []step{{}},
	}
	fakeGH(t, s, true)
	res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
	if res.Outcome != wire.OutcomeFailed || res.Conflict || !strings.Contains(res.Detail, "not merged") {
		t.Fatalf("got %+v", res)
	}
}

func findCall(all [][]string, words ...string) []string {
	for _, c := range all {
		joined := strings.Join(c, " ")
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(joined, w)
		}
		if ok {
			return c
		}
	}
	return nil
}

func TestMergeWithQueue(t *testing.T) {
	green := []step{list("check / all", "pass")}
	t.Run("entry seen, then merged", func(t *testing.T) {
		dir := fakeGH(t, script{
			View: []step{view("OPEN", "abc", "Why.")}, Checks: green, Merge: []step{{}},
			Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", true, 0, ""), queueStep(true, "MERGED", false, 0, "")},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		all := calls(t, dir)
		merge := findCall(all, "pr merge")
		if merge == nil {
			t.Fatal("no merge call")
		}
		joined := strings.Join(merge, "\x00")
		if !strings.Contains(joined, "--match-head-commit\x00abc") {
			t.Errorf("merge call lacks the head: %q", merge)
		}
		for _, bad := range []string{"--squash", "--body", "--delete-branch"} {
			if strings.Contains(joined, bad) {
				t.Errorf("merge call holds %q: %q", bad, merge)
			}
		}
		if findCall(all, "compare") != nil || findCall(all, "pr update") != nil {
			t.Error("a queue pull request was compared or rebased")
		}
	})
	t.Run("pending checks are waited for before the queue", func(t *testing.T) {
		dir := fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: []step{list("c", "pending"), list("c", "pending"), list("c", "pass")}, Merge: []step{{}},
			Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		var looks int
		for _, c := range calls(t, dir) {
			switch line := strings.Join(c, " "); {
			case strings.HasPrefix(line, "pr checks") && !strings.Contains(line, "--help"):
				looks++
			case strings.HasPrefix(line, "pr merge"):
				if looks != 3 {
					t.Fatalf("queued after %d looks at the checks, want 3", looks)
				}
				return
			}
		}
		t.Fatal("no merge call")
	})
	t.Run("removed with a reason", func(t *testing.T) {
		fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: green, Merge: []step{{}},
			Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", true, 0, ""), queueStep(true, "OPEN", false, 1, "FAILED_CHECKS")},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "FAILED_CHECKS") || res.Conflict {
			t.Fatalf("got %+v", res)
		}
	})
	const jobLink = "https://github.com/example/shop/actions/runs/11/job/100"
	const runLine = "\n- Merge queue run: https://github.com/example/shop/actions/runs/11"
	interrupted := jobs("cancelled", "cancelled") // spelling-ok: the value GitHub sends
	testFailed := jobs("failure", "failure")
	notQueued := queueStep(true, "OPEN", false, 0, "")
	entry := queueStep(true, "OPEN", true, 0, "")
	done := queueStep(true, "MERGED", false, 0, "")
	first := removedStep(1, "FAILED_CHECKS", baseSHA)
	secondRemoval := removedStep(2, "failed_checks", baseSHA)
	// mergeScript adds what every case of a removal shares.
	mergeScript := func(s script) script {
		s.View, s.Checks = []step{view("OPEN", "abc", "")}, green
		if s.Merge == nil {
			s.Merge = []step{{}}
		}
		return s
	}
	// mergeCalls counts the merge calls. Each one must name the head.
	mergeCalls := func(t *testing.T, all [][]string) (merges int) {
		t.Helper()
		for _, c := range all {
			if joined := strings.Join(c, " "); strings.HasPrefix(joined, "pr merge") && !slices.Contains(c, "--disable-auto") {
				merges++
				if !strings.Contains(joined, "--match-head-commit abc") {
					t.Errorf("merge call lacks the head: %q", c)
				}
			}
		}
		return merges
	}
	mergeRun := func(t *testing.T, s script) (checks.Result, int) {
		t.Helper()
		dir := fakeGH(t, mergeScript(s), true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		return res, mergeCalls(t, calls(t, dir))
	}

	t.Run("interrupted, then merged", func(t *testing.T) {
		res, merges := mergeRun(t, script{Graphql: []step{notQueued, first, first, entry, done}, Runs: []step{queueRuns()}, Jobs: []step{interrupted}})
		want := "The merge queue removed the pull request: FAILED_CHECKS.\n\n- The job e2e was interrupted before a test failed: " + jobLink + runLine + "\n\n" +
			"The same head went into the queue a second time.\n\nThe merge queue merged it."
		if res.Outcome != wire.OutcomeOK || res.Detail != want || merges != 2 {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	t.Run("interrupted twice", func(t *testing.T) {
		res, merges := mergeRun(t, script{Graphql: []step{notQueued, first, first, entry, secondRemoval}, Runs: []step{queueRuns()}, Jobs: []step{interrupted}})
		if res.Outcome != wire.OutcomeError || merges != 2 || strings.Count(res.Detail, "removed the pull request") != 2 {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	// The text loses the sign-off between the tries, so the second try edits it.
	for _, tt := range []struct {
		name    string
		edit    step
		outcome string
		merges  int
		detail  string
	}{
		{"the second try signs off the text again", step{}, wire.OutcomeOK, 2, "a second time."},
		{"the edit before the second try fails", step{Stderr: "HTTP 422", Exit: 1}, wire.OutcomeError, 1, "HTTP 422"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			signed := view("OPEN", "abc", "Why.\n\n"+ownSignoff)
			dir := fakeGH(t, script{
				View: []step{signed, signed, view("OPEN", "abc", "Why.")}, Checks: green, Merge: []step{{}},
				Repo: []step{{Stdout: "PR_BODY\n"}}, Edit: []step{tt.edit},
				Graphql: []step{notQueued, first, first, done}, Runs: []step{queueRuns()}, Jobs: []step{interrupted},
			}, true)
			res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
			var order []string
			for _, c := range calls(t, dir) {
				switch {
				case slices.Contains(c, "PATCH"):
					order = append(order, "edit")
				case hasMergeCall([][]string{c}):
					order = append(order, "merge")
				}
			}
			want := []string{"merge", "edit", "merge"}[:tt.merges+1]
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, jobLink) || !strings.Contains(res.Detail, tt.detail) || !slices.Equal(order, want) {
				t.Fatalf("calls %q, got %+v", order, res)
			}
		})
	}
	t.Run("interrupted, then a test failed", func(t *testing.T) {
		res, merges := mergeRun(t, script{Graphql: []step{notQueued, first, first, secondRemoval}, Runs: []step{queueRuns()}, Jobs: []step{interrupted, testFailed}})
		if res.Outcome != wire.OutcomeFailed || merges != 2 || !strings.Contains(res.Detail, "has a failed step: "+jobLink) || res.Conflict {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	for _, tt := range []struct {
		name, reason string
		conflict     bool
	}{
		{"interrupted, then a merge conflict", "MERGE_CONFLICT", true},
		{"interrupted, then removed for another reason", "manual", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			removal := removedStep(2, tt.reason, baseSHA)
			res, merges := mergeRun(t, script{Graphql: []step{notQueued, first, first, removal}, Runs: []step{queueRuns()}, Jobs: []step{interrupted}})
			if res.Outcome != wire.OutcomeFailed || merges != 2 || res.Conflict != tt.conflict ||
				!strings.Contains(res.Detail, "removed the pull request: FAILED_CHECKS.") ||
				!strings.Contains(res.Detail, "removed the pull request: "+tt.reason+".") {
				t.Fatalf("%d merge calls, got %+v", merges, res)
			}
		})
	}
	t.Run("several failed jobs in two runs", func(t *testing.T) {
		runs := step{Stdout: `{"workflow_runs":[` +
			`{"id":12,"workflow_id":2,"event":"merge_group","run_number":1,"status":"completed","conclusion":"failure"},` +
			`{"id":11,"workflow_id":1,"event":"merge_group","run_number":1,"status":"completed","conclusion":"failure"}]}`}
		ci := step{Stdout: `{"total_count":3,"jobs":[` +
			`{"id":100,"name":"go-lint","status":"completed","conclusion":"failure","steps":[{"conclusion":"failure"}]},` +
			`{"id":101,"name":"go-test","status":"completed","conclusion":"failure","steps":[{"conclusion":"failure"}]},` +
			`{"id":103,"name":"go-build","status":"completed","conclusion":"success"}]}`}
		e2e := step{Stdout: `{"total_count":2,"jobs":[` +
			`{"id":102,"name":"e2e","status":"completed","conclusion":"timed_out"},` +
			`{"id":104,"name":"go-test-macos","status":"completed","conclusion":"failure","steps":[{"conclusion":"failure"}]}]}`}
		res, merges := mergeRun(t, script{Graphql: []step{notQueued, first}, Runs: []step{runs}, Jobs: []step{ci, e2e}})
		const base = "https://github.com/example/shop/actions/runs/"
		want := "The merge queue removed the pull request: FAILED_CHECKS.\n\n" +
			"- The job go-lint has a failed step: " + base + "11/job/100\n" +
			"- The job go-test has a failed step: " + base + "11/job/101\n" +
			"- The job go-test-macos has a failed step: " + base + "12/job/104\n" +
			"- The job e2e was interrupted before a test failed: " + base + "12/job/102\n" +
			"- Merge queue run: " + base + "11\n" +
			"- Merge queue run: " + base + "12"
		if res.Outcome != wire.OutcomeFailed || res.Detail != want || merges != 1 {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	t.Run("the jobs lag behind the removal", func(t *testing.T) {
		res, merges := mergeRun(t, script{Graphql: []step{notQueued, first, first, done}, Runs: []step{queueRuns()}, Jobs: []step{jobs(), interrupted}})
		if res.Outcome != wire.OutcomeOK || merges != 2 {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	t.Run("queueing again adds an event, not a removal", func(t *testing.T) {
		// GitHub shows no entry for a moment after the second queueing.
		noEntry := removedStepOf(1, 2+otherEvents, "failed_checks", baseSHA)
		res, merges := mergeRun(t, script{Graphql: []step{notQueued, first, first, noEntry}, Runs: []step{queueRuns()}, Jobs: []step{interrupted}})
		if res.Outcome != wire.OutcomeFailed || merges != 2 || strings.Count(res.Detail, jobLink) != 1 ||
			!strings.Contains(res.Detail, "\n\n"+notQueuedLine+" ") {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	t.Run("no entry for one look after the second queueing", func(t *testing.T) {
		noEntry := removedStepOf(1, 2+otherEvents, "failed_checks", baseSHA)
		res, merges := mergeRun(t, script{Graphql: []step{notQueued, first, first, noEntry, done}, Runs: []step{queueRuns()}, Jobs: []step{interrupted}})
		if res.Outcome != wire.OutcomeOK || merges != 2 {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	t.Run("the head changed before the second try", func(t *testing.T) {
		// A refused merge call is made once more before it counts as failed.
		res, merges := mergeRun(t, script{Merge: []step{{}, {Stderr: "Head branch was modified", Exit: 1}}, Graphql: []step{notQueued, first}, Runs: []step{queueRuns()}, Jobs: []step{interrupted}})
		if res.Outcome != wire.OutcomeError || merges != 3 || !strings.Contains(res.Detail, jobLink) ||
			!strings.Contains(res.Detail, "Head branch was modified") || strings.Contains(res.Detail, "a second time") {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	for _, tt := range []struct {
		name    string
		removal step
		runs    step
		jobs    step
	}{
		{"a failed test next to canceled jobs", first, queueRuns(), jobs("cancelled", "cancelled", "failure", "failure")}, // spelling-ok: the value GitHub sends
		{"merge conflict", removedStep(1, "merge_conflict", baseSHA), queueRuns(), interrupted},
		{"no commit", removedStep(1, "failed_checks", ""), queueRuns(), interrupted},
		{"a commit that is no SHA", removedStep(1, "failed_checks", "main/../x"), queueRuns(), interrupted},
		{"refused read", first, step{Stderr: "HTTP 403", Exit: 1}, interrupted},
		{"refused jobs", first, queueRuns(), step{Stderr: "HTTP 403", Exit: 1}},
		{"no job with a class", first, queueRuns(), jobs("success", "success", "skipped", "skipped")},
		{"more than 100 jobs", first, queueRuns(), step{Stdout: `{"total_count":101,"jobs":[{"id":100,"status":"completed","conclusion":"timed_out"}]}`}},
		{"no run of the queue", first, step{Stdout: `{"workflow_runs":[{"id":11,"event":"pull_request"}]}`}, interrupted},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, merges := mergeRun(t, script{Graphql: []step{notQueued, tt.removal}, Runs: []step{tt.runs}, Jobs: []step{tt.jobs}})
			if res.Outcome != wire.OutcomeFailed || merges != 1 || !strings.HasPrefix(res.Detail, "The merge queue removed the pull request: ") {
				t.Fatalf("%d merge calls, got %+v", merges, res)
			}
			if want := tt.name == "merge conflict"; res.Conflict != want {
				t.Errorf("conflict = %v, want %v", res.Conflict, want)
			}
		})
	}
	// A script on the fake clock names every answer: nothing is filled in.
	clean := []step{mergeStateStep("OPEN", "MERGEABLE", "CLEAN", false)}
	mergeMessage := []step{{Stdout: "COMMIT_MESSAGES\n"}}
	t.Run("timeout during the second wait", func(t *testing.T) {
		res, all := mergeOnFakeClock(t, mergeScript(script{Graphql: []step{notQueued, first, first, entry}, Runs: []step{queueRuns()}, Jobs: []step{interrupted}, Repo: mergeMessage, MergeState: clean, Rules: noRules(), Branch: noProtection()}), newChecker(), 3*time.Second)
		merges := mergeCalls(t, all)
		if res.Outcome != wire.OutcomeTimeout || merges != 2 || !strings.Contains(res.Detail, jobLink) ||
			!strings.HasSuffix(res.Detail, "a second time.\nno result after 3s") {
			t.Fatalf("%d merge calls, got %+v", merges, res)
		}
	})
	t.Run("timeout before the second try keeps the note out of the list", func(t *testing.T) {
		// The text loses the sign-off, and the checks after the edit never end.
		signed := view("OPEN", "abc", "Why.\n\n"+ownSignoff)
		res, _ := mergeOnFakeClock(t, script{
			View: []step{signed, signed, view("OPEN", "abc", "Why.")}, Checks: []step{list("c", "pass"), list("c", "pending")},
			Merge: []step{{}}, Repo: []step{{Stdout: "PR_BODY\n"}}, Edit: []step{{}},
			Graphql: []step{notQueued, first}, Runs: []step{queueRuns()}, Jobs: []step{interrupted}, MergeState: clean, Rules: noRules(), Branch: noProtection(),
		}, newChecker(), 3*time.Second)
		if res.Outcome != wire.OutcomeTimeout || !strings.HasSuffix(res.Detail, runLine+"\n\nno result after 3s") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("an older removal is not the reason", func(t *testing.T) {
		fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: green, Merge: []step{{}},
			Graphql: []step{queueStep(true, "OPEN", false, 1, "OLD"), queueStep(true, "OPEN", false, 1, "OLD")},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || !strings.HasPrefix(res.Detail, notQueuedLine) || strings.Contains(res.Detail, "OLD") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("never queued", func(t *testing.T) {
		fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: green, Merge: []step{{}},
			Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", false, 0, "")},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || res.Detail != notQueuedLine+" GitHub reports it as MERGEABLE, merge state CLEAN." {
			t.Fatalf("got %+v", res)
		}
	})
	queued := queueStep(true, "OPEN", true, 0, "")
	outside := queueStep(true, "OPEN", false, 0, "")
	removedByMerge := queueStep(true, "OPEN", false, 1, "merged")
	merged := queueStep(true, "MERGED", false, 1, "merged")
	for _, tc := range []struct {
		name  string
		looks []step // the looks after the merge command
	}{
		{"removed by the merge", []step{queued, removedByMerge, merged}},
		{"the merge shows late", []step{queued, removedByMerge, removedByMerge, removedByMerge, merged}},
		{"entry gone, no removal event yet", []step{queued, outside, merged}},
		{"back in the queue", []step{outside, queued, outside, merged}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeGH(t, script{
				View: []step{view("OPEN", "abc", "")}, Checks: green, Merge: []step{{}},
				Graphql: append([]step{outside}, tc.looks...),
			}, true)
			if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeOK {
				t.Fatalf("got %+v", res)
			}
		})
	}
	t.Run("closed in the queue", func(t *testing.T) {
		fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: green, Merge: []step{{}},
			Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", true, 0, ""), queueStep(true, "CLOSED", false, 0, "")},
		}, true)
		if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeFailed {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("merge command fails", func(t *testing.T) {
		fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: green, Merge: []step{{Stderr: "Head branch was modified", Exit: 1}},
			Graphql: []step{queueStep(true, "OPEN", false, 0, "")},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "Head branch was modified") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("the query fails", func(t *testing.T) {
		dir := fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: green, Merge: []step{{}},
			Graphql: []step{{Stderr: "boom", Exit: 1}},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "boom") || hasMergeCall(calls(t, dir)) {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("red checks", func(t *testing.T) {
		dir := fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: []step{list("build", "fail")}, Merge: []step{{}},
			Graphql: []step{queueStep(true, "OPEN", false, 0, "")},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || hasMergeCall(calls(t, dir)) {
			t.Fatalf("got %+v", res)
		}
	})
}

func TestMergeWithQueueSignsOffTheText(t *testing.T) {
	queued := func(views ...step) script {
		return script{
			View: views, Checks: []step{list("check / all", "pass")}, Merge: []step{{}}, Edit: []step{{}},
			Repo:    []step{{Stdout: "PR_BODY\n"}},
			Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")},
		}
	}
	const other = "Signed-off-by: Bob <b@example.com>"
	texts := []struct {
		name, body string
		// want is the text of the edit, empty when the text stays.
		want string
	}{
		{"without the line", "Why.\n\n- [x] tests  \n", "Why.\n\n- [x] tests\n\n" + ownSignoff},
		{"empty", "", ownSignoff},
		{
			"an AI line and the sign-off of another person",
			"Why.\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)\n\n" + other,
			"Why.\n\n\n" + other + "\n" + ownSignoff,
		},
		{"an AI line next to the own line", "Why.\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n" + ownSignoff, "Why.\n\n" + ownSignoff},
		{"with the line", "Why.\n\n" + ownSignoff, ""},
		{"with the line, CRLF and white space", "Why. \r\n\r\n" + ownSignoff + " \r\n", ""},
		{"a value that gh -F would read as a file", "@/etc/hostname", "@/etc/hostname\n\n" + ownSignoff},
	}
	for _, tt := range texts {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeGH(t, queued(view("OPEN", "abc", tt.body)), true)
			if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeOK {
				t.Fatalf("got %+v", res)
			}
			var edits [][]string
			merged := false
			for _, c := range calls(t, dir) {
				switch {
				case slices.Contains(c, "PATCH"):
					if merged {
						t.Error("the text was edited after the pull request was queued")
					}
					edits = append(edits, c)
				case hasMergeCall([][]string{c}):
					merged = true
				}
			}
			if !merged {
				t.Fatal("the pull request was not queued")
			}
			var want [][]string
			if tt.want != "" {
				want = [][]string{{"api", "-X", "PATCH", "repos/example/shop/pulls/42", "-f", "body=" + tt.want}}
			}
			if diff := cmp.Diff(want, edits); diff != "" {
				t.Errorf("edits (-want +got):\n%s", diff)
			}
		})
	}
	t.Run("the newer text is edited", func(t *testing.T) {
		dir := fakeGH(t, queued(view("OPEN", "abc", "Old."), view("OPEN", "abc", "New.")), true)
		if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		if edit := findCall(calls(t, dir), "PATCH"); !slices.Contains(edit, "body=New.\n\n"+ownSignoff) {
			t.Errorf("edit call %q", edit)
		}
	})
	stops := []struct {
		name     string
		change   func(*script)
		identity bool
		outcome  string
		detail   string
		edited   bool
	}{
		{"the edit fails", func(s *script) { s.Edit = []step{{Stderr: "HTTP 422", Exit: 1}} }, true, wire.OutcomeError, "HTTP 422", true},
		{"no git identity", func(*script) {}, false, wire.OutcomeError, "git config user.name", false},
		{"the setting is not readable", func(s *script) { s.Repo = []step{{Stdout: "\n"}} }, true, wire.OutcomeError, "cannot read the merge settings", false},
		{"reading the setting fails", func(s *script) { s.Repo = []step{{Stderr: "HTTP 502", Exit: 1}} }, true, wire.OutcomeError, "HTTP 502", false},
		{"a check turns red after the edit", func(s *script) { s.Checks = []step{list("c", "pass"), list("c", "fail")} }, true, wire.OutcomeFailed, "Checks failed: c", true},
	}
	for _, tt := range stops {
		t.Run(tt.name, func(t *testing.T) {
			s := queued(view("OPEN", "abc", "Why."))
			tt.change(&s)
			dir := fakeGH(t, s, tt.identity)
			res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, tt.detail) {
				t.Fatalf("got %+v", res)
			}
			all := calls(t, dir)
			if hasMergeCall(all) {
				t.Error("the pull request was queued")
			}
			if got := findCall(all, "PATCH") != nil; got != tt.edited {
				t.Errorf("edited: %t, want %t", got, tt.edited)
			}
		})
	}
	t.Run("already in the queue", func(t *testing.T) {
		s := queued(view("OPEN", "abc", "Why."))
		s.Graphql = []step{queueStep(true, "OPEN", true, 0, ""), queueStep(true, "MERGED", false, 0, "")}
		dir := fakeGH(t, s, true)
		if res := run(t, newChecker(), gen.MergePullRequest, checkTimeout); res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		all := calls(t, dir)
		if findCall(all, "squash_merge_commit_message") != nil || findCall(all, "PATCH") != nil {
			t.Error("a queued pull request was read or edited")
		}
	})
}

// rebaser stands in for the rebase of the runner and records its calls.
type rebaser struct {
	head  string
	err   error
	calls []string
}

func (r *rebaser) rebase(_ context.Context, branch, base, headSHA string) (string, error) {
	r.calls = append(r.calls, branch+" "+base+" "+headSHA)
	return r.head, r.err
}

func TestMergeWithRebase(t *testing.T) {
	green := []step{list("c", "pass")}
	tests := []struct {
		name    string
		script  script
		rebase  *rebaser
		outcome string
		detail  string
		// pinned is the head the squash merge names, empty when there is none.
		pinned string
	}{
		{
			name: "behind: rebase, wait for the new head and its checks, squash",
			script: script{
				// merge start, poll (old head), poll (new head), checks of the new
				// head (pending, then pass), re-read, after merge.
				View: []step{
					view("OPEN", "old", ""), view("OPEN", "old", ""), view("OPEN", "new", ""),
					view("OPEN", "new", ""), view("OPEN", "new", ""), view("OPEN", "new", "Why."), view("MERGED", "new", ""),
				},
				Checks: []step{list("c", "pass"), list("c", "pending"), list("c", "pass")},
			},
			rebase: &rebaser{head: "new"}, outcome: wire.OutcomeOK, pinned: "new",
		},
		{
			name:   "a conflict",
			script: script{View: []step{view("OPEN", "old", "")}, Checks: green},
			rebase: &rebaser{err: workspace.ErrConflict}, outcome: wire.OutcomeFailed, detail: "conflicts with its base branch",
		},
		{
			name:   "another error",
			script: script{View: []step{view("OPEN", "old", "")}, Checks: green},
			rebase: &rebaser{err: errors.New("gpg failed to sign the data")}, outcome: wire.OutcomeError, detail: "gpg failed to sign the data",
		},
		{
			name:   "merged during the rebase, the push fails",
			script: script{View: []step{view("OPEN", "old", ""), view("MERGED", "old", "")}, Checks: green},
			rebase: &rebaser{err: errors.New("cannot lock ref")}, outcome: wire.OutcomeOK, detail: "already merged",
		},
		{
			name:   "merged during the rebase, which conflicts",
			script: script{View: []step{view("OPEN", "old", ""), view("MERGED", "old", "")}, Checks: green},
			rebase: &rebaser{err: workspace.ErrConflict}, outcome: wire.OutcomeOK, detail: "already merged",
		},
		{
			name:   "closed during the rebase, the push fails",
			script: script{View: []step{view("OPEN", "old", ""), view("CLOSED", "old", "")}, Checks: green},
			rebase: &rebaser{err: errors.New("cannot lock ref")}, outcome: wire.OutcomeFailed, detail: "pull request is closed",
		},
		{
			name:   "closed during the rebase, which conflicts",
			script: script{View: []step{view("OPEN", "old", ""), view("CLOSED", "old", "")}, Checks: green},
			rebase: &rebaser{err: workspace.ErrConflict}, outcome: wire.OutcomeFailed, detail: "pull request is closed",
		},
		{
			name:   "the push fails and the state cannot be read",
			script: script{View: []step{view("OPEN", "old", ""), {Stderr: "HTTP 502", Exit: 1}}, Checks: green},
			rebase: &rebaser{err: errors.New("cannot lock ref")}, outcome: wire.OutcomeError, detail: "cannot lock ref",
		},
		{
			name:   "the new head turns red",
			script: script{View: []step{view("OPEN", "old", ""), view("OPEN", "new", "")}, Checks: []step{list("c", "pass"), list("c", "fail")}},
			rebase: &rebaser{head: "new"}, outcome: wire.OutcomeFailed, detail: "Checks failed: c",
		},
		{
			name:   "somebody else pushed instead",
			script: script{View: []step{view("OPEN", "old", ""), view("OPEN", "third", "")}, Checks: green},
			rebase: &rebaser{head: "new"}, outcome: wire.OutcomeFailed, detail: "somebody else pushed",
		},
		{
			name: "somebody else pushed during the checks",
			script: script{
				View:   []step{view("OPEN", "old", ""), view("OPEN", "new", ""), view("OPEN", "new", ""), view("OPEN", "third", "")},
				Checks: green,
			},
			rebase: &rebaser{head: "new"}, outcome: wire.OutcomeFailed, detail: "somebody else pushed",
		},
		{
			name:    "no rebase function",
			script:  script{View: []step{view("OPEN", "old", "")}, Checks: green},
			outcome: wire.OutcomeError, detail: "cannot rebase",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.script.Merge, tt.script.Compare = []step{{}}, behind()
			dir := fakeGH(t, tt.script, true)
			req := checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: checkTimeout}
			if tt.rebase != nil {
				req.Rebase = tt.rebase.rebase
			}
			res, err := newChecker().Run(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, tt.detail) {
				t.Fatalf("got %+v", res)
			}
			if want := tt.name == "a conflict"; res.Conflict != want {
				t.Errorf("conflict = %v, want %v", res.Conflict, want)
			}
			if tt.rebase != nil && !slices.Equal(tt.rebase.calls, []string{"windkraft/1 main old"}) {
				t.Errorf("rebase calls %q", tt.rebase.calls)
			}
			all := calls(t, dir)
			if findCall(all, "pr update") != nil {
				t.Error("GitHub was asked to rebase")
			}
			merge := strings.Join(findCall(all, "pr merge"), "\x00")
			switch {
			case tt.pinned == "" && merge != "":
				t.Errorf("merge call %q", merge)
			case tt.pinned != "" && (!strings.Contains(merge, "--squash") || !strings.Contains(merge, "--match-head-commit\x00"+tt.pinned)):
				t.Errorf("merge call %q", merge)
			}
		})
	}
	t.Run("behind with pending checks: wait, then rebase", func(t *testing.T) {
		dir := fakeGH(t, script{
			// merge start, the wait and the look after it, the new head, its
			// wait and the look after it, after merge.
			View: []step{
				view("OPEN", "old", ""), view("OPEN", "old", ""), view("OPEN", "old", ""), view("OPEN", "new", ""),
				view("OPEN", "new", ""), view("OPEN", "new", ""), view("MERGED", "new", ""),
			},
			Checks: []step{list("c", "pending"), list("c", "pass")}, Merge: []step{{}}, Compare: behind(),
		}, true)
		var passed bool
		req := checks.Request{
			Confirm: confirmYes,
			Action:  gen.MergePullRequest, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: checkTimeout,
			Rebase: func(context.Context, string, string, string) (string, error) {
				// The second look at the checks is the one that passed.
				looks := 0
				for _, c := range calls(t, dir) {
					if line := strings.Join(c, " "); strings.HasPrefix(line, "pr checks") && !strings.Contains(line, "--help") {
						looks++
					}
				}
				passed = looks == 2
				return "new", nil
			},
		}
		res, err := newChecker().Run(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != wire.OutcomeOK || !passed {
			t.Fatalf("got %+v, rebase after the checks passed: %v", res, passed)
		}
		merge := strings.Join(findCall(calls(t, dir), "pr merge"), "\x00")
		if !strings.Contains(merge, "--match-head-commit\x00new") {
			t.Errorf("merge call %q", merge)
		}
	})
	t.Run("behind and conflicting: no rebase", func(t *testing.T) {
		fakeGH(t, script{
			View:   []step{{Stdout: `{"state":"OPEN","headRefOid":"old","headRefName":"windkraft/1","baseRefName":"main","body":"","mergeable":"CONFLICTING"}`}},
			Checks: []step{list("c", "pass")}, Merge: []step{{}}, Compare: behind(),
		}, true)
		rebased := &rebaser{head: "new"}
		res, err := newChecker().Run(t.Context(), checks.Request{
			Action: gen.MergePullRequest, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: checkTimeout, Rebase: rebased.rebase,
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != wire.OutcomeFailed || !res.Conflict || len(rebased.calls) != 0 {
			t.Fatalf("got %+v, rebase calls %q", res, rebased.calls)
		}
	})
	t.Run("the compare fails", func(t *testing.T) {
		dir := fakeGH(t, script{
			View: []step{view("OPEN", "old", "")}, Checks: []step{list("c", "pass")}, Merge: []step{{}},
			Graphql: noQueue(), Compare: []step{{Stderr: "HTTP 404", Exit: 1}},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeError || hasMergeCall(calls(t, dir)) {
			t.Fatalf("got %+v", res)
		}
	})
}

func TestMergeBody(t *testing.T) {
	t.Parallel()
	const sign = "Signed-off-by: Me <me@example.com>"
	tests := []struct{ name, body, want string }{
		{"empty", "", sign},
		{"plain", "Why.", "Why.\n\n" + sign},
		{"keeps people", "Why.\n\nCo-authored-by: Alice <a@example.com>\nSigned-off-by: Bob <b@example.com>", "Why.\n\nCo-authored-by: Alice <a@example.com>\nSigned-off-by: Bob <b@example.com>\n" + sign},
		{"drops AI trailers", "Why.\n\nCo-Authored-By: Claude <noreply@anthropic.com>\nco-authored-by: GitHub Copilot <c@example.com>", "Why.\n\n" + sign},
		{"keeps a person whose name holds a short word", "Why.\n\nCo-authored-by: Rai Kowalski <rai@example.com>\nCo-authored-by: Ali <ali@example.com>", "Why.\n\nCo-authored-by: Rai Kowalski <rai@example.com>\nCo-authored-by: Ali <ali@example.com>\n\n" + sign},
		{"keeps text that mentions AI and generated", "This AI feature generated with care a report.\nGenerated tests were added.", "This AI feature generated with care a report.\nGenerated tests were added.\n\n" + sign},
		{"drops a robot line", "Why.\n🤖 Made by a bot", "Why.\n\n" + sign},
		{"drops generated lines", "Why.\n\n🤖 Generated with [Claude Code](https://claude.com/claude-code)", "Why.\n\n" + sign},
		{"keeps emoji of people", "Why 🤖 robots.", "Why 🤖 robots.\n\n" + sign},
		{"own sign-off once", "Why.\n\n" + sign, "Why.\n\n" + sign},
		{"own sign-off once with CRLF", "Why.\r\n\r\n" + sign + " \r\n", "Why.\n\n" + sign},
		{"keeps a person named Claude as author line in text", "Claude wrote this chapter.", "Claude wrote this chapter.\n\n" + sign},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := checks.MergeBody(tt.body, sign); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMergeWithoutChecksWhenAllowed(t *testing.T) {
	s := script{
		View:   []step{view("OPEN", "abc", ""), view("MERGED", "abc", "")},
		Checks: []step{{Stdout: "[]"}}, Merge: []step{{}},
	}
	dir := fakeGH(t, s, true)
	c := newChecker()
	c.Opts.AllowMergeWithoutChecks = true
	res := run(t, c, gen.MergePullRequest, checkTimeout)
	if res.Outcome != wire.OutcomeOK || !hasMergeCall(calls(t, dir)) {
		t.Fatalf("got %+v", res)
	}
}

const (
	headSHA     = "0123456789abcdef0123456789abcdef01234567"
	graphqlRefu = "GraphQL: Resource not accessible by personal access token (node.statusCheckRollup.nodes.0.commit.statusCheckRollup)"
)

// refused is what gh pr checks answers for a fine-grained token.
func refused() []step { return []step{{Stderr: graphqlRefu, Exit: 1}} }

func runsStep(runs ...map[string]any) step {
	b, _ := json.Marshal(map[string]any{"workflow_runs": runs})
	return step{Stdout: string(b)}
}

func runOf(workflow int, name string, number, attempt int, status, conclusion string) map[string]any {
	var c any
	if conclusion != "" {
		c = conclusion
	}
	return map[string]any{"id": workflow*1000 + number, "workflow_id": workflow, "name": name, "run_number": number, "run_attempt": attempt, "status": status, "conclusion": c}
}

func statusesStep(pairs ...string) step {
	var all []map[string]any
	for i := 0; i+1 < len(pairs); i += 2 {
		all = append(all, map[string]any{"id": i/2 + 1, "context": pairs[i], "state": pairs[i+1]})
	}
	b, _ := json.Marshal(map[string]any{"statuses": all})
	return step{Stdout: string(b)}
}

func TestChecksThroughRESTForAFineGrainedToken(t *testing.T) {
	open := view("OPEN", headSHA, "")
	apiCalls := func(all [][]string) (n int) {
		for _, c := range all {
			if len(c) > 0 && c[0] == "api" {
				n++
			}
		}
		return n
	}
	t.Run("green runs and statuses end ok and the REST calls name the head commit", func(t *testing.T) {
		dir := fakeGH(t, script{
			View: []step{open}, Checks: refused(),
			Runs: []step{runsStep(runOf(1, "ci", 3, 1, "completed", "success"), runOf(2, "docs", 1, 1, "completed", "skipped"))}, Statuses: []step{statusesStep("legacy/ci", "success")},
		}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		joined := ""
		for _, c := range calls(t, dir) {
			joined += strings.Join(c, " ") + "\n"
		}
		for _, want := range []string{"api repos/example/shop/actions/runs?head_sha=" + headSHA + "&per_page=100&page=1", "api repos/example/shop/commits/" + headSHA + "/status?per_page=100&page=1"} {
			if !strings.Contains(joined, want) {
				t.Errorf("calls lack %q:\n%s", want, joined)
			}
		}
		if strings.Count(joined, "pr checks") != 1 {
			t.Errorf("the second gh pr checks call must be skipped:\n%s", joined)
		}
	})
	t.Run("a failed workflow run fails and is named", func(t *testing.T) {
		fakeGH(t, script{
			View: []step{open}, Checks: refused(), Jobs: []step{notFound},
			Runs: []step{runsStep(runOf(1, "ci", 1, 1, "completed", "success"), runOf(2, "e2e", 1, 2, "completed", "failure"))}, Statuses: []step{statusesStep()},
		}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "e2e") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a failed commit status fails", func(t *testing.T) {
		fakeGH(t, script{View: []step{open}, Checks: refused(), Runs: []step{runsStep()}, Statuses: []step{statusesStep("ext/lint", "error")}}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "ext/lint") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a run in progress waits and then ends ok", func(t *testing.T) {
		fakeGH(t, script{
			View: []step{open}, Checks: refused(),
			Runs:     []step{runsStep(runOf(1, "ci", 1, 1, "in_progress", "")), runsStep(runOf(1, "ci", 1, 1, "completed", "success"))},
			Statuses: []step{statusesStep()},
		}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("only the newest run of a workflow counts", func(t *testing.T) {
		fakeGH(t, script{
			View: []step{open}, Checks: refused(), Jobs: []step{notFound},
			Runs: []step{runsStep(runOf(1, "ci", 1, 1, "completed", "failure"), runOf(1, "ci", 1, 2, "completed", "success"), runOf(2, "lint", 4, 1, "completed", "success"), runOf(2, "lint", 3, 2, "completed", "failure"))}, Statuses: []step{statusesStep()},
		}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("nothing from REST is the no-checks case", func(t *testing.T) {
		fakeGH(t, script{View: []step{open}, Checks: refused(), Runs: []step{runsStep()}, Statuses: []step{statusesStep()}}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "no checks reported") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a refusal of REST ends with the hint", func(t *testing.T) {
		fakeGH(t, script{View: []step{open}, Checks: refused(), Runs: []step{{Stderr: "gh: Resource not accessible by personal access token (HTTP 403)", Exit: 1}}}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeError || !strings.HasSuffix(res.Detail, "give it Actions: read and Commit statuses: read, then run windkraft-runner check.") || !strings.Contains(res.Detail, "HTTP 403") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("another REST error has no hint", func(t *testing.T) {
		fakeGH(t, script{View: []step{open}, Checks: refused(), Runs: []step{{Stderr: "HTTP 502", Exit: 1}}}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeError || strings.Contains(res.Detail, "windkraft-runner check") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("no head commit is an error", func(t *testing.T) {
		fakeGH(t, script{View: []step{view("OPEN", "", "")}, Checks: refused()}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "did not name the head commit") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("without the GraphQL error only the runs are read through gh api", func(t *testing.T) {
		dir := fakeGH(t, script{View: []step{open}, Checks: []step{list("build", "pass")}}, true)
		if res := run(t, newChecker(), gen.WaitForCi, checkTimeout); res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		// The workflow runs and the two sources of the required checks.
		if n := apiCalls(calls(t, dir)); n != 3 {
			t.Fatalf("%d gh api calls", n)
		}
	})
	t.Run("a red workflow that is also red on the base branch is named", func(t *testing.T) {
		fakeGH(t, script{
			View:     []step{viewOnMain(headSHA)},
			Checks:   refused(),
			Commit:   []step{commitStep(baseSHA)},
			Jobs:     []step{notFound},
			Runs:     []step{runsStep(runOf(1, "ci", 1, 1, "completed", "success"), runOf(2, "e2e", 1, 2, "completed", "failure")), runsStep(runOf(2, "e2e", 1, 2, "completed", "failure")), runsStep(runOf(2, "e2e", 7, 1, "completed", "failure"))},
			Statuses: []step{statusesStep(), statusesStep()},
		}, true)
		res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || res.Detail != "Checks failed: e2e (also red on main). They were repeated once for this commit." {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("merge goes through with REST checks", func(t *testing.T) {
		dir := fakeGH(t, script{
			View: []step{open, view("MERGED", headSHA, "")}, Checks: refused(), Merge: []step{{}},
			Runs: []step{runsStep(runOf(1, "ci", 1, 1, "completed", "success"))}, Statuses: []step{statusesStep()},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeOK || !hasMergeCall(calls(t, dir)) {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("merge stops on a red run", func(t *testing.T) {
		dir := fakeGH(t, script{
			View: []step{open}, Checks: refused(), Merge: []step{{}},
			Runs: []step{runsStep(runOf(1, "ci", 1, 1, "completed", "timed_out"))}, Statuses: []step{statusesStep()},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		if res.Outcome != wire.OutcomeFailed || hasMergeCall(calls(t, dir)) {
			t.Fatalf("got %+v", res)
		}
	})
}

// mergeStateStep answers the read of the merge state.
func mergeStateStep(state, mergeable, status string, autoMerge bool) step {
	pr := map[string]any{"state": state, "mergeable": mergeable, "mergeStateStatus": status, "autoMergeRequest": nil}
	if autoMerge {
		pr["autoMergeRequest"] = map[string]string{"mergeMethod": "SQUASH"}
	}
	b, _ := json.Marshal(pr)
	return step{Stdout: string(b)}
}

// countCalls counts the calls that hold word.
func countCalls(all [][]string, word string) int {
	n := 0
	for _, c := range all {
		if strings.Contains(strings.Join(c, " "), word) {
			n++
		}
	}
	return n
}

func TestMergeOutsideTheQueue(t *testing.T) {
	const conflict = "The pull request conflicts with its base branch"
	const unnamed = "The merge queue removed the pull request; GitHub named no reason."
	outside := queueStep(true, "OPEN", false, 0, "")
	unknown := mergeStateStep("OPEN", "UNKNOWN", "UNKNOWN", false)
	conflicting := mergeStateStep("OPEN", "CONFLICTING", "DIRTY", false)
	blocked := mergeStateStep("OPEN", "MERGEABLE", "BLOCKED", false)
	broken := step{Stderr: "boom", Exit: 1}
	tests := []struct {
		name    string
		removal step
		states  []step
		outcome string
		want    []string
		// looks is the number of reads of the merge state, with the one that
		// looks for auto-merge after an outcome other than ok.
		looks int
	}{
		{"conflict", outside, []step{conflicting}, wire.OutcomeFailed, []string{notQueuedLine, conflict}, 2},
		{"blocked", outside, []step{blocked}, wire.OutcomeFailed, []string{notQueuedLine + " GitHub reports it as MERGEABLE, merge state BLOCKED."}, 2},
		{"unknown, then a conflict", outside, []step{unknown, conflicting}, wire.OutcomeFailed, []string{conflict}, 3},
		{"unknown until the looks end", outside, []step{unknown}, wire.OutcomeFailed, []string{"reports it as UNKNOWN, merge state UNKNOWN."}, 4},
		{"a failed read, then a conflict", outside, []step{broken, conflicting}, wire.OutcomeFailed, []string{conflict}, 3},
		{"the state cannot be read", outside, []step{broken}, wire.OutcomeFailed, []string{notQueuedLine + " The merge state could not be read: ", "boom"}, 4},
		{"an answer without a state", outside, []step{{Stdout: "{}"}}, wire.OutcomeFailed, []string{notQueuedLine + " The merge state could not be read: ", "holds no state"}, 4},
		{"removed without a reason", queueStep(true, "OPEN", false, 1, ""), []step{blocked}, wire.OutcomeFailed, []string{unnamed + " GitHub reports it as MERGEABLE, merge state BLOCKED."}, 2},
		{"merged meanwhile", outside, []step{mergeStateStep("MERGED", "UNKNOWN", "UNKNOWN", false)}, wire.OutcomeOK, []string{"already merged"}, 1},
		{"closed meanwhile", outside, []step{mergeStateStep("CLOSED", "UNKNOWN", "UNKNOWN", false)}, wire.OutcomeFailed, []string{"closed without a merge"}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeGH(t, script{
				View: []step{view("OPEN", "abc", "")}, Checks: []step{list("c", "pass")}, Merge: []step{{}},
				Graphql: []step{outside, tt.removal}, MergeState: tt.states,
			}, true)
			res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
			if res.Outcome != tt.outcome {
				t.Fatalf("got %+v", res)
			}
			if slices.Contains(tt.want, conflict) {
				parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonConflict})
			}
			for _, want := range tt.want {
				if !strings.Contains(res.Detail, want) {
					t.Errorf("detail lacks %q: %q", want, res.Detail)
				}
			}
			if want := slices.Contains(tt.want, conflict); res.Conflict != want {
				t.Errorf("conflict = %v, want %v", res.Conflict, want)
			}
			if tt.removal == outside && strings.Contains(res.Detail, "removed") {
				t.Errorf("detail names a removal: %q", res.Detail)
			}
			if n := countCalls(calls(t, dir), "autoMergeRequest"); n != tt.looks {
				t.Errorf("%d reads of the merge state, want %d", n, tt.looks)
			}
		})
	}
	t.Run("timeout during the looks at UNKNOWN", func(t *testing.T) {
		c := newChecker()
		c.Opts.Poll, c.Opts.MaxErrors = 20*time.Millisecond, 1_000_000
		res, _ := mergeOnFakeClock(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: []step{list("c", "pass")}, Merge: []step{{}},
			Graphql: []step{outside}, MergeState: []step{unknown}, Repo: []step{{Stdout: "COMMIT_MESSAGES\n"}},
			Rules: noRules(), Branch: noProtection(),
		}, c, 2*time.Second)
		if res.Outcome != wire.OutcomeTimeout || res.Detail != notQueuedLine+"\nno result after 2s" {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a conflict after the second try keeps the earlier lines", func(t *testing.T) {
		first := removedStep(1, "failed_checks", baseSHA)
		fakeGH(t, script{
			View: []step{view("OPEN", "abc", "")}, Checks: []step{list("c", "pass")}, Merge: []step{{}},
			Graphql: []step{outside, first, first, removedStepOf(1, 2+otherEvents, "failed_checks", baseSHA)},
			Runs:    []step{queueRuns()}, Jobs: []step{jobs("cancelled", "cancelled")}, // spelling-ok: the value GitHub sends
			MergeState: []step{conflicting},
		}, true)
		res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
		// The removal, its list and the two later events.
		parts := strings.Split(res.Detail, "\n\n")
		if res.Outcome != wire.OutcomeFailed || len(parts) != 4 || !strings.Contains(parts[0], "failed_checks") ||
			!strings.HasPrefix(parts[1], "- The job e2e ") || !strings.Contains(parts[2], "a second time") ||
			!strings.HasPrefix(parts[3], notQueuedLine+" "+conflict) {
			t.Fatalf("got %+v", res)
		}
		parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonConflict})
		if !res.Conflict {
			t.Errorf("no conflict mark: %+v", res)
		}
	})
}

func TestMergeTurnsAutoMergeOff(t *testing.T) {
	const off = "Auto-merge was on and is now off."
	on := mergeStateStep("OPEN", "MERGEABLE", "BLOCKED", true)
	outside := queueStep(true, "OPEN", false, 0, "")
	queued := queueStep(true, "OPEN", true, 0, "")
	green := []step{list("c", "pass")}
	base := func() script {
		return script{View: []step{view("OPEN", "abc", "")}, Checks: green, Merge: []step{{}}, MergeState: []step{on}, DisableAuto: []step{{}}}
	}
	tests := []struct {
		name    string
		change  func(*script)
		outcome string
		want    string
		calls   int
	}{
		{"after failed", func(s *script) { s.Graphql = []step{outside} }, wire.OutcomeFailed, off, 1},
		{"without a queue", func(*script) {}, wire.OutcomeFailed, off, 1},
		{"after red checks", func(s *script) { s.Checks = []step{list("c", "fail")} }, wire.OutcomeFailed, off, 1},
		{"turning it off fails", func(s *script) { s.DisableAuto = []step{{Stderr: "HTTP 502", Exit: 1}} }, wire.OutcomeFailed, "Auto-merge is still on: gh pr merge --disable-auto failed with exit code 1: HTTP 502", 1},
		{"the read fails", func(s *script) { s.MergeState = []step{{Stderr: "boom", Exit: 1}} }, wire.OutcomeFailed, "Auto-merge may still be on: gh pr view", 0},
		{"an answer without a state", func(s *script) { s.MergeState = []step{{Stdout: "{}"}} }, wire.OutcomeFailed, "Auto-merge may still be on: read gh pr view: the answer holds no state", 0},
		{"set on a closed pull request", func(s *script) {
			s.Graphql = []step{outside}
			s.MergeState = []step{mergeStateStep("CLOSED", "UNKNOWN", "UNKNOWN", true)}
		}, wire.OutcomeFailed, "closed without a merge", 0},
		{"not set", func(s *script) { s.MergeState = nil }, wire.OutcomeFailed, "not merged", 0},
		{"merged", func(s *script) { s.Graphql = []step{outside, queueStep(true, "MERGED", false, 0, "")} }, wire.OutcomeOK, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := base()
			tt.change(&s)
			dir := fakeGH(t, s, true)
			res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, tt.want) {
				t.Fatalf("got %+v", res)
			}
			if n := countCalls(calls(t, dir), "--disable-auto"); n != tt.calls {
				t.Errorf("%d calls turn auto-merge off, want %d", n, tt.calls)
			}
		})
	}
	t.Run("after a timeout", func(t *testing.T) {
		s := base()
		s.Graphql, s.DisableAuto = []step{outside, queued}, []step{{}}
		s.Repo, s.Rules, s.Branch = []step{{Stdout: "COMMIT_MESSAGES\n"}}, noRules(), noProtection()
		res, all := mergeOnFakeClock(t, s, newChecker(), 2*time.Second)
		if res.Outcome != wire.OutcomeTimeout || !strings.Contains(res.Detail, off+"\nno result after 2s") {
			t.Fatalf("got %+v", res)
		}
		if n := countCalls(all, "--disable-auto"); n != 1 {
			t.Errorf("%d calls turn auto-merge off, want 1", n)
		}
	})
	t.Run("after a canceled check", func(t *testing.T) {
		s := base()
		s.Graphql = []step{outside, queued}
		dir := fakeGH(t, s, true)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		// Cancel once the pull request waits in the queue.
		go func() {
			for ctx.Err() == nil {
				data, _ := os.ReadFile(filepath.Join(dir, "calls.log")) //nolint:gosec // a path of the test
				if strings.Contains(string(data), "--match-head-commit") {
					cancel()
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
		_, err := newChecker().Run(ctx, checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: checkTimeout})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error %v", err)
		}
		if n := countCalls(calls(t, dir), "--disable-auto"); n != 1 {
			t.Errorf("%d calls turn auto-merge off, want 1", n)
		}
	})
}

func TestMergeNeedsTheConfirmationOfTheServer(t *testing.T) {
	green := script{
		View:   []step{view("OPEN", "deadbeef", ""), view("MERGED", "deadbeef", "")},
		Checks: []step{list("check / all", "pass")},
		Merge:  []step{{}},
	}
	t.Run("without a way to confirm", func(t *testing.T) {
		dir := fakeGH(t, green, true)
		res := runConfirm(t, newChecker(), nil)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "no way to confirm") {
			t.Fatalf("got %+v", res)
		}
		if hasMergeCall(calls(t, dir)) {
			t.Fatal("merged without a confirmation")
		}
	})
	t.Run("the server says no", func(t *testing.T) {
		dir := fakeGH(t, green, true)
		res := runConfirm(t, newChecker(), func(context.Context) error { return errors.New("not responsible") })
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "not responsible") || !strings.Contains(res.Detail, "not merged") {
			t.Fatalf("got %+v", res)
		}
		if hasMergeCall(calls(t, dir)) {
			t.Fatal("merged although the server did not confirm")
		}
	})
	t.Run("the merge is confirmed once", func(t *testing.T) {
		fakeGH(t, green, true)
		asked := 0
		res := runConfirm(t, newChecker(), func(context.Context) error { asked++; return nil })
		if res.Outcome != wire.OutcomeOK || asked != 1 {
			t.Fatalf("got %+v after %d confirmations", res, asked)
		}
	})
}

func TestMergeThatFailedButHappenedIsOKAfterALook(t *testing.T) {
	// gh reports an error, but the pull request is merged: the look at it decides.
	fakeGH(t, script{
		View:   []step{view("OPEN", "deadbeef", ""), view("MERGED", "deadbeef", "")},
		Checks: []step{list("check / all", "pass")},
		Merge:  []step{{Stderr: "timeout", Exit: 1}},
	}, true)
	asked := 0
	res := runConfirm(t, newChecker(), func(context.Context) error { asked++; return nil })
	if res.Outcome != wire.OutcomeOK || asked != 1 {
		t.Fatalf("got %+v after %d confirmations", res, asked)
	}
}

func TestOSExecTimeoutKeepsPlaywrightBrowsersForMise(t *testing.T) {
	dir := t.TempDir()
	testutil.InstallTool(t, testutil.BuildTool(t, "fakemise"), dir, "mise")
	t.Setenv("PATH", dir)
	t.Setenv("PLAYWRIGHT_SKIP_BROWSER_GC", "0")
	run := checks.OSExecTimeout(dir, time.Minute)
	out, err := run(t.Context(), "mise", "-C", dir, "install")
	if err != nil || out.ExitCode != 0 || out.Stdout != "1" {
		t.Fatalf("mise install = %+v, %v, want 1 on stdout", out, err)
	}
}

func TestResolvePullRequest(t *testing.T) {
	const renamed = "https://github.com/example/store/pull/42"
	const lookup = "could not check whether the pull request is in the repository of the project"
	id := step{Stdout: "123\n"}
	for _, tt := range []struct {
		name, url string
		replies   []step
		problem   string
	}{
		{"same", prURL, nil, ""},
		{"rename", renamed, []step{id, id}, ""},
		{"transfer", "https://github.com/other/shop/pull/42", []step{id, id}, ""},
		{"foreign", renamed, []step{id, {Stdout: "456"}}, checks.ErrOtherRepository.Error()},
		{"project unavailable", renamed, []step{notFound}, lookup},
		{"other unavailable", renamed, []step{id, notFound}, lookup},
		{"invalid ID", renamed, []step{{Stdout: "null"}}, lookup},
		{"zero", renamed, []step{id, {Stdout: "0"}}, lookup},
		{"invalid URL", renamed + "?x", nil, "pull request URL"},
		{"dots", "https://github.com/example/../pull/42", nil, "invalid name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeGH(t, script{Repo: tt.replies}, true)
			pr, err := newChecker().ResolvePullRequest(t.Context(), tt.url, repoURL)
			if tt.problem == "" {
				if err != nil || pr.URL() != prURL {
					t.Fatalf("got %+v, %v", pr, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.problem) || errors.Is(err, checks.ErrOtherRepository) != (tt.name == "foreign") {
				t.Fatalf("got %v, want %s", err, tt.problem)
			}
			got := calls(t, dir)
			if len(got) != len(tt.replies) {
				t.Fatalf("calls: %v", got)
			}
			for i, call := range got {
				path := "repos/example/shop"
				if i == 1 {
					path = "repos/" + strings.TrimSuffix(strings.TrimPrefix(tt.url, "https://github.com/"), "/pull/42")
				}
				if !slices.Equal(call, []string{"api", path, "--jq", ".id"}) {
					t.Errorf("unexpected call %v", call)
				}
			}
		})
	}
}
