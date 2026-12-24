// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

var (
	limitReached = step{Stderr: "GraphQL: API rate limit already exceeded for user ID 1", Exit: 1}
	refusedREST  = step{Stderr: "gh: API rate limit exceeded for user ID 1 (HTTP 403)", Exit: 1}
	secondary    = step{Stderr: "gh: You have exceeded a Secondary Rate Limit (HTTP 403)", Exit: 1}
	rateFails    = step{Stderr: "boom", Exit: 1}
)

// rateLimit is the answer of gh api rate_limit with the graphql limit used up
// until reset.
func rateLimit(remaining int, reset time.Time) step {
	b, _ := json.Marshal(map[string]any{"resources": map[string]any{
		"core":    map[string]any{"remaining": 10, "reset": reset.Add(time.Hour).Unix()},
		"graphql": map[string]any{"remaining": remaining, "reset": reset.Unix()},
	}})
	return step{Stdout: string(b)}
}

func usedUp() []step { return []step{rateLimit(0, time.Now())} }

type limitScript struct {
	script
	RateLimit []step `json:"rate_limit"`
}

func limitGH(t *testing.T, s limitScript) string {
	t.Helper()
	if s.Graphql == nil {
		s.Graphql = noQueue()
	}
	if s.Compare == nil {
		s.Compare = upToDate()
	}
	return testutil.FakeGH(t, s, true)
}

func limitChecker() *checks.Checker {
	c := newChecker()
	c.Opts.LimitMinWait = 5 * time.Millisecond
	c.Opts.LimitBackoff = 20 * time.Millisecond
	c.Opts.LimitBackoffMax = 80 * time.Millisecond
	return c
}

// limited runs a check and returns the length of every wait for the limit.
func limited(t *testing.T, c *checks.Checker, req checks.Request) (checks.Result, []time.Duration) {
	t.Helper()
	var waits []time.Duration
	ends := 0
	req.RepositoryURL, req.PullRequestURL = repoURL, prURL
	if req.Timeout == 0 {
		req.Timeout = time.Minute
	}
	req.OnLimit = func(until time.Time) {
		if until.IsZero() {
			ends++
			return
		}
		waits = append(waits, time.Until(until))
	}
	res, err := c.Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if ends != len(waits) {
		t.Errorf("%d waits started and %d ended", len(waits), ends)
	}
	return res, waits
}

func TestLimitIsWaitedFor(t *testing.T) {
	dir := limitGH(t, limitScript{
		script:    script{View: []step{view("OPEN", "a", "")}, Checks: []step{limitReached, limitReached, limitReached, limitReached, limitReached, list("ci", "pass")}},
		RateLimit: usedUp(),
	})
	res, waits := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.WaitForCi})
	if res.Outcome != wire.OutcomeOK || len(waits) != 5 {
		t.Fatalf("got %+v after %d waits", res, len(waits))
	}
	if n := countCalls(calls(t, dir), "api rate_limit"); n != 5 {
		t.Errorf("%d calls of rate_limit", n)
	}
}

func TestLimitWaitsUntilTheReset(t *testing.T) {
	// The clock of the bubble moves only while the check sleeps. A real gh would
	// run outside of it, so Exec answers here.
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		timeout, reset := 500*time.Millisecond, time.Hour
		rate := rateLimit(0, started.Add(reset))
		refused := false
		c := limitChecker()
		c.Exec = func(ctx context.Context, _ string, args ...string) (checks.Output, error) {
			answer := view("OPEN", "a", "")
			switch {
			case args[0] == "api" && args[1] == "rate_limit":
				answer = rate
			case !refused:
				refused, answer = true, limitReached
			}
			return checks.Output{Stdout: answer.Stdout, Stderr: answer.Stderr, ExitCode: answer.Exit}, ctx.Err()
		}
		res, waits := limited(t, c, checks.Request{Confirm: confirmYes, Action: gen.WaitForMerge, Timeout: timeout})
		// The pull request stays open, so the check ends with its timeout, which
		// the wait did not use up.
		if res.Outcome != wire.OutcomeTimeout || !slices.Equal(waits, []time.Duration{reset}) {
			t.Fatalf("got %+v, waits %s", res, waits)
		}
		if took := time.Since(started); took != reset+timeout {
			t.Errorf("the check took %s, want %s", took, reset+timeout)
		}
	})
}

