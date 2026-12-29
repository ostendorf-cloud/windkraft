// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// TestMergeRepeatsATransientError fails one look of a merge at a time, with an
// error that is gone at the next look.
func TestMergeRepeatsATransientError(t *testing.T) {
	badGateway := step{Stderr: "HTTP 502", Exit: 1}
	open, merged := view("OPEN", "abc", "Why."), view("MERGED", "abc", "")
	green := []step{list("c", "pass")}
	waiting, mergedByQueue := queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")
	queued := func(change func(*script)) script {
		s := script{
			View: []step{open}, Checks: green, Merge: []step{{}}, Edit: []step{{}},
			Repo: []step{{Stdout: "PR_BODY\n"}}, Graphql: []step{waiting, mergedByQueue},
		}
		change(&s)
		return s
	}
	tests := []struct {
		name   string
		script script
		merges int
		detail string
	}{
		{name: "the first look", script: script{View: []step{badGateway, open, merged}, Checks: green, Merge: []step{{}}}, merges: 1},
		{name: "the checks", script: script{View: []step{open, merged}, Checks: []step{badGateway, green[0]}, Merge: []step{{}}}, merges: 1},
		{
			name:   "the look after the wait for pending checks",
			script: script{View: []step{open, open, badGateway, open, merged}, Checks: []step{list("c", "pending"), green[0]}, Merge: []step{{}}}, merges: 1,
		},
		{name: "the query of the merge queue", script: script{View: []step{open, merged}, Checks: green, Merge: []step{{}}, Graphql: []step{badGateway, noQueue()[0]}}, merges: 1},
		{name: "the comparison with the base", script: script{View: []step{open, merged}, Checks: green, Merge: []step{{}}, Compare: []step{badGateway, upToDate()[0]}}, merges: 1},
		{name: "the setting of the repository", script: queued(func(s *script) { s.Repo = []step{badGateway, s.Repo[0]} }), merges: 1},
		{name: "the text before the queue", script: queued(func(s *script) { s.View = []step{open, badGateway, open} }), merges: 1},
		{
			name:   "the look after a merge that worked",
			script: script{View: []step{open, badGateway, merged}, Checks: green, Merge: []step{{}}}, merges: 1,
		},
		{
			name:   "the look after a merge that failed but happened",
			script: script{View: []step{open, badGateway, merged}, Checks: green, Merge: []step{badGateway}}, merges: 1, detail: "already merged",
		},
		{
			name: "the queue after a merge that failed but queued",
			script: queued(func(s *script) {
				s.Merge = []step{badGateway}
				s.Graphql = []step{waiting, badGateway, queueStep(true, "OPEN", true, 0, ""), mergedByQueue}
			}), merges: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, all := mergeOnFakeClock(t, tt.script, newChecker(), checkTimeout)
			if res.Outcome != wire.OutcomeOK || !strings.Contains(res.Detail, tt.detail) {
				t.Fatalf("got %+v", res)
			}
			if n := countCalls(all, "pr merge"); n != tt.merges {
				t.Errorf("%d merges, want %d", n, tt.merges)
			}
		})
	}
}

// TestMergeRepeatsOnlyATransientError counts the looks: a lasting fault ends
// after MaxErrors of them, and a refusal after one.
func TestMergeRepeatsOnlyATransientError(t *testing.T) {
	open, green := view("OPEN", "abc", ""), []step{list("c", "pass")}
	for _, tt := range []struct {
		name, stderr string
		looks        int
	}{
		{"a lasting server error", "HTTP 502", 3},
		{"no answer", "error connecting to api.github.com", 3},
		{"a refusal", "HTTP 403", 1},
		{"not found", "HTTP 404", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := script{View: []step{open, {Stderr: tt.stderr, Exit: 1}}, Checks: green, Merge: []step{{}}}
			res, all := mergeOnFakeClock(t, s, newChecker(), checkTimeout)
			if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, tt.stderr) {
				t.Fatalf("got %+v", res)
			}
			looks := 0
			for _, c := range all {
				if slices.Contains(c, "state,headRefOid,body,mergeable,baseRefName,headRefName,title,isDraft,url") {
					looks++
				}
			}
			if looks != 1+tt.looks || countCalls(all, "pr merge") != 1 {
				t.Errorf("%d looks after the merge, want %d", looks-1, tt.looks)
			}
		})
	}
}

// TestMergeThatWorkedIsOKAfterTheTimeout ends the time of the check between the
// merge and the look after it.
func TestMergeThatWorkedIsOKAfterTheTimeout(t *testing.T) {
	c := newChecker()
	c.Opts.Poll = 15 * time.Second
	s := script{
		View:   []step{view("OPEN", "abc", ""), {Stderr: "HTTP 502", Exit: 1}, view("MERGED", "abc", "")},
		Checks: []step{list("c", "pass")}, Merge: []step{{}},
	}
	res, all := mergeOnFakeClock(t, s, c, 10*time.Second)
	if res.Outcome != wire.OutcomeOK || countCalls(all, "pr merge") != 1 {
		t.Fatalf("got %+v", res)
	}
}
