// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func jsonStep(v any) step {
	b, _ := json.Marshal(v)
	return step{Stdout: string(b)}
}

// rules is a page of rules that requires the names, after filler other rules.
func rules(filler int, names ...string) step {
	all := []map[string]any{}
	for range filler {
		all = append(all, map[string]any{"type": "deletion"})
	}
	var list []map[string]any
	for _, n := range names {
		list = append(list, map[string]any{"context": n})
	}
	if len(list) > 0 {
		all = append(all, map[string]any{"type": "required_status_checks", "parameters": map[string]any{"required_status_checks": list}})
	}
	return jsonStep(all)
}

func protection(level string, contexts []string, pinned map[string]int) step {
	var list []map[string]any
	for name, app := range pinned {
		list = append(list, map[string]any{"context": name, "app_id": app})
	}
	return jsonStep(map[string]any{"protection": map[string]any{"required_status_checks": map[string]any{
		"enforcement_level": level, "contexts": contexts, "checks": list,
	}}})
}

// openOnMain is an open pull request into main that a merge can take.
func openOnMain(state string) step {
	return jsonStep(map[string]string{"state": state, "headRefOid": headSHA, "body": "", "baseRefName": "main", "headRefName": "windkraft/1", "title": "feat: x"})
}

func requiredScript(required []string, looks ...step) script {
	return script{View: []step{openOnMain("OPEN")}, Checks: looks, Rules: []step{rules(0, required...)}, Merge: []step{{}}}
}

// checkLooks counts the calls of gh pr checks before the first merge call.
func checkLooks(all [][]string) (before int) {
	for _, c := range all {
		joined := strings.Join(c, " ")
		if strings.HasPrefix(joined, "pr merge") {
			break
		}
		if strings.HasPrefix(joined, "pr checks") && !strings.Contains(joined, "--help") {
			before++
		}
	}
	return before
}

func logged(c *checks.Checker) *bytes.Buffer {
	var b bytes.Buffer
	c.Logger = slog.New(slog.NewTextHandler(&b, nil))
	return &b
}

const refusedSource = "gh: Resource not accessible by integration (HTTP 403)"

func TestRequiredCheckIsWaitedFor(t *testing.T) {
	early := list("analyze", "pass")
	done := list("analyze", "pass", "test", "pass")
	t.Run("wait_for_ci answers ok only after it reported", func(t *testing.T) {
		res, all := runOnFakeClock(t, requiredScript([]string{"test"}, early, done), newChecker(), gen.WaitForCi, 10*time.Second)
		if res.Outcome != wire.OutcomeOK || res.Detail != "" || checkLooks(all) != 2 {
			t.Fatalf("got %+v after %d looks", res, checkLooks(all))
		}
	})
	t.Run("merge_pull_request does not merge before it reported", func(t *testing.T) {
		s := requiredScript([]string{"test"}, early, early, done)
		s.View = []step{openOnMain("OPEN"), openOnMain("OPEN"), openOnMain("OPEN"), openOnMain("OPEN"), openOnMain("MERGED")}
		res, all := runOnFakeClock(t, s, newChecker(), gen.MergePullRequest, 10*time.Second)
		if res.Outcome != wire.OutcomeOK || !hasMergeCall(all) || checkLooks(all) != 3 {
			t.Fatalf("got %+v after %d looks", res, checkLooks(all))
		}
	})
	t.Run("a commit status counts as reported", func(t *testing.T) {
		// gh pr checks lists a commit status like a check run.
		s := requiredScript([]string{"ci/external"}, list("ci/external", "pass"))
		if res, _ := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, 5*time.Second); res.Outcome != wire.OutcomeOK {
			t.Fatalf("got %+v", res)
		}
	})
	for _, action := range []gen.CheckAction{gen.WaitForCi, gen.MergePullRequest} {
		t.Run("never reported ends in a timeout with its name: "+string(action), func(t *testing.T) {
			res, all := runOnFakeClock(t, requiredScript([]string{"test", "lint"}, early), newChecker(), action, time.Second)
			if res.Outcome != wire.OutcomeTimeout || !strings.Contains(res.Detail, "Required checks that have not reported: lint, test. no result after 1s") {
				t.Fatalf("got %+v", res)
			}
			if hasMergeCall(all) {
				t.Error("merged")
			}
		})
		t.Run("no check at all is no answer: "+string(action), func(t *testing.T) {
			c := newChecker()
			c.Opts.AllowMergeWithoutChecks = true
			res, all := runOnFakeClock(t, requiredScript([]string{"test"}, step{Stdout: "[]"}), c, action, time.Second)
			if res.Outcome != wire.OutcomeTimeout || strings.Contains(res.Detail, "no checks") || hasMergeCall(all) || checkLooks(all) < 2 {
				t.Fatalf("got %+v after %d looks", res, checkLooks(all))
			}
		})
	}
	t.Run("a timeout names at most 10 checks", func(t *testing.T) {
		var names []string
		for i := range 12 {
			names = append(names, "t"+strconv.Itoa(10+i))
		}
		res, _ := runOnFakeClock(t, requiredScript(names, early), newChecker(), gen.WaitForCi, time.Second)
		if !strings.Contains(res.Detail, "t18, t19 and 2 more.") {
			t.Fatalf("got %+v", res)
		}
	})
}

