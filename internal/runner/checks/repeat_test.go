// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

const otherSHA = "fedcba9876543210fedcba9876543210fedcba98"

// ghCheck is one check of a list: with a run it links to GitHub Actions.
type ghCheck struct {
	name, bucket string
	run          int
}

// ghRun is one workflow run of the head commit.
type ghRun struct {
	id, attempt        int
	status, conclusion string
}

func red(id, attempt int) ghRun  { return ghRun{id, attempt, "completed", "failure"} }
func pass(id, attempt int) ghRun { return ghRun{id, attempt, "completed", "success"} }
func going(attempt int) ghRun    { return ghRun{11, attempt, "in_progress", ""} }

// look is what GitHub shows at one look, through gh pr checks or through REST.
type look struct {
	checks []ghCheck
	runs   []ghRun
}

func runMap(name string, r ghRun) map[string]any {
	m := runOf(r.id, name, 1, r.attempt, r.status, r.conclusion)
	m["id"] = r.id
	return m
}

// scriptOf builds the script of a fake gh that shows the looks one after the
// other. With rest, gh pr checks is refused and each run is one workflow whose
// name is the name of its check.
func scriptOf(rest bool, looks ...look) script {
	s := script{
		View: []step{view("OPEN", headSHA, "")}, Merge: []step{{}}, Statuses: []step{statusesStep()},
		Rerun: []step{{}}, RunLog: []step{{}}, Jobs: []step{notFound}, RateLimit: []step{rateFails},
	}
	if rest {
		s.Checks = refused()
	}
	for _, l := range looks {
		var list []map[string]string
		var runs []map[string]any
		for _, c := range l.checks {
			link := "https://ci.example.org/1"
			if c.run != 0 {
				link = "https://github.com/example/shop/actions/runs/" + strconv.Itoa(c.run) + "/job/7"
			}
			list = append(list, map[string]string{"name": c.name, "bucket": c.bucket, "link": link})
		}
		seen := map[int]bool{}
		for _, r := range l.runs {
			name := "other"
			for _, c := range l.checks {
				if c.run == r.id && !seen[r.id] {
					name, seen[r.id] = c.name, true
				}
			}
			runs = append(runs, runMap(name, r))
		}
		b, _ := json.Marshal(list)
		if rest {
			// The REST list and the look at the repeat read the runs one after the other.
			s.Runs = append(s.Runs, runsStep(runs...))
			if !slices.ContainsFunc(l.runs, func(r ghRun) bool { return r.status != "completed" }) {
				s.Runs = append(s.Runs, runsStep(runs...))
			}
			continue
		}
		s.Checks = append(s.Checks, step{Stdout: string(b)})
		if !slices.ContainsFunc(l.checks, func(c ghCheck) bool { return c.bucket == "pending" }) {
			s.Runs = append(s.Runs, runsStep(runs...))
		}
	}
	return s
}

func jobsStep(pairs ...string) step {
	var jobs []map[string]any
	for i := 0; i+1 < len(pairs); i += 2 {
		jobs = append(jobs, map[string]any{"id": i/2 + 1, "name": pairs[i], "status": "completed", "conclusion": pairs[i+1]})
	}
	b, _ := json.Marshal(map[string]any{"jobs": jobs, "total_count": len(jobs)})
	return step{Stdout: string(b)}
}

// parsed reads a detail the checker produced as the server does, so a changed
// wording fails here.
func parsed(t *testing.T, detail string, want wire.CheckDetail) {
	t.Helper()
	if diff := cmp.Diff(want, wire.ParseCheckDetail(detail)); diff != "" {
		t.Errorf("ParseCheckDetail(%q) (-want +got):\n%s", detail, diff)
	}
}

func runStep(r ghRun) step {
	b, _ := json.Marshal(runMap("x", r))
	return step{Stdout: string(b)}
}

func posts(all [][]string) (out []string) {
	for _, c := range all {
		if len(c) == 4 && c[0] == "api" && c[1] == "-X" && c[2] == "POST" {
			out = append(out, c[3])
		}
	}
	return out
}

