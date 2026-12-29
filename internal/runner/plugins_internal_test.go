// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// A program without plugins has unknown ones, which is not the same as none.
func TestPluginsOfOtherProgramsAreUnknown(t *testing.T) {
	t.Parallel()
	for _, adapter := range []agent.Adapter{agent.OpenCode{}} {
		t.Run(string(adapter.Type()), func(t *testing.T) {
			t.Parallel()
			loaded, err := (&Runner{}).checkPlugins(t.Context(), &run{}, adapter, workspace.Prepared{}, nil, nil)
			if err != nil || loaded != nil {
				t.Errorf("plugins = %v, %v, want unknown", loaded, err)
			}
		})
	}
}

func TestCommandReplayAndRepeatedReads(t *testing.T) {
	t.Parallel()
	o := observations{readonly: t.TempDir(), files: map[string]string{"go": filepath.Join("copy", "skills", "language", "go", "SKILL.md")}}
	path := filepath.Join(o.readonly, "copy", "skills", "language", "go", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("skill"), 0o600); err != nil {
		t.Fatal(err)
	}
	n := int64(100)
	for _, id := range []string{"a", "a", "b"} {
		o.take(agent.Event{CommandStarted: &agent.OpenCommand{ID: id, Line: "cat " + path}})
		o.take(agent.Event{CommandEnded: id, CommandBytes: &n, CommandSucceeded: true, CommandTruncated: true})
	}
	m := runMeta{Reading: &wire.Reading{Offered: []string{"go"}}}
	o.save(&m)
	c := m.Reading.Commands["skills"]
	if c.Count != 2 || c.Measured != 2 || c.Bytes != 200 || c.Largest != 100 || !c.Partial || len(m.Reading.Read) != 1 || m.Reading.Read[0] != "go" {
		t.Errorf("reading %+v", m.Reading)
	}
}

func TestSkillInventoryCoverage(t *testing.T) {
	t.Parallel()
	installed := []plugins.Plugin{{ID: "off@m", Disabled: true, Skills: []string{"go"}}, {ID: "on@m", Skills: []string{"api"}}}
	r := wire.Reading{Expected: []string{"off@m", "on@m"}}
	loaded := recordInventory(&r, installed)
	if len(loaded) != 1 || len(r.AvailableSkills) != 2 || len(r.ExpectedSkills) != 2 || len(r.MissingSkills) != 1 || r.MissingSkills[0] != "go" || !r.Valid(nil) {
		t.Fatalf("disabled %+v", r)
	}
	r = wire.Reading{Expected: r.Expected}
	recordInventory(&r, append(installed, plugins.Plugin{ID: "unknown@m"}))
	if !r.OfferedPartial || len(r.Offered) != 1 || r.Offered[0] != "api" || r.MissingSkills != nil || r.Owners != nil || !r.Valid(nil) {
		t.Fatalf("partial %+v", r)
	}
}

func TestCommandEvidence(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "copy", "skills", "go", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("skill"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"namesake", "failed", "start", "completion", "empty"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := observations{readonly: root, files: map[string]string{"go": filepath.Join("copy", "skills", "go", "SKILL.md")}}
			line := "cat " + path
			if name == "namesake" {
				line = "cat /unrelated/skills/go/SKILL.md"
			}
			if name != "completion" {
				o.take(agent.Event{CommandStarted: &agent.OpenCommand{ID: "one", Line: line}})
			}
			n := int64(5)
			if name == "empty" {
				n = 0
			}
			if name != "start" {
				o.take(agent.Event{CommandEnded: "one", CommandSucceeded: name != "failed", CommandBytes: &n})
			}
			m := runMeta{Reading: &wire.Reading{Offered: []string{"go"}}}
			o.save(&m)
			if len(m.Reading.Read) > 0 || len(m.Reading.Commands) != 1 {
				t.Fatalf("reading %+v", m.Reading)
			}
			for _, c := range m.Reading.Commands {
				orphan := name == "start" || name == "completion"
				if c.Partial != orphan || (c.Measured == 0) != orphan || name == "empty" && c.Bytes != 0 {
					t.Errorf("stats %+v", c)
				}
			}
		})
	}
}

func TestSkillSource(t *testing.T) {
	t.Parallel()
	root, work := t.TempDir(), t.TempDir()
	write := func(dir, file, body string) {
		t.Helper()
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(work, ".claude/settings.json", `{"extraKnownMarketplaces":{"market":{"source":{"source":"github","repo":"example/a"}}}}`)
	write(root, "example__a/.claude-plugin/plugin.json", `{"name":"tools","skills":["./skills/language/go"]}`)
	write(root, "example__a/.claude-plugin/marketplace.json", `{"name":"market","plugins":[{"name":"tools","source":"./"}]}`)
	for _, file := range []string{"example__a/skills/language/go/SKILL.md", "example__b/skills/go/SKILL.md", "example__b/skills/language/go/SKILL.md", "example__a/skills/other/go/SKILL.md"} {
		write(root, file, "skill")
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			r := wire.Reading{}
			recordInventory(&r, []plugins.Plugin{{ID: "tools@market", Skills: []string{"go"}}})
			o := observations{readonly: root, files: plugins.SkillFiles(work, root, r.Owners)}
			n := int64(5)
			o.take(agent.Event{CommandStarted: &agent.OpenCommand{ID: "read", Line: "cat " + filepath.Join(root, file)}})
			o.take(agent.Event{CommandEnded: "read", CommandBytes: &n, CommandSucceeded: true})
			m := runMeta{Reading: &r}
			o.save(&m)
			got := m.Reading
			if file == "example__a/skills/language/go/SKILL.md" {
				if len(got.Read) != 1 || got.Read[0] != "go" || got.Owners["go"] != "tools@market" {
					t.Errorf("missing verified read %+v", got)
				}
			} else if got.Read != nil {
				t.Errorf("unknown source credited %+v", got)
			}
			data, err := json.Marshal(got)
			if err != nil || strings.Contains(string(data), "example__") || strings.Contains(string(data), "SKILL.md") {
				t.Errorf("unexpected report %s, %v", data, err)
			}
		})
	}
}
