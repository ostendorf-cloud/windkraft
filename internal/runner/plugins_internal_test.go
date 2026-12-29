// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"testing"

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
	var o observations
	n := int64(100)
	for _, id := range []string{"a", "a", "b"} {
		o.take(agent.Event{CommandStarted: &agent.OpenCommand{ID: id, Line: "cat /private/skills/go/SKILL.md"}})
		o.take(agent.Event{CommandEnded: id, CommandBytes: &n, CommandTruncated: true})
	}
	m := runMeta{Reading: &wire.Reading{Offered: []string{"go"}}}
	o.save(&m)
	c := m.Reading.Commands["skills"]
	if c.Count != 2 || c.Measured != 2 || c.Bytes != 200 || c.Largest != 100 || !c.Partial || len(m.Reading.Read) != 1 || m.Reading.Read[0] != "go" {
		t.Errorf("reading %+v", m.Reading)
	}
}
