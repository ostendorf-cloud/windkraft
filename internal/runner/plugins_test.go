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

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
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
func enablePlugin(t *testing.T, g *rig) {
	t.Helper()
	commitSettings(t, g, `{"enabledPlugins":{"`+skillsID+`":true}}`)
}

// commitSettings commits settings as .claude/settings.json to the default branch
// of the remote.
func commitSettings(t *testing.T, g *rig, settings string) {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "clone")
	g.git(filepath.Dir(clone), "clone", "--quiet", g.remote, clone)
	if err := os.MkdirAll(filepath.Join(clone, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(clone, ".claude", "settings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	g.git(clone, "add", ".claude/settings.json")
	g.git(clone, "commit", "--quiet", "-m", "chore: enable a plugin")
	g.git(clone, "push", "--quiet", "origin", "main")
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
	t.Parallel()
	g, logs, _ := pluginRig(t, `[]`, false)
	enablePlugin(t, g)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if !strings.Contains(logs.String(), `"enabled plugin is not loaded"`) || !strings.Contains(logs.String(), skillsID) {
		t.Fatalf("no warning in the log:\n%s", logs.String())
	}
	brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
	if err != nil || string(brief) != g.expectedBrief()+"\n# Skills\n\nMissing plugins: skills@market.\n" {
		t.Fatalf("brief %q %v", brief, err)
	}
}

func TestMissingPluginFailsBeforeTheAgentWhenRequired(t *testing.T) {
	t.Parallel()
	g, _, _ := pluginRig(t, `[]`, true)
	enablePlugin(t, g)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "enabled plugin "+skillsID+" is not loaded on this runner") {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if fin.ExitCode != nil || g.srv.output(start.RunID) != "" {
		t.Fatalf("the agent ran: %+v", fin)
	}
}

func TestFailedPluginListFailsWhenRequiredAndWarnsOtherwise(t *testing.T) {
	t.Parallel()
	g, _, _ := pluginRig(t, "", true)
	enablePlugin(t, g)
	if _, fin := runOne(t, g, "mode=ok\n"); fin.Error == nil || !strings.Contains(*fin.Error, "is not loaded on this runner") {
		t.Fatalf("unexpected finished frame %+v", fin)
	}

	g, logs, _ := pluginRig(t, "", false)
	enablePlugin(t, g)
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
	t.Parallel()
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
	enablePlugin(t, g)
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

func TestRepositoryWithoutPluginsListsThemAndKeepsTheBrief(t *testing.T) {
	t.Parallel()
	g, _, calls := pluginRig(t, `[{"id":"unrelated@market","version":"1","enabled":true},{"id":"own@builtin","enabled":true}]`, true)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if *calls != 1 {
		t.Fatalf("plugin list ran %d times", *calls)
	}
	if brief, _ := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md")); string(brief) != g.expectedBrief() {
		t.Fatalf("brief %q", brief)
	}
	wantContext(t, fin, len(g.expectedBrief()), []wire.RunPlugin{{ID: "unrelated@market", Version: "1"}})
}

// A settings file nobody can read enables nothing, so it ends no run, also when
// the runner requires enabled plugins.
func TestUnreadablePluginSettingsWarnAndThePluginsAreStillListed(t *testing.T) {
	t.Parallel()
	g, logs, calls := pluginRig(t, `[{"id":"`+skillsID+`","version":"abc","enabled":true}]`, true)
	commitSettings(t, g, `{"enabledPlugins":`)
	_, fin := runOne(t, g, "mode=ok\n")
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if !strings.Contains(logs.String(), `"the plugins of the repository cannot be read"`) {
		t.Fatalf("no warning:\n%s", logs.String())
	}
	if *calls != 1 {
		t.Fatalf("plugin list ran %d times", *calls)
	}
	wantContext(t, fin, len(g.expectedBrief()), []wire.RunPlugin{{ID: skillsID, Version: "abc"}})
}

// A run without a repository, such as a turn of the orchestrator, loads plugins too.
func TestRunWithoutARepositoryListsThePlugins(t *testing.T) {
	t.Parallel()
	g, _, calls := pluginRig(t, `[{"id":"`+skillsID+`","version":"abc","enabled":true}]`, true)
	_, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) {
		s.TaskID, s.TaskNumber, s.Branch, s.RepositoryURL, s.DefaultBranch = uuid.Nil, 0, "", "", ""
		s.InitiativeID, s.StepKey = uuid.New(), "converse"
	})
	if fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("unexpected finished frame %+v", fin)
	}
	if *calls != 1 {
		t.Fatalf("plugin list ran %d times", *calls)
	}
	wantContext(t, fin, len(g.expectedBrief()), []wire.RunPlugin{{ID: skillsID, Version: "abc"}})
}

