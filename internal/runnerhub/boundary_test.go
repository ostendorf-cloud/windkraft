// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// What the hello says about the box is stored: the state when the server knows
// it, the reason cut to its limit, and nothing for a runner that says nothing.
func TestTheHelloStoresTheBoxOfTheRunner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	long := strings.Repeat("y", 1500)
	for _, c := range []struct {
		name          string
		boundary      *wire.Boundary
		state, reason string
	}{
		{"active", &wire.Boundary{State: "active", Reason: "left over"}, "active", ""},
		{"off", &wire.Boundary{State: "off", Reason: "bwrap is missing"}, "off", "bwrap is missing"},
		{"unavailable with a long reason", &wire.Boundary{State: "unavailable", Reason: long}, "unavailable", long[:1000]},
		{"unsafe bytes", &wire.Boundary{State: "unavailable", Reason: "a\x00b"}, "unavailable", "ab"},
		{"unknown state", &wire.Boundary{State: "sideways", Reason: "r"}, "", ""},
		{"no field after a field", nil, "", ""},
	} {
		// The stages share one runner: a hello replaces what the one before said.
		e.connect(wire.Hello{Version: "1", Boundary: c.boundary})
		recv(t, e.reports.hellos, "hello")
		var state, reason string
		if err := e.pool.QueryRow(t.Context(),
			`SELECT coalesce(boundary_state, ''), coalesce(boundary_reason, '') FROM runners_public WHERE id = $1`,
			e.runnerID).Scan(&state, &reason); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if state != c.state || reason != c.reason {
			t.Errorf("%s: stored %q with %d bytes of reason %.40q, want %q and %.40q", c.name, state, len(reason), reason, c.state, c.reason)
		}
	}
}
