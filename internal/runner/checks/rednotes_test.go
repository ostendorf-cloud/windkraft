// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

const jobURL = "https://github.com/example/shop/actions/runs/11/job/22"

// linked is list with the link and the workflow of GitHub Actions. items are
// name, bucket and link.
func linked(items ...string) step {
	var all []map[string]string
	for i := 0; i+2 < len(items); i += 3 {
		all = append(all, map[string]string{"name": items[i], "bucket": items[i+1], "link": items[i+2], "workflow": "ci"})
	}
	b, _ := json.Marshal(all)
	return step{Stdout: string(b)}
}

// repeated is a workflow run that had its repeat, so red checks fail at once.
func repeated() []step {
	return []step{{Stdout: `{"workflow_runs":[{"id":11,"workflow_id":1,"run_attempt":2,"status":"completed","conclusion":"failure"}]}`}}
}

// jobLog is the log of a failed step as gh prints it.
func jobLog(lines ...string) step {
	var b strings.Builder
	for i, line := range lines {
		bom := ""
		if i == 0 {
			bom = "\ufeff"
		}
		fmt.Fprintf(&b, "go-test-windows\tRun tests\t%s2026-12-24T10:21:03.7726128Z %s\n", bom, line)
	}
	return step{Stdout: b.String()}
}

func runList(n int) step {
	var ids []string
	for i := range n {
		ids = append(ids, fmt.Sprintf(`{"databaseId":%d}`, 100+i))
	}
	return step{Stdout: "[" + strings.Join(ids, ",") + "]"}
}

// runJobs is one run whose job go-test-windows ended with conclusion.
func runJobs(conclusion string) step {
	return step{Stdout: `{"jobs":[{"name":"lint","conclusion":"success"},{"name":"go-test-windows","conclusion":"` + conclusion + `"}]}`}
}

// fiveOfSix is a history with one failed run of six.
func fiveOfSix() []step {
	steps := []step{runJobs("success"), runJobs("failure")}
	for range 4 {
		steps = append(steps, runJobs("success"))
	}
	return steps
}

// runCalls counts the calls of gh run by their kind.
func runCalls(all [][]string) (list, jobs, log int) {
	for _, c := range all {
		switch {
		case c[0] != "run":
		case c[1] == "list":
			list++
		case c[len(c)-1] == "--log-failed":
			log++
		default:
			jobs++
		}
	}
	return list, jobs, log
}

const (
	plainRed    = "Checks failed: go-test-windows. They were repeated once for this commit."
	historyLine = "go-test-windows (workflow ci): this job passed in 5 of the last 6 completed runs of ci on main."
)

func TestWaitForCIRedNotes(t *testing.T) {
	red := linked("go-test-windows", "fail", jobURL)
	failLog := jobLog("=== RUN   TestX", "\x1b[31m--- FAIL: TestX\x1b[0m (0.02s)", "    x_test.go:1: boom", "FAIL", "FAIL\texample.com/pkg\t0.1s", " FAIL  src/a.test.ts > adds")
	lines := "\n\n    --- FAIL: TestX (0.02s)\n    FAIL\texample.com/pkg\t0.1s\n     FAIL  src/a.test.ts > adds"
	var many []string
	for i := range 30 {
		many = append(many, fmt.Sprintf("--- FAIL: Test%02d %s", i, strings.Repeat("ü", 300)))
	}
	var capped []string
	for _, line := range many[:10] {
		capped = append(capped, "    "+string([]rune(line)[:200]))
	}

	tests := []struct {
		name   string
		checks []step
		log    step
		list   step
		jobs   []step
		want   string
		// calls are the calls of gh run list, gh run view and --log-failed.
		calls [3]int
	}{
		{
			name: "test lines and history", checks: []step{red}, log: failLog, list: runList(6), jobs: fiveOfSix(),
			want: plainRed + "\n\n" + historyLine + lines, calls: [3]int{1, 6, 1},
		},
		{
			name: "looked up once after a wait", checks: []step{linked("go-test-windows", "pending", jobURL), linked("go-test-windows", "pending", jobURL), red},
			log: failLog, list: runList(6), jobs: fiveOfSix(),
			want: plainRed + "\n\n" + historyLine + lines, calls: [3]int{1, 6, 1},
		},
		{
			name: "no matching line in the log", checks: []step{red}, log: jobLog("Error: exit 1"), list: runList(6), jobs: fiveOfSix(),
			want: plainRed + "\n\n" + historyLine, calls: [3]int{1, 6, 1},
		},
		{
			name: "list of runs fails", checks: []step{red}, log: failLog, list: step{Stderr: "HTTP 502", Exit: 1},
			want: plainRed + "\n\ngo-test-windows (workflow ci):" + lines, calls: [3]int{1, 0, 1},
		},
		{
			name: "one run cannot be read", checks: []step{red}, log: jobLog(), list: runList(2), jobs: []step{runJobs("success"), {Exit: 1}},
			want: plainRed, calls: [3]int{1, 2, 1},
		},
		{
			name: "log fails", checks: []step{red}, log: step{Stderr: "rate limit: API rate limit exceeded", Exit: 1}, list: runList(6), jobs: fiveOfSix(),
			want: plainRed + "\n\n" + historyLine, calls: [3]int{1, 6, 1},
		},
		{
			name: "a run without the job does not count", checks: []step{red}, log: jobLog(), list: runList(3),
			jobs: []step{runJobs("success"), {Stdout: `{"jobs":[]}`}, runJobs("skipped")},
			want: plainRed + "\n\ngo-test-windows (workflow ci): this job passed in 1 of the last 1 completed run of ci on main.", calls: [3]int{1, 3, 1},
		},
		{
			name: "no run", checks: []step{red}, log: jobLog(), list: runList(0),
			want: plainRed + "\n\ngo-test-windows (workflow ci): no completed run of ci on main.", calls: [3]int{1, 0, 1},
		},
		{
			name: "runs that all skipped the job", checks: []step{red}, log: jobLog(), list: runList(6), jobs: []step{runJobs("skipped")},
			want: plainRed + "\n\ngo-test-windows (workflow ci): this job did not run in the last 6 completed runs of ci on main.", calls: [3]int{1, 6, 1},
		},
		{
			name: "one run without the job", checks: []step{red}, log: jobLog(), list: runList(1), jobs: []step{{Stdout: `{"jobs":[]}`}},
			want: plainRed + "\n\ngo-test-windows (workflow ci): this job did not run in the last 1 completed run of ci on main.", calls: [3]int{1, 1, 1},
		},
		{
			name: "many long lines", checks: []step{red}, log: jobLog(many...), list: step{Exit: 1},
			want: plainRed + "\n\ngo-test-windows (workflow ci):\n\n" + strings.Join(capped, "\n"), calls: [3]int{1, 0, 1},
		},
		{
			name: "link of another repository", checks: []step{linked("go-test-windows", "fail", "https://github.com/example/other/actions/runs/11/job/22")},
			want: "",
		},
		{
			name: "link that is no job", checks: []step{linked("go-test-windows", "fail", "https://github.com/example/shop/actions/runs/11")},
			want: plainRed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := fakeGH(t, script{
				View: []step{view("OPEN", baseSHA, "")}, Checks: tt.checks, Runs: repeated(), Jobs: []step{notFound},
				RunLog: []step{tt.log}, RunList: []step{tt.list}, RunJobs: tt.jobs,
			}, false)
			res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
			if res.Outcome != wire.OutcomeFailed || (tt.want != "" && res.Detail != tt.want) {
				t.Errorf("got %s %q, want failed %q", res.Outcome, res.Detail, tt.want)
			}
			var got [3]int
			got[0], got[1], got[2] = runCalls(calls(t, dir))
			if got != tt.calls {
				t.Errorf("calls of list, view and log = %v, want %v", got, tt.calls)
			}
		})
	}
}