func TestLimitOfARESTCall(t *testing.T) {
	red := step{Stdout: `{"workflow_runs":[{"workflow_id":1,"name":"ci","run_number":1,"run_attempt":1,"status":"completed","conclusion":"failure"}]}`}
	limitGH(t, limitScript{
		script: script{
			View:     []step{viewOnMain(baseSHA)},
			Checks:   []step{{Stderr: "GraphQL: Resource not accessible by personal access token", Exit: 1}},
			Runs:     []step{refusedREST, red},
			Commit:   []step{refusedREST, commitStep(strings.Repeat("b", 40))},
			Statuses: []step{statusesStep()},
		},
		RateLimit: usedUp(),
	})
	res, waits := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.WaitForCi})
	if res.Outcome != wire.OutcomeFailed || !strings.HasPrefix(res.Detail, "Checks failed: ci (also red on main). Not repeated:") || len(waits) != 2 {
		t.Fatalf("got %+v after %d waits", res, len(waits))
	}
}

func TestSecondaryLimitWaitsLonger(t *testing.T) {
	for name, rate := range map[string]step{"nothing used up": rateLimit(5, time.Now()), "rate_limit fails": rateFails} {
		t.Run(name, func(t *testing.T) {
			limitGH(t, limitScript{
				script:    script{View: []step{view("OPEN", "a", "")}, Checks: []step{secondary, secondary, secondary, secondary, list("ci", "pass"), secondary}},
				RateLimit: []step{rate},
			})
			c := limitChecker()
			// Long enough that a slow host does not eat a quarter of the first pause.
			c.Opts.LimitBackoff, c.Opts.LimitBackoffMax = 100*time.Millisecond, 400*time.Millisecond
			res, waits := limited(t, c, checks.Request{Confirm: confirmYes, Action: gen.WaitForCi})
			if res.Outcome != wire.OutcomeOK || len(waits) != 4 {
				t.Fatalf("got %+v, waits %s", res, waits)
			}
			for i, most := range []time.Duration{100, 200, 400, 400} {
				most *= time.Millisecond
				if waits[i] > most || waits[i] < most*3/4 {
					t.Errorf("wait %d is %s, want %s", i, waits[i], most)
				}
			}
		})
	}
}

func TestTextOfThePullRequestIsNoLimit(t *testing.T) {
	text := "API rate limit exceeded"
	dir := limitGH(t, limitScript{script: script{
		View:   []step{view("OPEN", "a", text)},
		Checks: []step{{Stdout: list(text, "fail").Stdout, Exit: 1}},
	}})
	res, waits := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.WaitForCi})
	if res.Outcome != wire.OutcomeFailed || len(waits) != 0 || countCalls(calls(t, dir), "api rate_limit") != 0 {
		t.Fatalf("got %+v, waits %s", res, waits)
	}
}

func TestLimitWaitDoesNotUseUpTheGracePeriod(t *testing.T) {
	none := step{Stdout: "[]"}
	limitGH(t, limitScript{
		script:    script{View: []step{view("OPEN", "a", "")}, Checks: []step{none, limitReached, none, none, list("ci", "pass")}},
		RateLimit: usedUp(),
	})
	c := limitChecker()
	c.Opts.NoChecksGrace, c.Opts.LimitMinWait = time.Second, 1500*time.Millisecond
	res, waits := limited(t, c, checks.Request{Confirm: confirmYes, Action: gen.WaitForCi})
	if res.Outcome != wire.OutcomeOK || len(waits) != 1 {
		t.Fatalf("got %+v, waits %s", res, waits)
	}
}

func TestLimitPastTheMaximumEndsWithTheTimeout(t *testing.T) {
	// On the clock of the bubble only the waits take time, however slow the host is.
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		timeout, most := 500*time.Millisecond, 100*time.Millisecond
		s := script{View: []step{view("OPEN", "a", "")}, Checks: []step{limitReached}}
		s.setDefaults()
		c := limitChecker()
		c.Opts.LimitMaxWait = most
		c.Exec = func(ctx context.Context, name string, args ...string) (checks.Output, error) {
			answer, ok := rateFails, true
			if !slices.Equal(args, []string{"api", "rate_limit"}) {
				answer, ok = s.answer(name, args)
			}
			if !ok {
				t.Errorf("no scripted answer for %s %q", name, args)
			}
			return checks.Output{Stdout: answer.Stdout, Stderr: answer.Stderr, ExitCode: answer.Exit}, ctx.Err()
		}
		res, _ := limited(t, c, checks.Request{Confirm: confirmYes, Action: gen.WaitForCi, Timeout: timeout})
		want := "no result after 500ms, not counting 100ms of waiting for the API limit of GitHub"
		if res.Outcome != wire.OutcomeTimeout || res.Detail != want {
			t.Fatalf("got %+v, want the detail %q", res, want)
		}
		if took := time.Since(started); took != most+timeout {
			t.Errorf("the check took %s, want %s", took, most+timeout)
		}
	})
}

