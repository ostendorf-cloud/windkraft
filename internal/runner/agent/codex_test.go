// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestCodexHasNoTelemetry(t *testing.T) {
	t.Parallel()
	c := agent.Codex{}
	if got := c.TelemetryEnv("http://127.0.0.1:4318/x"); got != nil {
		t.Errorf("TelemetryEnv = %v, want nil", got)
	}
	if c.Type() != "codex" {
		t.Errorf("Type = %s", c.Type())
	}
}
