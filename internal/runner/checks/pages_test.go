// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// pageStep is one page of a list of total items, under its key.
func pageStep(key string, total int, items []map[string]any) step {
	b, _ := json.Marshal(map[string]any{"total_count": total, key: items})
	return step{Stdout: string(b)}
}

// greenRuns are n passed runs, each of its own workflow.
func greenRuns(n int) (out []map[string]any) {
	for i := range n {
		out = append(out, runOf(i+1, "ci", 1, 1, "completed", "success"))
	}
	return out
}

func greenStatuses(n int) (out []map[string]any) {
	for i := range n {
		out = append(out, map[string]any{"id": i + 1, "context": "ext/ok", "state": "success"})
	}
	return out
}

func eventRun(number int, event, conclusion string) map[string]any {
	r := runOf(1, "ci", number, 2, "completed", conclusion)
	r["event"] = event
	return r
}

// cycle repeats the pages of one read, one read after the other.
func cycle(pages ...step) (out []step) {
	for range 500 {
		out = append(out, pages...)
	}
	return out
}

func requested(all [][]string, part string) bool {
	return slices.ContainsFunc(all, func(c []string) bool { return strings.Contains(strings.Join(c, " "), part) })
}

func TestWaitForCIReadsEveryPage(t *testing.T) {
	open := []step{view("OPEN", headSHA, "")}
	green := []step{list("build", "pass")}
	runs100 := pageStep("workflow_runs", 101, greenRuns(100))
	runs101st := pageStep("workflow_runs", 101, []map[string]any{runOf(200, "late", 1, 2, "completed", "failure")})
	statuses100 := pageStep("statuses", 101, greenStatuses(100))
	status101st := pageStep("statuses", 101, []map[string]any{{"id": 101, "context": "ext/late", "state": "failure"}})
	going101st := pageStep("workflow_runs", 101, []map[string]any{runOf(200, "late", 1, 2, "in_progress", "")})
	for _, tt := range []struct {
		name    string
		script  script
		outcome string
		detail  string
		page2   string
	}{
		{
			name:    "REST: the 101st run failed",
			script:  script{Checks: refused(), Runs: cycle(runs100, runs101st), Statuses: []step{statusesStep()}},
			outcome: wire.OutcomeFailed, detail: "late", page2: "/actions/runs?head_sha=" + headSHA + "&per_page=100&page=2",
		},
		{
			name:    "REST: the 101st status failed",
			script:  script{Checks: refused(), Runs: []step{runsStep()}, Statuses: cycle(statuses100, status101st)},
			outcome: wire.OutcomeFailed, detail: "ext/late", page2: "/status?per_page=100&page=2",
		},
		{
			name:    "REST: a run is never listed",
			script:  script{Checks: refused(), Runs: []step{runs100}, Statuses: []step{statusesStep()}},
			outcome: wire.OutcomeError, detail: "GitHub listed 100 of 101 workflow runs", page2: "page=2",
		},
		{
			name:    "REST: a status is never listed",
			script:  script{Checks: refused(), Runs: []step{runsStep()}, Statuses: []step{statuses100}},
			outcome: wire.OutcomeError, detail: "GitHub listed 100 of 101 commit statuses", page2: "page=2",
		},
		{
			name: "REST: a failed push run next to a newer green pull request run",
			script: script{
				Checks: refused(), Statuses: []step{statusesStep()},
				Runs: []step{runsStep(eventRun(1, "push", "failure"), eventRun(2, "pull_request", "success"))},
			},
			outcome: wire.OutcomeFailed, detail: "Checks failed: ci.",
		},
		{
			name: "REST: a workflow failed for both events and is named once",
			script: script{
				Checks: refused(), Statuses: []step{statusesStep()},
				Runs: []step{runsStep(eventRun(1, "push", "failure"), eventRun(2, "pull_request", "failure"))},
			},
			outcome: wire.OutcomeFailed, detail: "Checks failed: ci.",
		},
		{
			name:    "gh: a repeated run on page 2 still runs",
			script:  script{Checks: green, Runs: cycle(runs100, going101st)},
			outcome: wire.OutcomeTimeout, page2: "page=2",
		},
		{
			name:    "gh: a run is never listed",
			script:  script{Checks: green, Runs: []step{runs100}},
			outcome: wire.OutcomeError, detail: "GitHub listed 100 of 101 workflow runs", page2: "page=2",
		},
		{
			name:    "gh: page 2 is refused",
			script:  script{Checks: green, Runs: cycle(runs100, step{Stderr: "gh: Forbidden (HTTP 403)", Exit: 1})},
			outcome: wire.OutcomeError, detail: "Forbidden", page2: "page=2",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.script
			s.View, s.Jobs = open, []step{jobsStep()}
			// Short enough that the pages of cycle last until the timeout.
			res, all := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, time.Second)
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, tt.detail) {
				t.Fatalf("got %+v", res)
			}
			if tt.page2 != "" && !requested(all, tt.page2) {
				t.Errorf("no call with %q", tt.page2)
			}
		})
	}
}

