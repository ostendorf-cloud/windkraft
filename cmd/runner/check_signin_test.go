// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

// The host of these tests is the one of the smoke tests.

package main

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// The warning of check follows the sign-in state of Codex, so a key in CODEX_API_KEY counts.
func TestCheckWarnsThatCodexIsSignedOut(t *testing.T) {
	const notLoggedIn = `"exit": 1, "err": "Not logged in"`
	const warning = "warning: the agent codex reports that it is not signed in"
	tests := []struct {
		name, status, key string
		warns             bool
	}{
		{name: "not logged in with a key", status: notLoggedIn, key: "made-up-key"},
		{name: "not logged in without a key", status: notLoggedIn, warns: true},
		{name: "another error with a key", status: `"exit": 1, "err": "error loading the configuration"`, key: "made-up-key", warns: true},
		{name: "an exit code that says nothing", status: `"exit": 2`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSmokeHost(t, testutil.GHScript{})
			// The fake agent is started by check itself here, with the environment of this process.
			h.signIns(t, `{"login status": {`+tt.status+`}}`)
			t.Setenv("CODEX_API_KEY", tt.key)
			code, stdout, stderr := run(t, nil, "check", "--work-dir", h.workDir, "--claude-binary", h.bin, "--codex-binary", h.bin)
			if code != 0 {
				t.Fatalf("code %d\n%s\n%s", code, stdout, stderr)
			}
			want, not := []string{"the host is ready"}, []string{}
			if tt.warns {
				want = append(want, warning)
			} else {
				not = append(not, warning)
			}
			wantAll(t, stdout, want, not)
		})
	}
}