func TestRequiredCheckSources(t *testing.T) {
	tests := []struct {
		name          string
		rules, branch []step
		// missing is the list a timeout names, empty when the check ends ok.
		missing string
	}{
		{name: "rulesets", rules: []step{rules(0, "a")}, missing: "a"},
		{name: "classic contexts", branch: []step{protection("non_admins", []string{"b"}, nil)}, missing: "b"},
		{name: "classic checks", branch: []step{protection("everyone", nil, map[string]int{"b": 15368})}, missing: "b"},
		{name: "both", rules: []step{rules(0, "a", "b")}, branch: []step{protection("everyone", []string{"b", "c"}, nil)}, missing: "a, b, c"},
		{name: "second page", rules: []step{rules(100), rules(0, "d")}, missing: "d"},
		{name: "protection off", branch: []step{protection("off", []string{"b"}, nil)}},
		{name: "a transient error is repeated", rules: []step{{Stderr: "HTTP 502", Exit: 1}, rules(0, "a")}, missing: "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := requiredScript(nil, list("analyze", "pass"))
			s.Rules, s.Branch = tt.rules, tt.branch
			timeout := 5 * time.Second
			if tt.missing != "" {
				timeout = time.Second
			}
			res, _ := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, timeout)
			if tt.missing == "" {
				if res.Outcome != wire.OutcomeOK || res.Detail != "" {
					t.Fatalf("got %+v", res)
				}
				return
			}
			want := "Required checks that have not reported: " + tt.missing + ". no result after 1s"
			if res.Outcome != wire.OutcomeTimeout || res.Detail != want {
				t.Fatalf("got %+v, want %q", res, want)
			}
		})
	}
}