// wantContext checks the size of the brief and the plugins of a finished frame.
func wantContext(t *testing.T, fin wire.Finished, briefBytes int, plugins []wire.RunPlugin) {
	t.Helper()
	c := fin.Context
	if c == nil || c.BriefBytes == nil {
		t.Fatalf("the frame has no context: %+v", fin)
	}
	if *c.BriefBytes != int64(briefBytes) {
		t.Errorf("brief_bytes %d, want %d", *c.BriefBytes, briefBytes)
	}
	// A nil list is unknown, an empty one is none: cmp tells them apart.
	if diff := cmp.Diff(plugins, c.Plugins); diff != "" {
		t.Errorf("plugins (-want +got):\n%s", diff)
	}
}

func TestRunContextPlugins(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, list string
		want       []wire.RunPlugin
	}{
		{"none", `[]`, []wire.RunPlugin{}},
		{"listing fails", "", nil},
		{"outside the limits", `[{"id":"` + strings.Repeat("p", 201) + `","enabled":true},{"id":"ok@market","version":"","enabled":true}]`, []wire.RunPlugin{{ID: "ok@market"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g, _, _ := pluginRig(t, tt.list, true)
			_, fin := runOne(t, g, "mode=ok\n")
			if fin.Error != nil {
				t.Fatalf("the run failed: %s", *fin.Error)
			}
			wantContext(t, fin, len(g.expectedBrief()), tt.want)
		})
	}
}

func TestBriefSizeCountsTheSectionSkills(t *testing.T) {
	t.Parallel()
	g, _, _ := pluginRig(t, `[{"id":"`+skillsID+`","version":"abc","enabled":true}]`, false)
	enablePlugin(t, g)
	start, fin := runOne(t, g, "mode=ok\n")
	brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
	if err != nil || len(brief) <= len(g.expectedBrief()) {
		t.Fatalf("brief %q %v", brief, err)
	}
	wantContext(t, fin, len(brief), []wire.RunPlugin{{ID: skillsID, Version: "abc"}})
}

func TestMissingRequiredPluginReportsEmptyInventory(t *testing.T) {
	t.Parallel()
	g, _, _ := pluginRig(t, `[]`, true)
	enablePlugin(t, g)
	_, fin := runOne(t, g, "mode=ok\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, skillsID) {
		t.Fatalf("frame %+v", fin)
	}
	wantContext(t, fin, len(g.expectedBrief()+"\n# Skills\n\nMissing plugins: skills@market.\n"), []wire.RunPlugin{})
}

func TestMissingRequiredPluginStillSaysWhatWasLoaded(t *testing.T) {
	t.Parallel()
	g, _, _ := pluginRig(t, `[{"id":"skills@market","version":"abc","enabled":true}]`, true)
	commitSettings(t, g, `{"enabledPlugins":{"skills@market":true,"other@market":true,"off@market":false}}`)
	start, fin := runOne(t, g, "mode=ok\n")
	if fin.Error == nil || !strings.Contains(*fin.Error, "other@market") {
		t.Fatalf("frame %+v", fin)
	}
	brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
	if err != nil || !strings.Contains(string(brief), "skills@market@abc") ||
		!strings.Contains(string(brief), "Missing plugins: other@market.") || strings.Contains(string(brief), "off@market") {
		t.Fatalf("brief %q %v", brief, err)
	}
	wantContext(t, fin, len(brief), []wire.RunPlugin{{ID: skillsID, Version: "abc"}})
}

