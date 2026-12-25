// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestMergeReadsTheChangedLines(t *testing.T) {
	open := view("OPEN", "abc123", "")
	merged := view("MERGED", "abc123", "")
	counts := step{Stdout: `{"additions":120,"deletions":7}`}
	green := []step{list("ci", "pass")}
	want := &wire.ChangedLines{Added: 120, Removed: 7}
	tests := []struct {
		name    string
		action  gen.CheckAction
		script  script
		outcome string
		lines   *wire.ChangedLines
		reads   int
	}{
		{
			name: "merge", action: gen.MergePullRequest,
			script: script{View: []step{open, merged}, Checks: green, Merge: []step{{}}}, outcome: wire.OutcomeOK, lines: want, reads: 1,
		},
		{name: "wait for merge", action: gen.WaitForMerge, script: script{View: []step{merged}}, outcome: wire.OutcomeOK, lines: want, reads: 1},
		{name: "already merged", action: gen.MergePullRequest, script: script{View: []step{merged}}, outcome: wire.OutcomeOK, lines: want, reads: 1},
		{
			name: "no lines", action: gen.WaitForMerge,
			script: script{View: []step{merged}, Lines: []step{{Stdout: `{"additions":0,"deletions":0}`}}}, outcome: wire.OutcomeOK, lines: &wire.ChangedLines{}, reads: 1,
		},
		{
			name: "missing field", action: gen.WaitForMerge,
			script: script{View: []step{merged}, Lines: []step{{Stdout: `{"additions":4}`}}}, outcome: wire.OutcomeOK, reads: 1,
		},
		{
			name: "failed read", action: gen.WaitForMerge,
			script: script{View: []step{merged}, Lines: []step{{Stderr: "boom", Exit: 1}}}, outcome: wire.OutcomeOK, reads: 1,
		},
		{
			name: "API limit", action: gen.WaitForMerge,
			script: script{View: []step{merged}, Lines: []step{limitReached}}, outcome: wire.OutcomeOK, reads: 1,
		},
		{name: "wait for CI", action: gen.WaitForCi, script: script{View: []step{open}, Checks: green}, outcome: wire.OutcomeOK},
		{name: "failed merge", action: gen.WaitForMerge, script: script{View: []step{view("CLOSED", "abc123", "")}}, outcome: wire.OutcomeFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.script.Lines == nil {
				tt.script.Lines = []step{counts}
			}
			dir := fakeGH(t, tt.script, true)
			res := run(t, newChecker(), tt.action, checkTimeout)
			if res.Outcome != tt.outcome {
				t.Fatalf("got %+v", res)
			}
			if diff := cmp.Diff(tt.lines, res.Lines); diff != "" {
				t.Errorf("lines (-want +got):\n%s", diff)
			}
			if got := countCalls(calls(t, dir), "additions,deletions"); got != tt.reads {
				t.Errorf("reads = %d, want %d", got, tt.reads)
			}
		})
	}
}