func TestCancelEndsTheLimitWait(t *testing.T) {
	limitGH(t, limitScript{
		script:    script{View: []step{limitReached}},
		RateLimit: []step{rateLimit(0, time.Now().Add(time.Hour))},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := time.Now()
	_, err := limitChecker().Run(ctx, checks.Request{
		Confirm: confirmYes,
		Action:  gen.WaitForCi, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: time.Minute,
		OnLimit: func(until time.Time) {
			if !until.IsZero() {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) || time.Since(started) > 30*time.Second {
		t.Fatalf("got %v after %s", err, time.Since(started))
	}
}

func TestMergeAfterALimit(t *testing.T) {
	open, merged := view("OPEN", "a", ""), view("MERGED", "a", "")
	green, red := list("c", "pass"), list("c", "fail")
	tests := []struct {
		name    string
		script  script
		outcome string
		detail  string
		merges  int
	}{
		{
			name:    "a refused merge starts from the top",
			script:  script{View: []step{open, open, open, open, merged}, Checks: []step{green}, Merge: []step{limitReached, {}}},
			outcome: wire.OutcomeOK, merges: 2,
		},
		{
			name:    "a wait before the merge starts from the top without merging",
			script:  script{View: []step{open, open, open, open, merged}, Checks: []step{limitReached, green}, Merge: []step{{}}},
			outcome: wire.OutcomeOK, merges: 1,
		},
		{
			name:    "pending checks are waited for",
			script:  script{View: []step{open, open, open, open, open, merged}, Checks: []step{green, list("c", "pending"), green}, Merge: []step{limitReached, {}}},
			outcome: wire.OutcomeOK, merges: 2,
		},
		{
			name:    "a check that turned red stops the merge",
			script:  script{View: []step{open}, Checks: []step{green, red}, Merge: []step{limitReached}},
			outcome: wire.OutcomeFailed, detail: "Checks failed: c", merges: 1,
		},
		{
			name:    "a foreign head stops the merge",
			script:  script{View: []step{open, view("OPEN", "b", "")}, Checks: []step{green}, Merge: []step{limitReached}},
			outcome: wire.OutcomeFailed, detail: "somebody else pushed", merges: 1,
		},
		{
			name:    "merged meanwhile",
			script:  script{View: []step{open, merged}, Checks: []step{green}, Merge: []step{limitReached}},
			outcome: wire.OutcomeOK, detail: "already merged", merges: 1,
		},
		{
			name: "a refused merge into a queue starts from the top",
			script: script{
				View: []step{open}, Checks: []step{green}, Merge: []step{limitReached, {}},
				Repo:    []step{{Stdout: "PR_TITLE\n"}},
				Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")},
			},
			outcome: wire.OutcomeOK, merges: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := limitGH(t, limitScript{script: tt.script, RateLimit: usedUp()})
			res, waits := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest})
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, tt.detail) || len(waits) != 1 {
				t.Fatalf("got %+v, waits %s", res, waits)
			}
			if n := countCalls(calls(t, dir), "pr merge"); n != tt.merges {
				t.Errorf("%d merges, want %d", n, tt.merges)
			}
		})
	}
}

func TestMergeAfterALimitDoesNotRepeatTheRebase(t *testing.T) {
	old, now, merged := view("OPEN", "old", ""), view("OPEN", "new", ""), view("MERGED", "new", "")
	dir := limitGH(t, limitScript{
		script: script{
			View:    []step{old, now, now, now, now, now, now, merged},
			Checks:  []step{list("c", "pass")},
			Merge:   []step{limitReached, {}},
			Compare: []step{behind()[0], upToDate()[0]},
		},
		RateLimit: usedUp(),
	})
	rebase := &rebaser{head: "new"}
	res, _ := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest, Rebase: rebase.rebase})
	if res.Outcome != wire.OutcomeOK || !slices.Equal(rebase.calls, []string{"windkraft/1 main old"}) {
		t.Fatalf("got %+v, rebases %q", res, rebase.calls)
	}
	if n := countCalls(calls(t, dir), "pr merge https://github.com/example/shop/pull/42 --squash --match-head-commit new"); n != 2 {
		t.Errorf("%d merges of the new head", n)
	}
}

