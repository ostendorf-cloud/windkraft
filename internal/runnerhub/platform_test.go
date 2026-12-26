// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestTheHelloStoresThePlatformOfTheRunner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// The stages share one runner: a hello replaces what the one before said.
	for _, c := range []struct{ name, platform, want string }{
		{"wsl", "wsl", "wsl"},
		{"kubernetes", "kubernetes", "kubernetes"},
		{"linux", "linux", "linux"},
		{"unknown value", "darwin", ""},
		{"a value again", "linux", "linux"},
		{"no field after a field", "", ""},
	} {
		e.connect(wire.Hello{Version: "1", Platform: c.platform})
		recv(t, e.reports.hellos, "hello")
		var got string
		if err := e.pool.QueryRow(t.Context(), `SELECT coalesce(platform, '') FROM runners_public WHERE id = $1`, e.runnerID).Scan(&got); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s: stored %q, want %q", c.name, got, c.want)
		}
	}
}
