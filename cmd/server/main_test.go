// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUnknownCommandPrintsUsageWithoutConfiguration(t *testing.T) {
	// No environment is set: an unknown command must not complain about it.
	for _, args := range [][]string{nil, {"nonsense"}, {"serve", "extra"}} {
		if got := run(args); got != 2 {
			t.Errorf("run(%v) = %d, want 2", args, got)
		}
	}
}

func TestVersionNeedsNoConfiguration(t *testing.T) {
	for _, arg := range []string{"version", "--version"} {
		if got := run([]string{arg}); got != 0 {
			t.Errorf("run(%s) = %d, want 0", arg, got)
		}
	}
	if got := versionLine(); got != "windkraft dev (unknown)" {
		t.Errorf("versionLine() = %q", got)
	}
}

func TestHealthcheckNeedsNoDatabaseURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	t.Setenv("WINDKRAFT_LISTEN_ADDR", strings.TrimPrefix(srv.URL, "http://"))

	if got := run([]string{"healthcheck"}); got != 0 {
		t.Errorf("run(healthcheck) = %d, want 0", got)
	}
}

func TestServeRejectsMissingConfiguration(t *testing.T) {
	t.Setenv("WINDKRAFT_DATABASE_URL", "")
	if got := run([]string{"serve"}); got != 1 {
		t.Errorf("run(serve) = %d, want 1", got)
	}
}