func TestRequiredCheckSourceNotReadable(t *testing.T) {
	denied := []step{{Stderr: refusedSource, Exit: 1}}
	const note = "The required checks of main could not be read from the rulesets: Resource not accessible by integration (HTTP 403)."
	t.Run("the behavior stays and one line is logged", func(t *testing.T) {
		s := requiredScript(nil, list("analyze", "pending"), list("analyze", "pass"))
		s.Rules = denied
		c := newChecker()
		log := logged(c)
		res, all := runOnFakeClock(t, s, c, gen.WaitForCi, 5*time.Second)
		if res.Outcome != wire.OutcomeOK || !strings.HasPrefix(res.Detail, note) {
			t.Fatalf("got %+v", res)
		}
		if n := strings.Count(log.String(), "required checks could not be read"); n != 1 || !strings.Contains(log.String(), `source="the rulesets"`) {
			t.Errorf("%d lines: %s", n, log)
		}
		if n := countCalls(all, "/rules/branches/"); n != 1 {
			t.Errorf("%d reads of the rules", n)
		}
	})
	t.Run("the names of the other source count", func(t *testing.T) {
		s := requiredScript(nil, list("analyze", "pass"))
		s.Rules, s.Branch = denied, []step{protection("everyone", []string{"test"}, nil)}
		res, _ := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, time.Second)
		if res.Outcome != wire.OutcomeTimeout || !strings.Contains(res.Detail, "not reported: test.") || !strings.Contains(res.Detail, "\n\n"+note) {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("the note survives a merge and leaves the red names alone", func(t *testing.T) {
		s := requiredScript(nil, list("analyze", "pass"))
		s.View = []step{openOnMain("OPEN"), openOnMain("MERGED")}
		s.Rules = denied
		res, _ := runOnFakeClock(t, s, newChecker(), gen.MergePullRequest, 5*time.Second)
		if res.Outcome != wire.OutcomeOK || !strings.HasPrefix(res.Detail, note) {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("red names are read without the note", func(t *testing.T) {
		s := requiredScript(nil, list("build", "fail"))
		s.Rules = denied
		res, _ := runOnFakeClock(t, s, newChecker(), gen.MergePullRequest, 5*time.Second)
		if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "\n\n"+note) {
			t.Fatalf("got %+v", res)
		}
		if got := wire.ParseCheckDetail(res.Detail).Red; len(got) != 1 || got[0] != "build" {
			t.Errorf("red = %q", got)
		}
	})
}

func TestRedCheckNextToMissingRequired(t *testing.T) {
	// analyze of run 11 is red, and the required test has not reported.
	redOnly := []ghCheck{{"analyze", "fail", 11}}
	greenOnly := []ghCheck{{"analyze", "pass", 11}}
	all := []ghCheck{{"analyze", "pass", 11}, {"test", "pass", 12}}
	waiting := ghRun{12, 1, "queued", ""}
	scripted := func(looks ...look) script {
		s := scriptOf(false, looks...)
		s.View = []step{openOnMain("OPEN")}
		s.Rules = []step{rules(0, "test")}
		return s
	}
	for _, action := range []gen.CheckAction{gen.WaitForCi, gen.MergePullRequest} {
		t.Run(string(action), func(t *testing.T) {
			t.Run("waits while a run goes on", func(t *testing.T) {
				res, all := runOnFakeClock(t, scripted(look{redOnly, []ghRun{red(11, 1), waiting}}), newChecker(), action, time.Second)
				if res.Outcome != wire.OutcomeTimeout || len(posts(all)) != 0 || countCalls(all, "/actions/runs?") == 0 {
					t.Fatalf("got %+v, %q", res, all)
				}
			})
			t.Run("repeats once when all runs ended and then fails", func(t *testing.T) {
				ended := look{redOnly, []ghRun{red(11, 1)}}
				again := look{redOnly, []ghRun{red(11, 2)}}
				s := scripted(ended, ended, again)
				if action == gen.WaitForCi {
					s = scripted(ended, again)
				}
				res, all := runOnFakeClock(t, s, newChecker(), action, 10*time.Second)
				if res.Outcome != wire.OutcomeFailed || len(posts(all)) != 1 || hasMergeCall(all) {
					t.Fatalf("got %+v, %q", res, posts(all))
				}
				parsed(t, res.Detail, wire.CheckDetail{Reason: wire.CheckReasonRed, Red: []string{"analyze"}})
			})
		})
	}
	ended := look{redOnly, []ghRun{red(11, 1)}}
	t.Run("a passed repeat and a reported required check end ok", func(t *testing.T) {
		res, _ := runOnFakeClock(t, scripted(ended, look{all, []ghRun{pass(11, 2), pass(12, 1)}}), newChecker(), gen.WaitForCi, 20*time.Second)
		if res.Outcome != wire.OutcomeOK || res.Detail != "Failed first and passed on the repeat: analyze." {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a passed repeat with the check still missing waits", func(t *testing.T) {
		res, _ := runOnFakeClock(t, scripted(ended, look{greenOnly, []ghRun{pass(11, 2)}}), newChecker(), gen.WaitForCi, time.Second)
		if res.Outcome != wire.OutcomeTimeout || !strings.Contains(res.Detail, "not reported: test.") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("runs that GitHub refuses to show fail as before", func(t *testing.T) {
		s := scripted(ended)
		s.Runs = []step{{Stderr: refusedSource, Exit: 1}}
		res, _ := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, 5*time.Second)
		if res.Outcome != wire.OutcomeFailed || !strings.Contains(res.Detail, "Not repeated: ") {
			t.Fatalf("got %+v", res)
		}
	})
}

func TestRequiredChecksWithAFineGrainedToken(t *testing.T) {
	scripted := func(branch step) script {
		return script{
			View: []step{openOnMain("OPEN")}, Checks: refused(), Branch: []step{branch},
			Runs: []step{runsStep(runOf(1, "check", 1, 1, "completed", "success"))}, Statuses: []step{statusesStep()},
			Jobs: []step{jobsStep("go-test", "success")},
		}
	}
	required := pageStep("jobs", 2, []map[string]any{{"id": 11, "name": "go-test"}})
	for _, tc := range []struct {
		name          string
		first, second step
		want          string
	}{
		{"required job on second page", pageStep("jobs", 2, []map[string]any{{"id": 12, "name": "lint"}}), required, ""},
		{"repeated job", required, required, "GitHub listed 1 of 2 jobs"},
		{"empty page", required, jobsStep(), "GitHub listed 1 of 2 jobs"},
		{"second page refused", required, step{Stderr: "HTTP 403", Exit: 1}, "HTTP 403"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scripted(protection("everyone", []string{"go-test"}, nil))
			s.Jobs = cycle(tc.first, tc.second)
			res, calls := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, 5*time.Second)
			if !requested(calls, "/jobs?filter=all&per_page=100&page=2") {
				t.Error("missing second page")
			}
			if tc.want == "" {
				if res.Outcome != wire.OutcomeOK || res.Detail != "" {
					t.Fatalf("got %+v", res)
				}
			} else if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, tc.want) {
				t.Fatalf("got %+v", res)
			}
		})
	}
	t.Run("the name of a job counts", func(t *testing.T) {
		res, all := runOnFakeClock(t, scripted(protection("everyone", []string{"go-test"}, nil)), newChecker(), gen.WaitForCi, 5*time.Second)
		if res.Outcome != wire.OutcomeOK || res.Detail != "" {
			t.Fatalf("got %+v", res)
		}
		if countCalls(all, "actions/runs/1001/jobs?filter=all&per_page=100&page=1") != 1 {
			t.Errorf("calls: %q", all)
		}
	})
	t.Run("a required job without a run is waited for", func(t *testing.T) {
		res, _ := runOnFakeClock(t, scripted(protection("everyone", []string{"go-test", "go-lint"}, nil)), newChecker(), gen.WaitForCi, time.Second)
		if res.Outcome != wire.OutcomeTimeout || !strings.Contains(res.Detail, "not reported: go-lint.") {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("a check of another app is named and not waited for", func(t *testing.T) {
		s := scripted(protection("everyone", nil, map[string]int{"go-test": 15368, "coverage": 42}))
		res, _ := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, 5*time.Second)
		if res.Outcome != wire.OutcomeOK || res.Detail != "Not waited for, because the token of gh cannot see it: coverage." {
			t.Fatalf("got %+v", res)
		}
	})
	t.Run("jobs that cannot be read are a failed look", func(t *testing.T) {
		s := scripted(protection("everyone", []string{"go-test"}, nil))
		s.Jobs = []step{{Stderr: "HTTP 502", Exit: 1}}
		res, _ := runOnFakeClock(t, s, newChecker(), gen.WaitForCi, 5*time.Second)
		if res.Outcome != wire.OutcomeError || !strings.Contains(res.Detail, "HTTP 502") {
			t.Fatalf("got %+v", res)
		}
	})
}