func TestRedNotesOfManyChecks(t *testing.T) {
	var items []string
	for _, name := range []string{"a", "b", "c", "d"} {
		items = append(items, name, "fail", jobURL)
	}
	long := jobLog(strings.Split(strings.Repeat("--- FAIL: "+strings.Repeat("x", 190)+"\n", 10), "\n")...)
	dir := fakeGH(t, script{
		View: []step{view("OPEN", baseSHA, "")}, Checks: []step{linked(items...)}, Runs: repeated(), Jobs: []step{notFound},
		RunLog: []step{long}, RunList: []step{runList(1)}, RunJobs: []step{{Stdout: `{"jobs":[]}`}},
	}, false)
	res := run(t, newChecker(), gen.WaitForCi, checkTimeout)
	first, _, _ := strings.Cut(res.Detail, "\n")
	if first != "Checks failed: a, b, c, d. They were repeated once for this commit." {
		t.Errorf("first line = %q", first)
	}
	if len(res.Detail) > 4<<10 || len(res.Detail) < 3<<10 || !utf8.ValidString(res.Detail) {
		t.Errorf("detail has %d bytes", len(res.Detail))
	}
	// One history is read per workflow, one log per check with notes.
	if list, jobs, log := runCalls(calls(t, dir)); list != 1 || jobs != 1 || log != 3 {
		t.Errorf("calls of list, view and log = %d, %d, %d", list, jobs, log)
	}
}

func TestMergeRedNotes(t *testing.T) {
	dir := fakeGH(t, script{
		View: []step{view("OPEN", baseSHA, "")}, Checks: []step{linked("go-test-windows", "fail", jobURL)},
		RunLog: []step{jobLog("--- FAIL: TestX (0.02s)")}, RunList: []step{runList(6)}, RunJobs: fiveOfSix(),
	}, true)
	res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
	want := "Checks failed: go-test-windows\n\n" + historyLine + "\n\n    --- FAIL: TestX (0.02s)"
	if res.Outcome != wire.OutcomeFailed || res.Detail != want {
		t.Errorf("got %s %q, want failed %q", res.Outcome, res.Detail, want)
	}
	if hasMergeCall(calls(t, dir)) {
		t.Error("merged a pull request with a red check")
	}
}

func TestMergeRedNotesAfterRename(t *testing.T) {
	link := strings.Replace(jobURL, "example/shop", "example/store", 1)
	fakeGH(t, script{
		View: []step{renamedView(baseSHA)}, Checks: []step{linked("go-test-windows", "fail", link)},
		RunLog: []step{jobLog("--- FAIL: TestX (0.02s)")}, RunList: []step{runList(6)}, RunJobs: fiveOfSix(),
	}, true)
	res := run(t, newChecker(), gen.MergePullRequest, checkTimeout)
	if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "--- FAIL: TestX") {
		t.Fatalf("got %+v", res)
	}
}
