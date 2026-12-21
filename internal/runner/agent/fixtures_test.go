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

// With an empty HOME no program shows a working session, and none claims a usage limit.
// Claude Code draws its theme picker first: the runner answers it and meets the sign-in
// screen after it, so the first screen of an empty HOME is a dialog and not yet blocked.
func TestSignedOutScreens(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name        string
		adapter     agent.Adapter
		wantDialog  string
		wantBlocked bool
	}{
		{"claude", agent.Claude{}, "theme", false},
		{"codex", agent.Codex{}, "", false},
		{"antigravity", agent.Antigravity{}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			screen := fixture(t, tt.name, "signed-out")
			if m := meta(t, tt.name, "signed-out"); m.Home != "empty" {
				t.Fatalf("recorded with home %q", m.Home)
			}
			got := tt.adapter.Startup(screen)
			if got.Working || got.Dialog != tt.wantDialog {
				t.Fatalf("Startup = %+v, want no working session and the dialog %q", got, tt.wantDialog)
			}
			if tt.wantBlocked && got.Blocked == "" {
				t.Fatalf("Startup = %+v, want a blocked start", got)
			}
			if limit := tt.adapter.DetectUsageLimit(screen, now); limit.Hit {
				t.Fatalf("DetectUsageLimit = %+v on a signed-out screen", limit)
			}
		})
	}
}

func TestAdaptersWithoutAQuotaFixtureReadNone(t *testing.T) {
	t.Parallel()
	for _, a := range []agent.Adapter{agent.Claude{}, agent.Codex{}, agent.OpenCode{}} {
		if q := a.Quota(t.Context()); q != nil {
			t.Errorf("%s Quota = %d, want nil until a fixture proves it", a.Type(), *q)
		}
		if a.Resumable() && a.Type() != "claude" {
			t.Errorf("%s is resumable without a fixture", a.Type())
		}
	}
}

func TestAntigravityCommand(t *testing.T) {
	t.Parallel()
	got, err := agent.Antigravity{Binary: "agy"}.Command(agent.Spec{Model: "m", AddDirs: []string{"/ro"}, Arguments: []string{"--effort", "high"}, Resume: true, SessionID: "x"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--dangerously-skip-permissions", "--no-server", "--model", "m", "--add-dir", "/ro", "--effort", "high", "-i", agent.Prompt}
	if got.Path != "agy" || strings.Join(got.Args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("got %s %q, want %q", got.Path, got.Args, want)
	}
}

func TestAntigravityStartup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		screen  string
		blocked bool
	}{
		{"nothing yet", "", false},
		{"sign-in", "Welcome to the Antigravity CLI. You are currently not signed in.\r\n Select login method:\r\n 1. Continue with Google\r\n", true},
		{"unknown prompt", "Overwrite the file? (y/n)", true},
		{"ordinary output", "building\r\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.Antigravity{}.Startup([]byte(tt.screen))
			if (got.Blocked != "") != tt.blocked || got.Working || got.Dialog != "" {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestParseAntigravityUsage(t *testing.T) {
	t.Parallel()
	want := func(n int) *int { return &n }
	fixtureUsage := fixture(t, "antigravity", "quota-reading")
	tests := []struct {
		name string
		in   string
		want *int
	}{
		{"the recording: the five hour bucket is the lowest", string(fixtureUsage), want(68)},
		{"a bucket of another group does not count", `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"remaining_fraction":0.5}]},{"name":"Claude and GPT models","buckets":[{"remaining_fraction":0}]}]}}}`, want(50)},
		{"rounded down", `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"remaining_fraction":0.999}]}]}}}`, want(99)},
		{"spent", `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"remaining_fraction":0}]}]}}}`, want(0)},
		{"an error status", `{"status":"ERROR","error":"authentication failed or timed out"}`, nil},
		{"no bucket", `{"status":"SUCCESS","command":{"data":{"groups":[]}}}`, nil},
		{"a value out of range", `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"remaining_fraction":1.5}]}]}}}`, nil},
		{"not JSON", `Please sign in to view account usage.`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.ParseAntigravityUsage([]byte(tt.in))
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
