// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestClassifyJobs(t *testing.T) {
	t.Parallel()
	// The values of conclusion are the ones GitHub sends.
	const canceled = "cancelled" // spelling-ok: the value GitHub sends
	job := func(conclusion string, steps ...string) workflowJob {
		type step struct {
			Conclusion string `json:"conclusion"`
		}
		var list []step
		for _, s := range steps {
			list = append(list, step{s})
		}
		raw, err := json.Marshal(map[string]any{"status": "completed", "conclusion": conclusion, "steps": list})
		if err != nil {
			t.Fatal(err)
		}
		var j workflowJob
		if err := json.Unmarshal(raw, &j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	running := job("")
	running.Status = "in_progress"
	named := func(id int64, j workflowJob) workflowJob {
		j.ID = id
		return j
	}
	tests := []struct {
		name string
		jobs []workflowJob
		want removalClass
		// ids are the ids of the jobs that come back, in their order.
		ids []int64
	}{
		// Set up job, checkout, mise, the test, two post steps, Complete job.
		{"time limit reached, as in run 51025852111", []workflowJob{job(canceled, "success", "success", "success", canceled, "success", "success", "success")}, removalInterrupted, []int64{0}},
		{"timed out", []workflowJob{job("timed_out", "success", "cancelled")}, removalInterrupted, []int64{0}}, // spelling-ok: the value GitHub sends
		{"machine lost", []workflowJob{job("failure", "success", "")}, removalInterrupted, []int64{0}},
		{"test failed with a later step skipped", []workflowJob{job("failure", "success", "failure", "skipped")}, removalTestFailed, []int64{0}},
		{"setup failed", []workflowJob{job("failure", "failure", "skipped")}, removalTestFailed, []int64{0}},
		{"canceled job with a failed step", []workflowJob{job(canceled, "success", "failure")}, removalTestFailed, []int64{0}},
		{"failed steps come before interrupted jobs", []workflowJob{
			named(1, job(canceled, canceled)), named(2, job("failure", "failure")), named(3, job(canceled)), named(4, job("failure", "failure")),
		}, removalTestFailed, []int64{2, 4, 1, 3}},
		{"passed, skipped and running jobs do not count", []workflowJob{job("success", "failure"), job("skipped"), running}, removalUnknown, nil},
		{"passed jobs are left out", []workflowJob{named(1, job("success")), named(2, job(canceled)), named(3, running)}, removalInterrupted, []int64{2}},
		{"no job", nil, removalUnknown, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, classed := classifyJobs(tt.jobs)
			if got != tt.want {
				t.Fatalf("class = %d, want %d", got, tt.want)
			}
			var ids []int64
			for _, j := range classed {
				ids = append(ids, j.ID)
			}
			if !slices.Equal(ids, tt.ids) {
				t.Fatalf("jobs = %v, want %v", ids, tt.ids)
			}
		})
	}
}

func TestJobList(t *testing.T) {
	t.Parallel()
	pr := PullRequest{Owner: "example", Repo: "shop"}
	const base = "https://github.com/example/shop/actions/runs/"
	// interrupted gives n jobs of a run, with ids from first on.
	interrupted := func(run int64, first, n int) []workflowJob {
		var jobs []workflowJob
		for i := first; i < first+n; i++ {
			jobs = append(jobs, workflowJob{ID: int64(i), RunID: run, Name: "e2e", Status: "completed", Conclusion: "timed_out"})
		}
		return jobs
	}
	items := func(run int64, first, n int) string {
		var b strings.Builder
		for i := first; i < first+n; i++ {
			fmt.Fprintf(&b, "- The job e2e was interrupted before a test failed: %s%d/job/%d\n", base, run, i)
		}
		return b.String()
	}
	link := func(run int64) string { return fmt.Sprintf("- Merge queue run: %s%d", base, run) }
	broken := interrupted(11, 1, 1)
	broken[0].Name = "go\n- test"

	tests := []struct {
		name string
		jobs []workflowJob
		want string
	}{
		{
			"two runs", slices.Concat(interrupted(11, 1, 2), interrupted(12, 3, 1)),
			items(11, 1, 2) + items(12, 3, 1) + link(11) + "\n" + link(12),
		},
		{"10 jobs", interrupted(11, 1, 10), items(11, 1, 10) + link(11)},
		{"11 jobs", interrupted(11, 1, 11), items(11, 1, 10) + "- 1 more job failed or was interrupted.\n" + link(11)},
		{"12 jobs", interrupted(11, 1, 12), items(11, 1, 10) + "- 2 more jobs failed or were interrupted.\n" + link(11)},
		{
			"a run beyond the limit is linked", slices.Concat(interrupted(11, 1, 10), interrupted(12, 11, 2)),
			items(11, 1, 10) + "- 2 more jobs failed or were interrupted.\n" + link(11) + "\n" + link(12),
		},
		{
			"a name with a line break", broken,
			"- The job go - test was interrupted before a test failed: " + base + "11/job/1\n" + link(11),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := jobList(pr, tt.jobs); got != tt.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestOneLine(t *testing.T) {
	t.Parallel()
	if got := oneLine("a\nb\u2028c"); got != "a b c" {
		t.Fatalf("got %q", got)
	}
}
