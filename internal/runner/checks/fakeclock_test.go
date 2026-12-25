// SPDX-License-Identifier: Elastic-2.0

package checks_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// mergeOnFakeClock is runOnFakeClock for a merge check.
func mergeOnFakeClock(t *testing.T, s script, c *checks.Checker, timeout time.Duration) (checks.Result, [][]string) {
	t.Helper()
	return runOnFakeClock(t, s, c, gen.MergePullRequest, timeout)
}

// runOnFakeClock runs a check on the clock of a synctest bubble, so the timeout
// passes only while the check sleeps and the speed of the host cannot end it
// early. gh answers like the fake gh program, with the defaults of fakeGH. It
// returns the result and the arguments of every call of gh.
func runOnFakeClock(t *testing.T, s script, c *checks.Checker, action gen.CheckAction, timeout time.Duration) (res checks.Result, calls [][]string) {
	t.Helper()
	s = testutil.WithGHDefaults(s)
	// A real program would run outside of the bubble, so Exec answers here.
	c.Exec = func(ctx context.Context, name string, args ...string) (checks.Output, error) {
		if name == "gh" {
			calls = append(calls, args)
		}
		answer, err := answer(&s, name, args)
		if err != nil {
			t.Error(err)
			answer = step{Exit: 98}
		}
		return checks.Output{Stdout: answer.Stdout, Stderr: answer.Stderr, ExitCode: answer.Exit}, ctx.Err()
	}
	synctest.Test(t, func(t *testing.T) {
		res = run(t, c, action, timeout)
	})
	return res, calls
}

// answer answers git with the identity testutil.FakeGH sets, and gh from the script.
func answer(s *script, name string, args []string) (step, error) {
	switch line := name + " " + strings.Join(args, " "); {
	case line == "git config --get user.name":
		return step{Stdout: "Test Owner\n"}, nil
	case line == "git config --get user.email":
		return step{Stdout: "owner@example.com\n"}, nil
	case name != "gh":
		return step{}, fmt.Errorf("no answer for %s", line)
	}
	return s.Answer(args)
}
