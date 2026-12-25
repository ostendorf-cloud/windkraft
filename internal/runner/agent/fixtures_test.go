// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// fixture reads a recording of scripts/record_agent_fixtures.py. A recording that does
// not exist yet skips the test with the reason, so a missing recording is never a pass.
func fixture(t *testing.T, name, kase string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name, kase+".bin")) //nolint:gosec // the path is built from the names of the test
	if os.IsNotExist(err) {
		t.Skipf("no fixture %s/%s: run scripts/record_agent_fixtures.py on a signed-in host", name, kase)
	}
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// fixtureFile reads the other file of a recording, for example the error output of a headless case.
func fixtureFile(t *testing.T, name, kase, suffix string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name, kase+suffix)) //nolint:gosec // the path is built from the names of the test
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type fixtureMeta struct {
	Agent   string `json:"agent"`
	Version string `json:"version"`
	Home    string `json:"home"`
}

func meta(t *testing.T, name, kase string) fixtureMeta {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name, kase+".json")) //nolint:gosec // the path is built from the names of the test
	if err != nil {
		t.Skipf("no fixture %s/%s", name, kase)
	}
	var m fixtureMeta
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// The versions in the recordings are the versions the adapters name as verified.
func TestAdaptersNameTheVersionOfTheirRecordings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		adapter agent.Versioned
	}{
		{"claude", agent.Claude{Binary: "claude"}},
		{"codex", agent.Codex{Binary: "codex"}},
		{"antigravity", agent.Antigravity{Binary: "agy"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := meta(t, tt.name, "version").Version
			if !strings.Contains(got, tt.adapter.VerifiedVersion()) {
				t.Fatalf("recorded %q does not hold the verified version %q", got, tt.adapter.VerifiedVersion())
			}
		})
	}
}

// With an empty HOME Claude Code shows no working session and claims no usage limit. It
// draws its theme picker first: the runner answers it and meets the sign-in screen after it,
// so the first screen of an empty HOME is a dialog and not yet blocked.
func TestSignedOutScreenOfClaude(t *testing.T) {
	t.Parallel()
	screen := fixture(t, "claude", "signed-out")
	if m := meta(t, "claude", "signed-out"); m.Home != "empty" {
		t.Fatalf("recorded with home %q", m.Home)
	}
	a := agent.Claude{}
	if got := a.Startup(screen); got.Working || got.Dialog != "theme" {
		t.Fatalf("Startup = %+v, want no working session and the dialog %q", got, "theme")
	}
	if limit := a.DetectUsageLimit(screen, time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)); limit.Hit {
		t.Fatalf("DetectUsageLimit = %+v on a signed-out screen", limit)
	}
}

// The runner runs a program headless or in a terminal, and an adapter implements only that way.
func TestEveryAdapterHasOneWayToRun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		adapter  agent.Adapter
		headless bool
	}{
		{agent.Claude{}, false},
		{agent.OpenCode{}, false},
		{agent.Codex{}, true},
		{agent.Antigravity{}, true},
	}
	for _, tt := range tests {
		_, headless := tt.adapter.(agent.Headless)
		_, terminal := tt.adapter.(agent.Terminal)
		if headless != tt.headless || terminal == tt.headless {
			t.Errorf("%s: headless %v, terminal %v, want only one, headless %v", tt.adapter.Type(), headless, terminal, tt.headless)
		}
	}
}