// queuedPR is a pull request of a merge queue that takes the squash message
// from the text of the pull request.
func queuedPR(views ...step) script {
	return script{
		View: views, Checks: []step{list("c", "pass")}, Merge: []step{{}}, Edit: []step{{}},
		Repo:    []step{{Stdout: "PR_BODY\n"}},
		Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")},
	}
}

func edits(all [][]string) (bodies []string) {
	for _, c := range all {
		if slices.Contains(c, "PATCH") {
			bodies = append(bodies, c[len(c)-1])
		}
	}
	return bodies
}

func TestRefusedEditReadsTheTextAgain(t *testing.T) {
	old, changed := view("OPEN", "a", "Old."), view("OPEN", "a", "Changed by a person.")
	// The start of the merge and the read of the text, then the text changes.
	s := queuedPR(old, old, changed)
	s.Edit = []step{limitReached, {}}
	s.Graphql = []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")}
	dir := limitGH(t, limitScript{script: s, RateLimit: usedUp()})
	res, waits := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest})
	if res.Outcome != wire.OutcomeOK || len(waits) != 1 {
		t.Fatalf("got %+v, waits %s", res, waits)
	}
	want := []string{"body=Old.\n\n" + ownSignoff, "body=Changed by a person.\n\n" + ownSignoff}
	if got := edits(calls(t, dir)); !slices.Equal(got, want) {
		t.Errorf("edits %q, want %q", got, want)
	}
}

func TestWaitBeforeTheEditStartsFromTheTop(t *testing.T) {
	s := queuedPR(view("OPEN", "a", "Why."))
	s.Checks = []step{limitReached, list("c", "pass")}
	s.Graphql = []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")}
	dir := limitGH(t, limitScript{script: s, RateLimit: usedUp()})
	res, _ := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest})
	all := calls(t, dir)
	// One edit, after the second read of the queue.
	if res.Outcome != wire.OutcomeOK || len(edits(all)) != 1 || countCalls(all, "api graphql") != 3 {
		t.Fatalf("got %+v, edits %q, calls %q", res, edits(all), all)
	}
}

func TestMergeAfterALimitKeepsTheTextOfARepeat(t *testing.T) {
	// The first pass is green and its merge is refused. The second finds a check
	// that fails and passes on its repeat.
	s := scriptOf(false, look{buildGreen, []ghRun{pass(11, 1)}})
	again := scriptOf(false, firstRed, inRepeat, passedAgain)
	s.Checks = append(s.Checks, again.Checks...)
	s.Runs = again.Runs
	s.View = []step{view("OPEN", headSHA, ownSignoff)}
	s.Repo, s.Merge = []step{{Stdout: "PR_BODY\n"}}, []step{limitReached, {}}
	s.Graphql = []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")}
	limitGH(t, limitScript{script: s, RateLimit: usedUp()})
	res, waits := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest})
	if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: build." || len(waits) != 1 {
		t.Fatalf("got %+v, waits %s", res, waits)
	}
}

// A merge that starts again after a limit keeps what it knows about removals
// from the merge queue: the same head goes into the queue a second time once.
func TestMergeAfterALimitKeepsTheTriesOfTheQueue(t *testing.T) {
	notQueued := queueStep(true, "OPEN", false, 0, "")
	first := removedStep(1, "FAILED_CHECKS", baseSHA)
	const removedLine = "removed the pull request"
	for name, tt := range map[string]struct {
		views        []step
		outcome      string
		merges       int
		removals     int
		detailSuffix string
	}{
		// The first try, the refused second one and the second one.
		"a second removal ends the check": {[]step{view("OPEN", "a", "")}, wire.OutcomeError, 3, 2, "actions/runs/11"},
		"another head after the wait": {
			[]step{view("OPEN", "a", ""), view("OPEN", "b", "")},
			wire.OutcomeFailed, 2, 1, "while the runner was merging it",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := limitGH(t, limitScript{
				script: script{
					View: tt.views, Checks: []step{list("c", "pass")}, Merge: []step{{}, limitReached, {}},
					Repo:    []step{{Stdout: "PR_TITLE\n"}},
					Graphql: []step{notQueued, first, first, first, removedStep(2, "FAILED_CHECKS", baseSHA)},
					Runs:    []step{queueRuns()}, Jobs: []step{jobs("cancelled", "cancelled")}, // spelling-ok: the value GitHub sends
				},
				RateLimit: usedUp(),
			})
			res, _ := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest})
			merges := countCalls(calls(t, dir), "pr merge")
			if res.Outcome != tt.outcome || merges != tt.merges || strings.Count(res.Detail, removedLine) != tt.removals || !strings.HasSuffix(res.Detail, tt.detailSuffix) {
				t.Fatalf("%d merge calls, got %+v", merges, res)
			}
		})
	}
}

