// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"encoding/json"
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
	tests := []struct {
		name string
		jobs []workflowJob
		want removalClass
	}{
		// Set up job, checkout, mise, the test, two post steps, Complete job.
		{"time limit reached, as in run 51025852111", []workflowJob{job(canceled, "success", "success", "success", canceled, "success", "success", "success")}, removalInterrupted},
		{"timed out", []workflowJob{job("timed_out", "success", "cancelled")}, removalInterrupted}, // spelling-ok: the value GitHub sends
		{"machine lost", []workflowJob{job("failure", "success", "")}, removalInterrupted},
		{"test failed with a later step skipped", []workflowJob{job("failure", "success", "failure", "skipped")}, removalTestFailed},
		{"setup failed", []workflowJob{job("failure", "failure", "skipped")}, removalTestFailed},
		{"canceled job with a failed step", []workflowJob{job(canceled, "success", "failure")}, removalTestFailed},
		{"one failed test outweighs canceled jobs", []workflowJob{job(canceled, canceled), job("failure", "failure"), job(canceled)}, removalTestFailed},
		{"passed, skipped and running jobs do not count", []workflowJob{job("success", "failure"), job("skipped"), running}, removalUnknown},
		{"no job", nil, removalUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, _ := classifyJobs(tt.jobs); got != tt.want {
				t.Fatalf("class = %d, want %d", got, tt.want)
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
