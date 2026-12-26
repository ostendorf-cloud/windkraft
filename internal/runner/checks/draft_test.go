// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// draftView is view of a pull request that is a draft.
func draftView(sha string) step {
	b, _ := json.Marshal(map[string]any{"state": "OPEN", "headRefOid": sha, "baseRefName": "main", "headRefName": "windkraft/1", "title": "feat: x", "isDraft": true})
	return step{Stdout: string(b)}
}

func TestMergeWaitsWhileThePullRequestIsADraft(t *testing.T) {
	draft, open, merged, closed := draftView("abc"), view("OPEN", "abc", ""), view("MERGED", "abc", ""), view("CLOSED", "abc", "")
	green := []step{list("c", "pass")}
	refusedDraft := step{Stderr: "GraphQL: Pull Request is still a draft (mergePullRequest)", Exit: 1}
	draftState := step{Stdout: `{"state":"OPEN","mergeable":"MERGEABLE","mergeStateStatus":"DRAFT","isDraft":true}`}
	const poll, grace = 10 * time.Second, 25 * time.Second
	// ready is the pull request during the grace period, 4 looks.
	ready := func(v step) []step { return []step{v, v, v, v} }
	tests := []struct {
		name    string
		script  script
		outcome string
		detail  string
		// head is the head commit of the merge, empty for no merge.
		head   string
		merges int
	}{
		{"until it is ready", script{View: append(append([]step{draft, draft}, ready(open)...), merged), Checks: green, Merge: []step{{}}}, wire.OutcomeOK, "", "abc", 1},
		{"with a commit pushed to the draft", script{View: append(append([]step{draft, draftView("new")}, ready(view("OPEN", "new", ""))...), view("MERGED", "new", "")), Checks: green, Merge: []step{{}}}, wire.OutcomeOK, "", "new", 1},
		{"a draft again during the grace period", script{View: append(append([]step{draft, open, draft}, ready(open)...), merged), Checks: green, Merge: []step{{}}}, wire.OutcomeOK, "", "abc", 1},
		{"merged by a person", script{View: []step{draft, merged}}, wire.OutcomeOK, "already merged", "", 0},
		{"closed by a person", script{View: []step{draft, closed}}, wire.OutcomeFailed, "closed", "", 0},
		{"until the timeout", script{View: []step{draft}}, wire.OutcomeTimeout, "the pull request is still a draft\nno result after", "", 0},
		{"a red check after it is ready", script{View: append([]step{draft}, ready(open)...), Checks: []step{list("c", "fail")}}, wire.OutcomeFailed, "Checks failed: c", "", 0},
		{
			"a draft again right before the merge",
			script{View: append(append([]step{open, open, open, draft}, ready(open)...), merged), Checks: green, Merge: []step{refusedDraft, refusedDraft, {}}, MergeState: []step{draftState}},
			wire.OutcomeOK, "", "abc", 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newChecker()
			c.Opts.Poll, c.Opts.NoChecksGrace = poll, grace
			res, all := mergeOnFakeClock(t, tt.script, c, time.Hour)
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, tt.detail) {
				t.Fatalf("got %+v", res)
			}
			if n := countCalls(all, "pr merge") - countCalls(all, "--disable-auto"); n != tt.merges {
				t.Errorf("%d merges, want %d", n, tt.merges)
			}
			if tt.head != "" && countCalls(all, "--match-head-commit "+tt.head) != tt.merges {
				t.Errorf("a merge of another head than %s: %q", tt.head, all)
			}
		})
	}
}

func TestMergeOfAReadyDraftWaitsForTheChecksThatStartThen(t *testing.T) {
	c := newChecker()
	c.Opts.Poll, c.Opts.NoChecksGrace = 10*time.Second, 25*time.Second
	open := view("OPEN", "abc", "")
	res, all := mergeOnFakeClock(t, script{
		View:   []step{draftView("abc"), open, open, open, open, open, open, view("MERGED", "abc", "")},
		Checks: []step{list("c", "pending"), list("c", "pass")}, Merge: []step{{}},
	}, c, time.Hour)
	if res.Outcome != wire.OutcomeOK || countCalls(all, "pr checks") < 2 {
		t.Fatalf("got %+v, calls %q", res, all)
	}
}

func TestMergeKeepsARepeatOnlyForItsHead(t *testing.T) {
	refused := step{Stderr: "GraphQL: Pull Request is still a draft (mergePullRequest)", Exit: 1}
	for _, tt := range []struct {
		name string
		// head is the head commit once the pull request is ready again.
		head, detail string
	}{
		{"the same head", headSHA, "Failed first and passed on the repeat: build."},
		{"a commit pushed to the draft", otherSHA, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// build is pending, fails, is repeated and passes. Then it stays green.
			s := scriptOf(false, look{buildGoing, nil}, firstRed, inRepeat, passedAgain)
			first, next := view("OPEN", headSHA, ""), view("OPEN", tt.head, "")
			// The start, the looks of the wait, the look after it and one after each refused merge.
			s.View = append(slices.Repeat([]step{first}, 7), draftView(headSHA))
			// The 4 looks of the grace period.
			s.View = append(s.View, slices.Repeat([]step{next}, 4)...)
			s.View = append(s.View, view("MERGED", tt.head, ""))
			s.Merge = []step{refused, refused, {}}
			s.MergeState = []step{{Stdout: `{"state":"OPEN","isDraft":true}`}}
			c := newChecker()
			c.Opts.Poll, c.Opts.NoChecksGrace = 10*time.Second, 25*time.Second
			res, all := mergeOnFakeClock(t, s, c, time.Hour)
			if res.Outcome != wire.OutcomeOK || res.Detail != tt.detail || countCalls(all, "--match-head-commit "+tt.head) == 0 {
				t.Fatalf("got %+v, calls %q", res, all)
			}
		})
	}
}

func TestMergeGivesAHeadPushedToADraftItsOwnSecondTry(t *testing.T) {
	refused := step{Stderr: "GraphQL: Pull Request is still a draft (mergePullRequest)", Exit: 1}
	notQueued, done := queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 2, "")
	first, second := removedStep(1, "FAILED_CHECKS", baseSHA), removedStep(2, "FAILED_CHECKS", baseSHA)
	old := view("OPEN", "abc", "")
	c := newChecker()
	c.Opts.Poll, c.Opts.NoChecksGrace = 10*time.Second, 25*time.Second
	res, all := mergeOnFakeClock(t, script{
		// The start, one look after each refused merge, then the pushed commit.
		View:   []step{old, old, old, view("OPEN", "new", "")},
		Checks: []step{list("c", "pass")},
		// The second try of the first head is refused, because it is a draft.
		Merge:      []step{{}, refused, refused, {}},
		MergeState: []step{{Stdout: `{"state":"OPEN","isDraft":true}`}},
		// The first head is removed once, and a look follows each refused merge.
		// The new head is removed once too and merged on its second try.
		Graphql: []step{notQueued, first, first, first, first, first, second, second, done},
		Runs:    []step{queueRuns()},
		Jobs:    []step{jobs("cancelled", "cancelled")}, // spelling-ok: the value GitHub sends
	}, c, time.Hour)
	if res.Outcome != wire.OutcomeOK || countCalls(all, "--match-head-commit new") != 2 {
		t.Fatalf("got %+v, calls %q", res, all)
	}
}
