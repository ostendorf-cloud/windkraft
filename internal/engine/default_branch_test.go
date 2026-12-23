// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
)

func run(name, conclusion string) BranchCheckRun {
	if conclusion == "" {
		return BranchCheckRun{Name: name, Status: "in_progress"}
	}
	return BranchCheckRun{Name: name, Status: "completed", Conclusion: conclusion, URL: "https://github.com/o/r/runs/1"}
}

func TestDecideBranch(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	then := now.Add(-time.Hour)
	task := uuid.New()
	red := []RedCheck{{Name: "test"}}
	held := BranchStatus{State: BranchRed, HeadSHA: "aaaaaaa", Red: red, HeldSince: &then, RepairTaskID: &task, RepairHeadSHA: "aaaaaaa"}
	lifted := held
	lifted.LiftedAt, lifted.LiftedChecks = &then, []string{"test"}
	look := func(head string, runs ...BranchCheckRun) BranchLook { return BranchLook{HeadSHA: head, Runs: runs} }

	tests := []struct {
		name       string
		status     BranchStatus
		look       BranchLook
		repairOpen bool
		state      string
		held       bool
		lifted     bool
		started    bool
		file       bool
	}{
		{name: "a failed run while others run is red", look: look("aaaaaaa", run("test", "failure"), run("build", "")), state: BranchRed, held: true, started: true, file: true},
		{name: "every other conclusion fails", look: look("aaaaaaa", run("test", "timed_out")), state: BranchRed, held: true, started: true, file: true},
		{name: "running is pending without a hold", look: look("aaaaaaa", run("test", ""), run("build", "success")), state: BranchPending},
		{name: "running keeps a hold", status: held, look: look("bbbbbbb", run("test", "")), repairOpen: true, state: BranchPending, held: true},
		{name: "running files nothing", status: held, look: look("bbbbbbb", run("test", "")), state: BranchPending, held: true},
		{name: "all completed and none failed is green", status: lifted, look: look("bbbbbbb", run("a", "success"), run("b", "neutral"), run("c", "skipped"), run("d", "cancelled")), state: BranchGreen}, //nolint:misspell // spelling-ok: the conclusion GitHub sends
		{name: "no run changes nothing about the hold", status: held, look: look("bbbbbbb"), repairOpen: true, state: BranchUnknown, held: true},
		{name: "no access ends the hold", status: held, look: BranchLook{NoAccess: true}, state: BranchNoAccess},
		{name: "an error keeps the state and the hold", status: held, look: BranchLook{Error: "GitHub does not answer"}, state: BranchRed, held: true},
		{name: "the same check after a lift", status: lifted, look: look("bbbbbbb", run("test", "failure")), repairOpen: true, state: BranchRed, held: true, lifted: true},
		{name: "a lifted hold files nothing for a new commit", status: lifted, look: look("bbbbbbb", run("test", "failure")), state: BranchRed, held: true, lifted: true},
		{name: "another check after a lift files again", status: lifted, look: look("bbbbbbb", run("lint", "failure")), state: BranchRed, held: true, started: true, file: true},
		{name: "another check after a lift", status: lifted, look: look("bbbbbbb", run("test", "failure"), run("lint", "failure")), repairOpen: true, state: BranchRed, held: true, started: true},
		{name: "an open repair task stays", status: held, look: look("bbbbbbb", run("test", "failure")), repairOpen: true, state: BranchRed, held: true},
		{name: "a closed repair task does not come back for its commit", status: held, look: look("aaaaaaa", run("test", "failure")), state: BranchRed, held: true},
		{name: "a repair that did not help is followed by a new one", status: held, look: look("bbbbbbb", run("test", "failure")), state: BranchRed, held: true, file: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := DecideBranch(tt.status, tt.look, tt.repairOpen, now)
			s := d.Status
			if s.State != tt.state || (s.HeldSince != nil) != tt.held || (s.LiftedAt != nil) != tt.lifted ||
				d.HoldStarted != tt.started || d.MayFile != tt.file {
				t.Errorf("state=%s held=%v lifted=%v started=%v file=%v", s.State, s.HeldSince != nil, s.LiftedAt != nil, d.HoldStarted, d.MayFile)
			}
		})
	}
}

func TestDecideBranchCutsWhatComesFromOutside(t *testing.T) {
	t.Parallel()
	long := string(slices.Repeat([]byte("x"), 500))
	d := DecideBranch(BranchStatus{}, BranchLook{HeadSHA: "a", Runs: []BranchCheckRun{
		{Name: long + "\x00", Status: "completed", Conclusion: "failure", URL: "javascript:alert(1)"},
	}}, false, time.Now())
	if c := d.Status.Red[0]; len(c.Name) != maxCheckName || c.URL != "" {
		t.Errorf("name of %d, url %q", len(c.Name), c.URL)
	}
	title, body := repairTask("https://github.com/o/r", "main", BranchStatus{HeadSHA: "a", Red: []RedCheck{{Name: "a`b"}}})
	if title != "Repair the default branch main: a`b is red" || body == "" {
		t.Errorf("title = %q", title)
	}
	if got := code("a`b"); got != "`a'b`" {
		t.Errorf("code = %q", got)
	}
}
