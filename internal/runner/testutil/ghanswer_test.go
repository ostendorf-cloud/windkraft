// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"os/exec"
	"strings"
	"testing"
)

const pull = "https://github.com/example/shop/pull/1"

func TestGHScriptAnswersOnlyWhatACallAsksFor(t *testing.T) {
	s := GHScript{
		View:   []GHStep{{Stdout: `{"state":"OPEN","title":"feat: x"}`}, {Stdout: "no JSON"}},
		Checks: []GHStep{{Stdout: `[{"name":"c","bucket":"fail"}]`, Exit: 1}},
	}
	for _, tt := range []struct {
		args []string
		want GHStep
	}{
		{[]string{"pr", "view", pull, "--json", "state"}, GHStep{Stdout: `{"state":"OPEN"}`}},
		{[]string{"pr", "view", pull, "--json", "state"}, GHStep{Stdout: "no JSON"}},
		{[]string{"pr", "checks", pull, "--json", "name"}, GHStep{Stdout: `[{"name":"c"}]`, Exit: 1}},
	} {
		if got, err := s.Answer(tt.args); err != nil || got != tt.want {
			t.Errorf("%q answered %+v, %v, want %+v", tt.args, got, err, tt.want)
		}
	}
}

func TestGHScriptRefusesWhatItDoesNotKnow(t *testing.T) {
	full := WithGHDefaults(GHScript{View: []GHStep{{}}, Edit: []GHStep{{}}, Rerun: []GHStep{{}}, Statuses: []GHStep{{}}})
	for name, args := range map[string][]string{
		"an unknown field":              {"pr", "view", pull, "--json", "state,merged"},
		"an unknown command":            {"pr", "close", pull},
		"an unknown path":               {"api", "repos/example/shop/pulls/1/files"},
		"a part of a known path":        {"api", "repos/example/shop/x/actions/runs"},
		"a compare without two sides":   {"api", "repos/example/shop/compare/main"},
		"a repository without a name":   {"api", "repos/example"},
		"another method":                {"api", "-X", "DELETE", "repos/example/shop/pulls/1"},
		"a read of what is only edited": {"api", "repos/example/shop/pulls/1"},
		"a merge without a script":      {"pr", "merge", pull, "--squash"},
	} {
		if got, err := full.Answer(args); err == nil {
			t.Errorf("%s: %q answered %+v", name, args, got)
		}
	}
}

// The code under test may go on after a failed call, so the exit code alone does
// not fail a test.
func TestFakeGHRecordsAnUnscriptedCall(t *testing.T) {
	dir := t.TempDir()
	WriteGHScript(t, dir, GHScript{})
	t.Setenv("FAKE_GH_DIR", dir)
	out, err := exec.CommandContext(t.Context(), BuildTool(t, "fakegh"), "pr", "view", pull).CombinedOutput() //nolint:gosec // a program of the test
	if err == nil || !strings.Contains(string(out), "no answer for the call") {
		t.Errorf("got %v, %s", err, out)
	}
	if got, want := unscriptedCalls(t, dir), `["pr","view","`+pull+`"]`+"\n"; got != want {
		t.Errorf("recorded %q, want %q", got, want)
	}
}