// The wait for pending checks can repeat a check before the merge is refused:
// the pass that follows sees green checks and still names the repeat.
func TestMergeAfterALimitKeepsTheRepeatOfTheWait(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("queue %t", queued), func(t *testing.T) {
			s := scriptOf(false, look{buildGoing, nil}, firstRed, inRepeat, passedAgain)
			s.View = []step{view("OPEN", headSHA, "")}
			s.Merge = []step{limitReached, {}}
			if queued {
				s.Repo = []step{{Stdout: "PR_TITLE\n"}}
				s.Graphql = []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")}
			} else {
				s.Graphql, s.Compare = noQueue(), upToDate()
				// The first pass and its wait, the second one, after the merge.
				s.View = append(slices.Repeat(s.View, 8), view("MERGED", headSHA, ""))
			}
			limitGH(t, limitScript{script: s, RateLimit: usedUp()})
			res, waits := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest})
			if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: build." || len(waits) != 1 {
				t.Fatalf("got %+v, waits %s", res, waits)
			}
		})
	}
}

// Turning auto-merge off runs after the check has ended. It is made also after
// a wait in the pass, and it never waits for the limit itself.
func TestTurningAutoMergeOffAtTheLimit(t *testing.T) {
	const (
		off   = "Auto-merge was on and is now off."
		maybe = "Auto-merge may still be on because of the API limit of GitHub."
	)
	on := mergeStateStep("OPEN", "MERGEABLE", "BLOCKED", true)
	red := list("c", "fail")
	for name, tt := range map[string]struct {
		script  script
		timeout time.Duration
		outcome string
		want    string
		waits   int
		calls   int
	}{
		"off after a wait in the pass": {
			script{Checks: []step{limitReached, red}, MergeState: []step{on}},
			0, wire.OutcomeFailed, off, 1, 1,
		},
		"the read is refused": {
			script{Checks: []step{red}, MergeState: []step{limitReached}},
			0, wire.OutcomeFailed, maybe, 0, 0,
		},
		"turning it off is refused": {
			script{Checks: []step{red}, MergeState: []step{on}, DisableAuto: []step{limitReached}},
			0, wire.OutcomeFailed, maybe, 0, 1,
		},
		"refused after the timeout of the check": {
			script{
				Checks: []step{list("c", "pass")}, MergeState: []step{limitReached},
				Repo:    []step{{Stdout: "PR_TITLE\n"}},
				Graphql: []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "OPEN", true, 0, "")},
			},
			2 * time.Second, wire.OutcomeTimeout, maybe + "\nno result after 2s", 0, 0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			tt.script.View, tt.script.Merge = []step{view("OPEN", "a", "")}, []step{{}}
			dir := limitGH(t, limitScript{script: tt.script, RateLimit: usedUp()})
			res, waits := limited(t, limitChecker(), checks.Request{Confirm: confirmYes, Action: gen.MergePullRequest, Timeout: tt.timeout})
			if res.Outcome != tt.outcome || !strings.Contains(res.Detail, tt.want) || len(waits) != tt.waits {
				t.Fatalf("got %+v, waits %s", res, waits)
			}
			all := calls(t, dir)
			if n := countCalls(all, "--disable-auto"); n != tt.calls {
				t.Errorf("%d calls turn auto-merge off, want %d", n, tt.calls)
			}
			if n := countCalls(all, "api rate_limit"); n != tt.waits {
				t.Errorf("%d calls ask for the reset of the limit, want %d", n, tt.waits)
			}
		})
	}
}