func rerunPath(run int) string {
	return "repos/example/shop/actions/runs/" + strconv.Itoa(run) + "/rerun-failed-jobs"
}

// waitCI runs wait_for_ci and records the calls of OnRepeat.
func waitCI(t *testing.T) (checks.Result, []string) {
	t.Helper()
	var told []string
	res, err := newChecker().Run(context.Background(), checks.Request{
		Confirm: confirmYes,
		Action:  gen.WaitForCi, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: 20 * time.Second,
		OnRepeat: func(names []string) { told = append(told, strings.Join(names, ",")) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return res, told
}

var (
	buildRed    = []ghCheck{{"build", "fail", 11}, {"lint", "pass", 12}}
	buildGreen  = []ghCheck{{"build", "pass", 11}, {"lint", "pass", 12}}
	buildGoing  = []ghCheck{{"build", "pending", 11}, {"lint", "pass", 12}}
	firstRed    = look{buildRed, []ghRun{red(11, 1), pass(12, 1)}}
	inRepeat    = look{buildGoing, nil}
	passedAgain = look{buildGreen, []ghRun{pass(11, 2), pass(12, 1)}}
	redAgain    = look{buildRed, []ghRun{red(11, 2), pass(12, 1)}}
)

func TestRepeatFailedChecks(t *testing.T) {
	for _, mode := range []struct {
		name string
		rest bool
	}{{"gh", false}, {"rest", true}} {
		t.Run(mode.name, func(t *testing.T) {
			inRepeat := inRepeat
			if mode.rest {
				inRepeat = look{buildGoing, []ghRun{going(2), pass(12, 1)}}
			}
			t.Run("red, repeat, green", func(t *testing.T) {
				dir := fakeGH(t, scriptOf(mode.rest, firstRed, inRepeat, passedAgain), true)
				res, told := waitCI(t)
				if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: build." {
					t.Fatalf("got %+v", res)
				}
				parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonOther, Repeated: []string{"build"}})
				if got := posts(calls(t, dir)); !slices.Equal(got, []string{rerunPath(11)}) {
					t.Fatalf("POST calls %q", got)
				}
				if !slices.Equal(told, []string{"build"}) {
					t.Fatalf("told %q", told)
				}
			})
			t.Run("red, repeat, red", func(t *testing.T) {
				dir := fakeGH(t, scriptOf(mode.rest, firstRed, inRepeat, redAgain), true)
				res, _ := waitCI(t)
				if res.Outcome != wire.OutcomeFailed || res.Detail != "Checks failed: build. They were repeated once for this commit." {
					t.Fatalf("got %+v", res)
				}
				parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonRed, Red: []string{"build"}})
				if got := posts(calls(t, dir)); len(got) != 1 {
					t.Fatalf("POST calls %q", got)
				}
			})
			t.Run("a restart during and after the repeat asks for no second one", func(t *testing.T) {
				for _, looks := range [][]look{
					{{buildRed, []ghRun{going(2), pass(12, 1)}}, passedAgain},
					{passedAgain},
				} {
					s := scriptOf(mode.rest, looks...)
					s.Jobs = []step{jobsStep("build", "failure", "lint", "success")}
					dir := fakeGH(t, s, true)
					res, _ := waitCI(t)
					// REST names a check by its workflow.
					if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: build." {
						t.Fatalf("got %+v", res)
					}
					if got := posts(calls(t, dir)); len(got) != 0 {
						t.Fatalf("POST calls %q", got)
					}
					if findCall(calls(t, dir), "repos/example/shop/actions/runs/11/attempts/1/jobs?per_page=100&page=1") == nil {
						t.Fatal("the jobs of the first attempt were not read")
					}
				}
			})
		})
	}

	two := []ghCheck{{"build", "fail", 11}, {"e2e", "fail", 11}, {"lint", "fail", 12}}
	twoGreen := []ghCheck{{"build", "pass", 11}, {"e2e", "pass", 11}, {"lint", "pass", 12}}
	t.Run("one POST per run, not per job", func(t *testing.T) {
		dir := fakeGH(t, scriptOf(false,
			look{two, []ghRun{red(11, 1), red(12, 1)}},
			look{twoGreen, []ghRun{pass(11, 2), pass(12, 2)}}), true)
		res, told := waitCI(t)
		if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: build, e2e, lint." {
			t.Fatalf("got %+v", res)
		}
		if got := posts(calls(t, dir)); !slices.Equal(got, []string{rerunPath(11), rerunPath(12)}) {
			t.Fatalf("POST calls %q", got)
		}
		if !slices.Equal(told, []string{"build,e2e,lint"}) {
			t.Fatalf("told %q", told)
		}
	})
	t.Run("the checks that passed on the repeat are named next to the red ones", func(t *testing.T) {
		fakeGH(t, scriptOf(false,
			look{two, []ghRun{red(11, 1), red(12, 1)}},
			look{[]ghCheck{{"build", "pass", 11}, {"e2e", "fail", 11}, {"lint", "pass", 12}}, []ghRun{red(11, 2), pass(12, 2)}}), true)
		res, _ := waitCI(t)
		want := "Checks failed: e2e. They were repeated once for this commit. Passed on the repeat: build, lint."
		if res.Outcome != wire.OutcomeFailed || res.Detail != want {
			t.Fatalf("got %+v", res)
		}
		parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonRed, Red: []string{"e2e"}, Repeated: []string{"build", "lint"}})
	})
	t.Run("the old result right after the request is waited out", func(t *testing.T) {
		dir := fakeGH(t, scriptOf(false, firstRed, firstRed, firstRed, passedAgain), true)
		res, _ := waitCI(t)
		if res.Outcome != wire.OutcomeOK || len(posts(calls(t, dir))) != 1 {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a dependent job that is not listed yet is waited for", func(t *testing.T) {
		fakeGH(t, scriptOf(false, firstRed,
			look{buildGreen, []ghRun{going(2), pass(12, 1)}},
			look{[]ghCheck{{"build", "pass", 11}, {"deploy", "fail", 11}}, []ghRun{red(11, 2)}}), true)
		res, _ := waitCI(t)
		want := "Checks failed: deploy. They were repeated once for this commit. Passed on the repeat: build."
		if res.Outcome != wire.OutcomeFailed || res.Detail != want {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a red run that GitHub did not complete yet is repeated once it did", func(t *testing.T) {
		dir := fakeGH(t, scriptOf(false, look{buildRed, []ghRun{going(1)}}, firstRed, passedAgain), true)
		res, _ := waitCI(t)
		if res.Outcome != wire.OutcomeOK || len(posts(calls(t, dir))) != 1 {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a new head commit during the repeat gets its own", func(t *testing.T) {
		s := scriptOf(false, firstRed, inRepeat, look{[]ghCheck{{"build", "fail", 21}}, []ghRun{red(21, 1)}},
			look{[]ghCheck{{"build", "pass", 21}}, []ghRun{pass(21, 2)}})
		s.View = []step{view("OPEN", headSHA, ""), view("OPEN", headSHA, ""), view("OPEN", otherSHA, "")}
		dir := fakeGH(t, s, true)
		res, told := waitCI(t)
		if res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
		if got := posts(calls(t, dir)); !slices.Equal(got, []string{rerunPath(11), rerunPath(21)}) {
			t.Fatalf("POST calls %q", got)
		}
		if !slices.Equal(told, []string{"build", "", "build"}) {
			t.Fatalf("told %q", told)
		}
	})
	t.Run("a new head commit clears what a runner before a restart told", func(t *testing.T) {
		s := scriptOf(false, look{[]ghCheck{{"build", "pending", 11}}, nil}, look{[]ghCheck{{"build", "pass", 21}}, []ghRun{pass(21, 1)}})
		s.View = []step{view("OPEN", headSHA, ""), view("OPEN", otherSHA, "")}
		fakeGH(t, s, true)
		res, told := waitCI(t)
		if res.Outcome != wire.OutcomeOK || !slices.Equal(told, []string{""}) {
			t.Fatalf("got %+v, told %q", res, told)
		}
	})
	t.Run("a later repeat of the same commit names only its own checks", func(t *testing.T) {
		fakeGH(t, scriptOf(false,
			look{[]ghCheck{{"build", "fail", 11}}, []ghRun{red(11, 1)}},
			look{[]ghCheck{{"build", "pass", 11}, {"lint", "fail", 12}}, []ghRun{pass(11, 2), red(12, 1)}},
			look{[]ghCheck{{"build", "pass", 11}, {"lint", "pass", 12}}, []ghRun{pass(11, 2), pass(12, 2)}}), true)
		res, told := waitCI(t)
		if res.Outcome != wire.OutcomeOK || !slices.Equal(told, []string{"build", "lint"}) {
			t.Fatalf("got %+v, told %q", res, told)
		}
	})
	t.Run("a conflict and a closed pull request are not repeated", func(t *testing.T) {
		for _, v := range []step{
			{Stdout: `{"state":"OPEN","mergeable":"CONFLICTING","headRefOid":"` + headSHA + `"}`},
			view("CLOSED", headSHA, ""),
		} {
			s := scriptOf(false, firstRed)
			s.View = []step{v}
			dir := fakeGH(t, s, true)
			res, _ := waitCI(t)
			if res.Outcome != wire.OutcomeFailed || len(posts(calls(t, dir))) != 0 {
				t.Fatalf("got %+v", res)
			}
		}
	})
	for _, foreign := range []ghCheck{{"ext/scan", "fail", 0}, {"ext/scan", "fail", 99}} {
		t.Run("a red check outside the runs of the commit stops the repeat", func(t *testing.T) {
			dir := fakeGH(t, scriptOf(false, look{[]ghCheck{{"build", "fail", 11}, foreign}, []ghRun{red(11, 1)}}), true)
			res, told := waitCI(t)
			want := "Checks failed: build, ext/scan. Not repeated: ext/scan does not come from GitHub Actions."
			if res.Outcome != wire.OutcomeFailed || res.Detail != want {
				t.Fatalf("got %+v", res)
			}
			if len(posts(calls(t, dir))) != 0 || len(told) != 0 {
				t.Fatalf("POST calls, told %q", told)
			}
		})
	}
	t.Run("a commit status stops the repeat in the REST list", func(t *testing.T) {
		s := scriptOf(true, firstRed)
		s.Statuses = []step{statusesStep("legacy/ci", "failure")}
		dir := fakeGH(t, s, true)
		res, _ := waitCI(t)
		if res.Outcome != wire.OutcomeFailed || !strings.HasSuffix(res.Detail, "Not repeated: legacy/ci does not come from GitHub Actions.") || len(posts(calls(t, dir))) != 0 {
			t.Fatalf("got %+v", res)
		}
	})

	refusals := []struct {
		name, stderr string
		want         string
	}{
		{"missing rights", "gh: Resource not accessible by personal access token (HTTP 403)", "Checks failed: build. Not repeated: Resource not accessible by personal access token (HTTP 403). The token of gh on the runner needs Actions: read and write."},
		{"a classic token without the scope", "gh: Must have admin rights to Repository. (HTTP 403)", "Checks failed: build. Not repeated: Must have admin rights to Repository. (HTTP 403). The token of gh on the runner needs Actions: read and write."},
		{"a run that is too old", "gh: Unable to retry this workflow run (HTTP 403)", "Checks failed: build. Not repeated: Unable to retry this workflow run (HTTP 403)."},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			s := scriptOf(false, firstRed)
			s.Rerun = []step{{Stderr: tt.stderr, Exit: 1}}
			s.Run = []step{runStep(red(11, 1))}
			dir := fakeGH(t, s, true)
			res, told := waitCI(t)
			if res.Outcome != wire.OutcomeFailed || res.Detail != tt.want {
				t.Fatalf("got %+v", res)
			}
			if len(posts(calls(t, dir))) != 1 || len(told) != 0 {
				t.Fatalf("told %q", told)
			}
		})
	}
	badGateway := step{Stderr: "gh: Server Error (HTTP 502)", Exit: 1}
	t.Run("a rate limit is tried again", func(t *testing.T) {
		s := scriptOf(false, firstRed, passedAgain)
		s.Rerun = []step{{Stderr: "gh: API rate limit exceeded (HTTP 403)", Exit: 1}, {}}
		s.Run = []step{runStep(red(11, 1))}
		res, calls := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, 20*time.Second)
		if got := posts(calls); res.Outcome != wire.OutcomeOK || !slices.Equal(got, []string{rerunPath(11), rerunPath(11)}) {
			t.Fatalf("got %+v, POSTs %q", res, got)
		}
	})
	for name, first := range map[string]step{"a server error": badGateway, "the network": {Stderr: "error connecting to api.github.com", Exit: 1}} {
		t.Run(name+" is tried again", func(t *testing.T) {
			s := scriptOf(false, firstRed, passedAgain)
			s.Rerun = []step{first, {}}
			s.Run = []step{runStep(red(11, 1))}
			dir := fakeGH(t, s, true)
			res, _ := waitCI(t)
			if res.Outcome != wire.OutcomeOK || len(posts(calls(t, dir))) != 2 {
				t.Fatalf("got %+v, %q", res, posts(calls(t, dir)))
			}
		})
	}
	t.Run("a server error that stays sends the task back", func(t *testing.T) {
		s := scriptOf(false, firstRed)
		s.Rerun = []step{badGateway}
		s.Run = []step{runStep(red(11, 1))}
		dir := fakeGH(t, s, true)
		res, _ := waitCI(t)
		if res.Outcome != wire.OutcomeFailed || res.Detail != "Checks failed: build. Not repeated: Server Error (HTTP 502)." || len(posts(calls(t, dir))) != 3 {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a server error although GitHub took the request asks no second time", func(t *testing.T) {
		s := scriptOf(false, firstRed, passedAgain)
		s.Rerun = []step{badGateway}
		s.Run = []step{runStep(going(2))}
		dir := fakeGH(t, s, true)
		res, told := waitCI(t)
		if res.Outcome != wire.OutcomeOK || len(posts(calls(t, dir))) != 1 || !slices.Equal(told, []string{"build"}) {
			t.Fatalf("got %+v, told %q", res, told)
		}
	})
	t.Run("a refused read of the jobs leaves the names out", func(t *testing.T) {
		s := scriptOf(false, redAgain)
		s.Jobs = []step{{Stderr: "gh: Not Found (HTTP 404)", Exit: 1}}
		fakeGH(t, s, true)
		res, _ := waitCI(t)
		if res.Outcome != wire.OutcomeFailed || res.Detail != "Checks failed: build. They were repeated once for this commit." {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("green with a token that may not read the runs", func(t *testing.T) {
		s := scriptOf(false, look{buildGreen, nil})
		s.Runs = []step{{Stderr: "gh: Resource not accessible by personal access token (HTTP 403)", Exit: 1}}
		fakeGH(t, s, true)
		res, _ := waitCI(t)
		if res.Outcome != wire.OutcomeOK || res.Detail != "" {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("red with a token that may not read the runs", func(t *testing.T) {
		s := scriptOf(false, firstRed)
		s.Runs = []step{{Stderr: "gh: Resource not accessible by personal access token (HTTP 403)", Exit: 1}}
		dir := fakeGH(t, s, true)
		res, _ := waitCI(t)
		if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "Not repeated: Resource not accessible") || len(posts(calls(t, dir))) != 0 {
			t.Fatalf("got %+v", res)
		}
	})
}

func TestMergeRepeatsFailedChecksAfterTheEdit(t *testing.T) {
	// The first look of the merge is green, the edit starts a check that fails.
	s := scriptOf(false, look{buildGreen, []ghRun{pass(11, 1)}})
	again := scriptOf(false, firstRed, inRepeat, passedAgain)
	s.Checks = append(s.Checks, again.Checks...)
	s.Runs = again.Runs
	s.View = []step{view("OPEN", headSHA, "Why.")}
	s.Repo, s.Edit = []step{{Stdout: "PR_BODY\n"}}, []step{{}}
	s.Graphql = []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")}
	dir := fakeGH(t, s, true)

	var told []string
	res, err := newChecker().Run(t.Context(), checks.Request{
		Confirm: confirmYes,
		Action:  gen.MergePullRequest, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: 20 * time.Second,
		OnRepeat: func(names []string) { told = append(told, strings.Join(names, ",")) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: build." {
		t.Fatalf("got %+v", res)
	}
	if !slices.Equal(told, []string{"build"}) {
		t.Errorf("told of the repeat: %q", told)
	}
	if !hasMergeCall(calls(t, dir)) {
		t.Error("the pull request was not queued")
	}
}

func TestMergeRepeatsFailedChecksAfterTheRebase(t *testing.T) {
	rebased := func() script {
		s := scriptOf(false, look{buildGreen, []ghRun{pass(11, 1)}})
		s.Checks = append(s.Checks, scriptOf(false, firstRed).Checks...)
		s.Runs = scriptOf(false, firstRed).Runs
		again := scriptOf(false, inRepeat, passedAgain)
		s.Checks = append(s.Checks, again.Checks...)
		s.Runs = append(s.Runs, again.Runs...)
		s.Compare = behind()
		return s
	}
	const oldSHA = "1111111111111111111111111111111111111111"
	old, head := view("OPEN", oldSHA, ""), view("OPEN", headSHA, "Why.")

	merge := func(t *testing.T) checks.Result {
		t.Helper()
		res, err := newChecker().Run(t.Context(), checks.Request{
			Confirm: confirmYes,
			Action:  gen.MergePullRequest, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: 20 * time.Second,
			Rebase: (&rebaser{head: headSHA}).rebase,
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	t.Run("repeated, then merged at the tested commit", func(t *testing.T) {
		s := rebased()
		// Start and poll of the new head, three looks, the read before the
		// merge, after the merge.
		s.View = []step{old, head, head, head, head, head, view("MERGED", headSHA, "")}
		dir := fakeGH(t, s, true)
		res := merge(t)
		if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: build." {
			t.Fatalf("got %+v", res)
		}
		all := calls(t, dir)
		var order []string
		for _, c := range all {
			switch joined := strings.Join(c, " "); {
			case strings.Contains(joined, "rerun-failed-jobs"):
				order = append(order, "repeat")
			case strings.HasPrefix(joined, "pr checks"):
				order = append(order, "checks")
			case strings.HasPrefix(joined, "pr merge"):
				order = append(order, "merge")
			}
		}
		if want := []string{"checks", "checks", "repeat", "checks", "checks", "merge"}; !slices.Equal(order, want) {
			t.Fatalf("calls %q, want %q", order, want)
		}
		if !strings.Contains(strings.Join(findCall(all, "pr merge"), "\x00"), "--match-head-commit\x00"+headSHA) {
			t.Fatalf("merge call %q", findCall(all, "pr merge"))
		}
	})
	t.Run("checks without a named head commit are not merged", func(t *testing.T) {
		s := scriptOf(false, look{buildGreen, []ghRun{pass(11, 1)}})
		s.Compare = behind()
		s.View = []step{old, head, view("OPEN", "", ""), head}
		dir := fakeGH(t, s, true)
		res := merge(t)
		if res.Outcome != wire.OutcomeError || res.Detail != "GitHub did not name the head commit" {
			t.Fatalf("got %+v", res)
		}
		if call := findCall(calls(t, dir), "pr merge"); call != nil {
			t.Fatalf("merge call %q", call)
		}
	})
	t.Run("a push during or after the wait is not merged", func(t *testing.T) {
		pushed := view("OPEN", otherSHA, "")
		for name, views := range map[string][]step{
			"after the wait":                   {old, head, head, head, head, pushed},
			"during the wait, then taken back": {old, head, pushed, head},
		} {
			s := rebased()
			if name != "after the wait" {
				s = scriptOf(false, look{buildGreen, []ghRun{pass(11, 1)}})
				s.Compare = behind()
			}
			s.View = views
			dir := fakeGH(t, s, true)
			res := merge(t)
			if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "somebody else pushed") {
				t.Fatalf("%s: got %+v", name, res)
			}
			if call := findCall(calls(t, dir), "pr merge"); call != nil {
				t.Fatalf("%s: merge call %q", name, call)
			}
		}
	})
}

func TestMergeRepeatsFailedChecksDuringTheWait(t *testing.T) {
	const text = "Failed first and passed on the repeat: build."
	pending := look{buildGoing, nil}
	redNextToPending := look{[]ghCheck{{"build", "fail", 11}, {"lint", "pending", 12}}, nil}
	head, merged := view("OPEN", headSHA, "Why."), view("MERGED", headSHA, "")

	// told holds the calls of OnRepeat of the last merge.
	var told []string
	merge := func(t *testing.T, s script, rebase checks.Rebase) (checks.Result, [][]string) {
		t.Helper()
		told = nil
		dir := fakeGH(t, s, true)
		res, err := newChecker().Run(t.Context(), checks.Request{
			Confirm: confirmYes,
			Action:  gen.MergePullRequest, RepositoryURL: repoURL, PullRequestURL: prURL, Timeout: 20 * time.Second,
			Rebase:   rebase,
			OnRepeat: func(names []string) { told = append(told, strings.Join(names, ",")) },
		})
		if err != nil {
			t.Fatal(err)
		}
		return res, calls(t, dir)
	}
	pinned := func(t *testing.T, all [][]string) {
		t.Helper()
		if call := findCall(all, "pr merge"); !strings.Contains(strings.Join(call, "\x00"), "--match-head-commit\x00"+headSHA) {
			t.Fatalf("merge call %q", call)
		}
	}

	for name, looks := range map[string][]look{
		"pending, then red":        {pending, firstRed, inRepeat, passedAgain},
		"red next to pending":      {redNextToPending, firstRed, inRepeat, passedAgain},
		"the repeat takes a while": {pending, firstRed, firstRed, inRepeat, passedAgain},
	} {
		t.Run(name+", repeated, green: direct", func(t *testing.T) {
			s := scriptOf(false, looks...)
			// Start, the looks of the wait and the look after it, after merge.
			s.View = append(slices.Repeat([]step{head}, len(looks)+1), merged)
			res, all := merge(t, s, nil)
			if res.Outcome != wire.OutcomeOK || res.Detail != text {
				t.Fatalf("got %+v", res)
			}
			if got := posts(all); !slices.Equal(got, []string{rerunPath(11)}) {
				t.Fatalf("POST calls %q", got)
			}
			if !slices.Equal(told, []string{"build"}) {
				t.Fatalf("told %q", told)
			}
			pinned(t, all)
		})
	}
	t.Run("repeated, green: queue", func(t *testing.T) {
		s := scriptOf(false, pending, firstRed, inRepeat, passedAgain)
		s.Graphql = []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")}
		res, all := merge(t, s, nil)
		if res.Outcome != wire.OutcomeOK || res.Detail != text {
			t.Fatalf("got %+v", res)
		}
		pinned(t, all)
	})
	// The wait after the edit of the text looks at the same head commit again.
	for name, jobs := range map[string][]step{
		"both waits name the repeat":      {jobsStep("build", "failure", "lint", "success")},
		"only the first wait can name it": {{Stderr: "HTTP 404", Exit: 1}},
	} {
		t.Run("repeated, then the text is signed off: "+name, func(t *testing.T) {
			s := scriptOf(false, pending, firstRed, inRepeat, passedAgain, passedAgain)
			s.Jobs = jobs
			s.Repo, s.Edit = []step{{Stdout: "PR_BODY\n"}}, []step{{}}
			s.Graphql = []step{queueStep(true, "OPEN", false, 0, ""), queueStep(true, "MERGED", false, 0, "")}
			res, all := merge(t, s, nil)
			if res.Outcome != wire.OutcomeOK || res.Detail != text {
				t.Fatalf("got %+v", res)
			}
			if findCall(all, "PATCH") == nil {
				t.Fatal("the text was not edited")
			}
			pinned(t, all)
		})
	}
	// The repeat and the first removal end up on one line of the detail.
	t.Run("repeated, removed from the queue, merged at the second try", func(t *testing.T) {
		s := scriptOf(false, pending, firstRed, inRepeat, passedAgain)
		first := removedStep(1, "failed_checks", baseSHA)
		s.Graphql = []step{
			queueStep(true, "OPEN", false, 0, ""), first, first,
			queueStep(true, "OPEN", true, 0, ""), queueStep(true, "MERGED", false, 0, ""),
		}
		s.Runs = append(s.Runs, queueRuns())
		s.Jobs = []step{jobs("cancelled", "cancelled")} // spelling-ok: the value GitHub sends
		res, _ := merge(t, s, nil)
		if res.Outcome != wire.OutcomeOK || !strings.HasPrefix(res.Detail, text+" "+wire.CheckDetailRemoved) ||
			!strings.HasSuffix(res.Detail, "The merge queue merged it.") {
			t.Fatalf("got %+v", res)
		}
		parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonRed, Repeated: []string{"build"}})
	})
	t.Run("repeated, still red", func(t *testing.T) {
		res, all := merge(t, scriptOf(false, pending, firstRed, inRepeat, redAgain), nil)
		if res.Outcome != wire.OutcomeFailed || res.Detail != "Checks failed: build. They were repeated once for this commit." {
			t.Fatalf("got %+v", res)
		}
		if call := findCall(all, "pr merge"); call != nil {
			t.Fatalf("merge call %q", call)
		}
	})
	t.Run("red at the start with none pending is not repeated", func(t *testing.T) {
		res, all := merge(t, scriptOf(false, firstRed, passedAgain), nil)
		if res.Outcome != wire.OutcomeFailed || len(posts(all)) != 0 || findCall(all, "pr merge") != nil {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("another head was tested", func(t *testing.T) {
		s := scriptOf(false, pending, look{buildGreen, []ghRun{pass(11, 1)}})
		// The push is taken back before the look after the wait.
		s.View = []step{head, view("OPEN", otherSHA, ""), head}
		res, all := merge(t, s, nil)
		if res.Outcome != wire.OutcomeFailed || res.Detail != "somebody else pushed to the branch of the pull request while its checks ran" {
			t.Fatalf("got %+v", res)
		}
		if call := findCall(all, "pr merge"); call != nil {
			t.Fatalf("merge call %q", call)
		}
	})
	t.Run("both waits of a merge after a rebase repeat", func(t *testing.T) {
		const oldSHA = "1111111111111111111111111111111111111111"
		old := view("OPEN", oldSHA, "")
		s := scriptOf(false, pending, firstRed, inRepeat, passedAgain, firstRed, inRepeat, passedAgain)
		s.Compare = behind()
		// Start, three looks and the read after them, the new head, three
		// looks and the read after them, after merge.
		s.View = append(slices.Repeat([]step{old}, 5), append(slices.Repeat([]step{head}, 5), merged)...)
		res, all := merge(t, s, (&rebaser{head: headSHA}).rebase)
		if res.Outcome != wire.OutcomeOK || res.Detail != text+" "+text {
			t.Fatalf("got %+v", res)
		}
		if got := posts(all); len(got) != 2 {
			t.Fatalf("POST calls %q", got)
		}
		pinned(t, all)
	})
}

func renamedView(sha string) step {
	st := view("OPEN", sha, "")
	st.Stdout = strings.Replace(st.Stdout, "{", `{"url":"https://github.com/example/store/pull/42",`, 1)
	return st
}

func TestRepeatAfterRename(t *testing.T) {
	for _, repo := range []string{"store", "third"} {
		t.Run(repo, func(t *testing.T) {
			s := scriptOf(false, firstRed, inRepeat, passedAgain)
			s.View = []step{renamedView(headSHA)}
			for i := range s.Checks {
				s.Checks[i].Stdout = strings.ReplaceAll(s.Checks[i].Stdout, "example/shop/", "example/"+repo+"/")
			}
			dir := fakeGH(t, s, true)
			res, _ := waitCI(t)
			got := posts(calls(t, dir))
			if repo == "third" {
				if res.Outcome != wire.OutcomeFailed || len(got) != 0 {
					t.Fatalf("foreign link: %+v, posts %v", res, got)
				}
				return
			}
			if res.Outcome != wire.OutcomeOK || !slices.Equal(got, []string{"repos/example/store/actions/runs/11/rerun-failed-jobs"}) {
				t.Fatalf("got %+v, posts %v", res, got)
			}
		})
	}
}
