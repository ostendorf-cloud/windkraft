// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

// syncBuffer is a log destination that several goroutines write.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// enablePlugin commits .claude/settings.json to the default branch of the remote.
func enablePlugin(t *testing.T, remote string) {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "clone")
	testutil.Git(t, filepath.Dir(clone), "clone", "--quiet", remote, clone)
	if err := os.MkdirAll(filepath.Join(clone, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	settings := `{"enabledPlugins":{"` + skillsID + `":true}}`
	if err := os.WriteFile(filepath.Join(clone, ".claude", "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	testutil.Git(t, clone, "add", ".claude/settings.json")
	testutil.Git(t, clone, "commit", "--quiet", "-m", "chore: enable a plugin")
	testutil.Git(t, clone, "push", "--quiet", "origin", "main")
}

// pluginRig is a rig whose host answers `plugin list` with list. calls counts the answers.
func pluginRig(t *testing.T, list string, require bool) (*rig, *syncBuffer, *int) {
	t.Helper()
	logs, calls := &syncBuffer{}, new(int)
	var mu sync.Mutex
	g := newRig(t, func(o *runner.Options) {
		o.Logger = slog.New(slog.NewJSONHandler(logs, nil))
		o.RequireEnabledPlugins = require
		o.PluginExec = func(string) checks.Exec {
			return func(context.Context, string, ...string) (checks.Output, error) {
				mu.Lock()
				defer mu.Unlock()
				*calls++
				if list == "" {
					return checks.Output{}, errors.New("program claude not found")
				}
				return checks.Output{Stdout: list}, nil
			}
		}
	})
	return g, logs, calls
}

const skillsID = "skills@market"

func TestMissingPluginWarnsAndTheAgentStarts(t *testing.T) {
	g, logs, _ := pluginRig(t, `[]`, false)
	enablePlugin(t, g.remote)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if !strings.Contains(logs.String(), `"enabled plugin is not loaded"`) || !strings.Contains(logs.String(), skillsID) {
		t.Fatalf("no warning in the log:\n%s", logs.String())
	}
	brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
	if err != nil || string(brief) != g.expectedBrief() {
		t.Fatalf("brief %q %v", brief, err)
	}
}

func TestMissingPluginFailsBeforeTheAgentWhenRequired(t *testing.T) {
	g, _, _ := pluginRig(t, `[]`, true)
	enablePlugin(t, g.remote)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "enabled plugin "+skillsID+" is not loaded on this runner") {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if fin.ExitCode != nil || g.srv.output(start.RunID) != "" {
		t.Fatalf("the agent ran: %+v", fin)
	}
}

func TestFailedPluginListFailsWhenRequiredAndWarnsOtherwise(t *testing.T) {
	g, _, _ := pluginRig(t, "", true)
	enablePlugin(t, g.remote)
	if _, fin := runOne(t, g, "mode=ok\n"); fin.Error == nil || !strings.Contains(*fin.Error, "is not loaded on this runner") {
		t.Fatalf("unexpected finished frame %+v", fin)
	}

	g, logs, _ := pluginRig(t, "", false)
	enablePlugin(t, g.remote)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if !strings.Contains(logs.String(), "cannot be listed") {
		t.Fatalf("no warning:\n%s", logs.String())
	}
	if brief, _ := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md")); string(brief) != g.expectedBrief() {
		t.Fatalf("brief %q", brief)
	}
}

func TestLoadedPluginIsLoggedAndNamedInTheBrief(t *testing.T) {
	skills := t.TempDir()
	for _, s := range []string{"go", "api"} {
		if err := os.MkdirAll(filepath.Join(skills, "skills", s), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	path, err := json.Marshal(skills)
	if err != nil {
		t.Fatal(err)
	}
	// Another worktree has its own install at another version, listed first.
	stale := t.TempDir()
	if err := os.MkdirAll(filepath.Join(stale, "skills", "old"), 0o750); err != nil {
		t.Fatal(err)
	}
	stalePath, err := json.Marshal(stale)
	if err != nil {
		t.Fatal(err)
	}
	otherWorktree, err := json.Marshal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	list := `[{"id":"` + skillsID + `","version":"old","enabled":true,"installPath":` + string(stalePath) + `,"projectPath":` + string(otherWorktree) + `},
	 {"id":"` + skillsID + `","version":"abc","enabled":true,"installPath":` + string(path) + `},
	 {"id":"unrelated@market","version":"1","enabled":true}]`
	g, logs, _ := pluginRig(t, list, true)
	enablePlugin(t, g.remote)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	for _, want := range []string{`"plugins of the session"`, skillsID + `@abc`, `"api"`, `"go"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs.String())
		}
	}
	for _, stale := range []string{skillsID + `@old`, `"old"`} {
		if strings.Contains(logs.String(), stale) {
			t.Errorf("log holds %q of another worktree:\n%s", stale, logs.String())
		}
	}
	if strings.Contains(logs.String(), "enabled plugin is not loaded") {
		t.Errorf("unexpected warning:\n%s", logs.String())
	}
	brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
	want := g.expectedBrief() + "\n# Skills\n\nPlugins loaded in this session: " + skillsID + "@abc. Their skills hold the conventions of the repository.\n"
	if err != nil || string(brief) != want {
		t.Fatalf("brief %q %v, want %q", brief, err, want)
	}
}

func TestRepositoryWithoutPluginsDoesNotListThem(t *testing.T) {
	g, _, calls := pluginRig(t, `[]`, true)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if *calls != 0 {
		t.Fatalf("plugin list ran %d times", *calls)
	}
	if brief, _ := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md")); string(brief) != g.expectedBrief() {
		t.Fatalf("brief %q", brief)
	}
}