func TestCodexMissingRequiredPluginKeepsInventory(t *testing.T) {
	t.Parallel()
	g := newRig(t, func(o *runner.Options) {
		o.Adapters = []agent.Adapter{agent.Codex{Binary: o.Adapters[0].Program()}}
		o.RequireEnabledPlugins = true
		o.PluginExec = func(string) checks.Exec {
			return func(_ context.Context, _ string, args ...string) (checks.Output, error) {
				if !strings.HasPrefix(strings.Join(args, " "), "plugin list --json -c features.omit_skill_descriptions=false") || !strings.HasSuffix(strings.Join(args, " "), " --disable remote_plugin") {
					return checks.Output{}, errors.New("unexpected inventory command")
				}
				return checks.Output{Stdout: `{"installed":[{"pluginId":"skills@market","version":"abc","installed":true,"enabled":true},{"pluginId":"other@market","installed":true,"enabled":false}]}`}, nil
			}
		}
	})
	commitSettings(t, g, `{"enabledPlugins":{"skills@market":true,"other@market":true}}`)
	start, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.AgentType = gen.Codex })
	if fin.Error == nil || !strings.Contains(*fin.Error, "other@market") {
		t.Fatalf("frame %+v", fin)
	}
	brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
	if err != nil || !strings.Contains(string(brief), "skills@market@abc") || !strings.Contains(string(brief), "Missing plugins: other@market.") {
		t.Fatalf("brief %q %v", brief, err)
	}
	if reading := fin.Context.Reading; reading == nil || len(reading.Available) != 2 || len(reading.Missing) != 1 || reading.Missing[0] != "other@market" || reading.Commands != nil || reading.Offered != nil {
		t.Errorf("preflight reading %+v", reading)
	}
	wantContext(t, fin, len(brief), []wire.RunPlugin{{ID: skillsID, Version: "abc"}})
}

func TestClaudeBrokenPayloadKeepsOtherPlugins(t *testing.T) {
	t.Parallel()
	for _, strict := range []bool{false, true} {
		t.Run(map[bool]string{true: "strict", false: "warning"}[strict], func(t *testing.T) {
			t.Parallel()
			broken := t.TempDir()
			if err := os.Mkdir(filepath.Join(broken, ".claude-plugin"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(broken, ".claude-plugin", "plugin.json"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal([]map[string]any{
				{"id": "broken@m", "enabled": true, "installPath": broken},
				{"id": "gone@m", "enabled": true, "installPath": filepath.Join(t.TempDir(), "gone")},
				{"id": skillsID, "version": "abc", "enabled": true, "installPath": t.TempDir()},
			})
			if err != nil {
				t.Fatal(err)
			}
			g, logs, _ := pluginRig(t, string(data), strict)
			commitSettings(t, g, `{"enabledPlugins":{"skills@market":true,"broken@m":true,"gone@m":true}}`)
			start, fin := runOne(t, g, "mode=ok\n")
			if strict && (fin.Error == nil || !strings.Contains(*fin.Error, "broken@m")) || !strict && (fin.Error != nil || fin.ExitCode == nil || *fin.ExitCode != 0) {
				t.Fatalf("frame %+v", fin)
			}
			brief, err := os.ReadFile(filepath.Join(mustRunDir(t, g, start), "brief.md"))
			if err != nil || !strings.Contains(string(brief), "Missing plugins: broken@m, gone@m.") || !strings.Contains(logs.String(), "enabled plugin is not loaded") {
				t.Fatalf("brief %q: %v", brief, err)
			}
			wantContext(t, fin, len(brief), []wire.RunPlugin{{ID: skillsID, Version: "abc"}})
		})
	}
}
