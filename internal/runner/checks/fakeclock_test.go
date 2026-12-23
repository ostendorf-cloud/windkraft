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

// mergeOnFakeClock runs a merge check on the clock of a synctest bubble, so the
// timeout passes only while the check sleeps and the speed of the host cannot
// end it early. It returns the result and the arguments of every call of gh.
func mergeOnFakeClock(t *testing.T, s script, c *checks.Checker, timeout time.Duration) (res checks.Result, calls [][]string) {
	t.Helper()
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
		res = run(t, c, gen.MergePullRequest, timeout)
	})
	return res, calls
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
		path, _, _ := strings.Cut(args[1], "?")
		switch {
		case slices.Contains(args, "PATCH"):
			list = &s.Edit
		case path == "graphql":
			list = &s.Graphql
		case strings.Contains(path, "/rules/branches/"):
			list = &s.Rules
		case strings.Contains(path, "/branches/"):
			list = &s.Branch
		case path == "repos/example/shop":
			list = &s.Repo
		case strings.HasSuffix(path, "/actions/runs"):
			list = &s.Runs
		case strings.HasSuffix(path, "/jobs"):
			list = &s.Jobs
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