func TestFailedFirstReadsEveryPageOfJobs(t *testing.T) {
	job := func(id int, name, conclusion string) []map[string]any {
		return []map[string]any{{"id": id, "name": name, "status": "completed", "conclusion": conclusion}}
	}
	res, _ := runOnFakeClock(t, script{
		View: []step{view("OPEN", headSHA, "")}, Checks: []step{list("build", "pass")},
		Runs: []step{runsStep(runOf(1, "ci", 1, 2, "completed", "success"))},
		Jobs: []step{pageStep("jobs", 2, job(1, "build", "success")), pageStep("jobs", 2, job(2, "lint", "failure"))},
	}, newChecker(), gen.WaitForCi, time.Minute)
	if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: lint." {
		t.Fatalf("got %+v", res)
	}
}

func TestRedOnBaseReadsEveryPage(t *testing.T) {
	checkRun := func(id int, name, conclusion string) []map[string]any {
		return []map[string]any{{"id": id, "name": name, "status": "completed", "conclusion": conclusion}}
	}
	status := func(id int, name, state string) []map[string]any {
		return []map[string]any{{"id": id, "context": name, "state": state}}
	}
	res, _ := runOnFakeClock(t, script{
		View: []step{viewOnMain("abc123")}, Checks: []step{list("e2e", "fail", "ext/lint", "fail")},
		Commit:    []step{commitStep(baseSHA)},
		CheckRuns: []step{pageStep("check_runs", 2, checkRun(1, "build", "success")), pageStep("check_runs", 2, checkRun(2, "e2e", "failure"))},
		Statuses:  []step{pageStep("statuses", 2, status(1, "ext/ok", "success")), pageStep("statuses", 2, status(2, "ext/lint", "failure"))},
	}, newChecker(), gen.WaitForCi, time.Minute)
	if res.Outcome != wire.OutcomeFailed || res.Detail != "Checks failed: e2e (also red on main), ext/lint (also red on main)" {
		t.Fatalf("got %+v", res)
	}
}

func TestMergeQueueRemovalReadsEveryPageOfRuns(t *testing.T) {
	run := func(id int, conclusion string) []map[string]any {
		r := runOf(id, "ci", 1, 1, "completed", conclusion)
		r["event"] = "merge_group"
		return []map[string]any{r}
	}
	// One look, so a later one cannot stand in for page 2. A short head SHA
	// keeps the read of the runs before the merge out.
	c := newChecker()
	c.Opts.MaxErrors = 1
	res, _ := mergeOnFakeClock(t, script{
		View: []step{view("OPEN", "abc", "")}, Checks: []step{list("build", "pass")}, Merge: []step{{}},
		Repo:    []step{{Stdout: "COMMIT_MESSAGES\n"}},
		Graphql: []step{queueStep(true, "OPEN", false, 0, ""), removedStep(1, "FAILED_CHECKS", baseSHA)},
		Runs:    []step{pageStep("workflow_runs", 2, run(1, "success")), pageStep("workflow_runs", 2, run(2, "failure"))},
		Jobs:    []step{jobs("failure", "failure")},
	}, c, time.Minute)
	if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "The job e2e has a failed step") {
		t.Fatalf("got %+v", res)
	}
}
