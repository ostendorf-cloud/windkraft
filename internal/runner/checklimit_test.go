// SPDX-License-Identifier: Elastic-2.0

package runner_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestHeartbeatListsAWaitingCheck(t *testing.T) {
	g := newRig(t, func(o *runner.Options) { o.Checker.Opts.LimitBackoff = time.Hour })
	reset := time.Now().Add(time.Hour)
	testutil.FakeGH(t, testutil.WithGHDefaults(ghScript{
		View:      []ghStep{{Stderr: "GraphQL: API rate limit already exceeded for user ID 1", Exit: 1}},
		RateLimit: []ghStep{{Stdout: fmt.Sprintf(`{"resources":{"graphql":{"remaining":0,"reset":%d}}}`, reset.Unix())}},
	}), false)
	g.start()
	g.srv.waitConns(1)
	check := newCheck(gen.WaitForCi, "https://github.com/example/shop/pull/5")
	g.srv.send(check)

	var got wire.CheckLimit
	g.srv.waitFor("the waiting check in a heartbeat", func() bool {
		if len(g.srv.checkLimits) != 1 {
			return false
		}
		got = g.srv.checkLimits[0]
		return true
	})
	if got.CheckID != check.CheckID || got.Until.Unix() < reset.Unix() || got.WaitedSeconds < 3500 || got.WaitedSeconds > 3700 {
		t.Fatalf("got %+v, reset %s", got, reset)
	}

	g.srv.send(wire.CheckCancel{Type: wire.TypeCheckCancel, CheckID: check.CheckID})
	g.srv.waitFor("a heartbeat without the check", func() bool { return len(g.srv.checkLimits) == 0 })
}
