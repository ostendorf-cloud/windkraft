// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"os"
	"path/filepath"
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
	o := observations{readonly: t.TempDir()}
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
			o := observations{readonly: root}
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
