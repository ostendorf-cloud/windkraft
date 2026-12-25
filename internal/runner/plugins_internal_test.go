// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// A program without plugins has unknown ones, which is not the same as none.
func TestPluginsOfOtherProgramsAreUnknown(t *testing.T) {
	t.Parallel()
	for _, adapter := range []agent.Adapter{agent.Codex{}, agent.Antigravity{}, agent.OpenCode{}} {
		t.Run(string(adapter.Type()), func(t *testing.T) {
			t.Parallel()
			loaded, err := (&Runner{}).checkPlugins(t.Context(), &run{}, adapter, workspace.Prepared{}, nil)
			if err != nil || loaded != nil {
				t.Errorf("plugins = %v, %v, want unknown", loaded, err)
			}
		})
	}
}
