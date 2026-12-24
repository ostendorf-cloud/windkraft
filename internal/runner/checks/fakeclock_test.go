// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
)

// mergeOnFakeClock is runOnFakeClock for a merge check.
func mergeOnFakeClock(t *testing.T, s script, c *checks.Checker, timeout time.Duration) (checks.Result, [][]string) {
	t.Helper()
	return runOnFakeClock(t, s, c, gen.MergePullRequest, timeout)
}

// runOnFakeClock runs a check on the clock of a synctest bubble, so the timeout
// passes only while the check sleeps and the speed of the host cannot end it
// early. A list the script leaves nil answers like fakeGH and the fake gh
// program. It returns the result and the arguments of every call of gh.
func runOnFakeClock(t *testing.T, s script, c *checks.Checker, action gen.CheckAction, timeout time.Duration) (res checks.Result, calls [][]string) {
	t.Helper()
	s.setDefaults()
	// A real program would run outside of the bubble, so Exec answers here.
	c.Exec = func(ctx context.Context, name string, args ...string) (checks.Output, error) {
		if name == "gh" {
			calls = append(calls, args)
		}
		answer, ok := s.answer(name, args)
		if !ok {
			t.Errorf("no scripted answer for %s %q", name, args)
			answer = step{Exit: 98}
		}
		return checks.Output{Stdout: answer.Stdout, Stderr: answer.Stderr, ExitCode: answer.Exit}, ctx.Err()
	}
	synctest.Test(t, func(t *testing.T) {
		res = run(t, c, action, timeout)
	})
	return res, calls
}

func (s *script) setDefaults() {
	for _, d := range []struct {
		list  *[]step
		steps []step
	}{
		{&s.Graphql, noQueue()},
		{&s.Compare, upToDate()},
		{&s.Rules, noRules()},
		{&s.Branch, noProtection()},
		{&s.Alerts, []step{{Stdout: "[]"}}},
		{&s.Runs, []step{runsStep()}},
		{&s.MergeState, []step{mergeStateStep("OPEN", "MERGEABLE", "CLEAN", false)}},
		{&s.Rerun, []step{{}}},
		{&s.Commit, []step{{}}},
	} {
		if *d.list == nil {
			*d.list = d.steps
		}
	}
}

// answer takes the next step for a call, like the fake gh program: a step is
// dropped after it was used, except the last one of its list.
func (s *script) answer(name string, args []string) (step, bool) {
	line := name + " " + strings.Join(args, " ")
	var list *[]step
	switch {
	case line == "git config --get user.name":
		return step{Stdout: "Test Owner\n"}, true
	case line == "git config --get user.email":
		return step{Stdout: "owner@example.com\n"}, true
	case name != "gh" || len(args) < 2:
	case args[0] == "run":
		// The notes of red checks: without a script a call answers nothing.
		return step{}, true
	case args[0] == "pr" && args[1] == "view" && strings.Contains(line, "autoMergeRequest"):
		list = &s.MergeState
	case args[0] == "pr" && args[1] == "view":
		list = &s.View
	case args[0] == "pr" && args[1] == "checks":
		list = &s.Checks
	case args[0] == "pr" && args[1] == "merge" && slices.Contains(args, "--disable-auto"):
		list = &s.DisableAuto
	case args[0] == "pr" && args[1] == "merge":
		list = &s.Merge
	case args[0] == "api":
		target := args[1]
		if target == "-X" && len(args) > 3 {
			target = args[3]
		}
		path, _, _ := strings.Cut(target, "?")
		switch {
		case slices.Contains(args, "PATCH"):
			list = &s.Edit
		case path == "graphql":
			list = &s.Graphql
		case strings.Contains(path, "/rules/branches/"):
			list = &s.Rules
		case strings.HasSuffix(path, "/code-scanning/alerts"):
			list = &s.Alerts
		case strings.Contains(path, "/branches/"):
			list = &s.Branch
		case path == "repos/example/shop":
			list = &s.Repo
		case strings.HasSuffix(path, "/actions/runs"):
			list = &s.Runs
		case strings.HasSuffix(path, "/jobs"):
			list = &s.Jobs
		case strings.HasSuffix(path, "/rerun-failed-jobs"):
			list = &s.Rerun
		case strings.Contains(path, "/compare/"):
			list = &s.Compare
		case strings.HasSuffix(path, "/check-runs"):
			list = &s.CheckRuns
		// The path of a commit status holds /commits/ too.
		case strings.HasSuffix(path, "/status"):
			list = &s.Statuses
		case strings.Contains(path, "/commits/"):
			list = &s.Commit
		}
	}
	if list == nil || len(*list) == 0 {
		return step{}, false
	}
	next := (*list)[0]
	if len(*list) > 1 {
		*list = (*list)[1:]
	}
	return next, true
}
