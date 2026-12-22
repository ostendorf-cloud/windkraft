// SPDX-License-Identifier: Elastic-2.0

package setup_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// A runner hands an agent only the variables on its list. Every variable the
// setup gives the service is on the list of Claude Code, or named here as left
// out on purpose.
func TestEveryVariableOfTheServiceReachesTheAgentOrIsLeftOutOnPurpose(t *testing.T) {
	leftOut := map[string]string{ //nolint:gosec // names of variables and why, no value
		"GITHUB_TOKEN": "a login: mise install of the runner uses it, an agent does not get it",
	}
	r := newRig(t, "0.7.1")
	body := baseBody()
	// The example of the form for the environment of mise.
	body.MiseEnv = ptr("GITHUB_TOKEN=" + "placeholder")
	if steps, ok := r.run(body); !ok {
		t.Fatalf("setup failed: %+v", failedStep(steps))
	}
	unit := r.fake.Content("/etc/systemd/system/windkraft-runner.service")
	var names []string
	add := func(line string) {
		if name, _, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
			names = append(names, name)
		}
	}
	for line := range strings.Lines(unit) {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "Environment="); ok {
			add(v)
		}
		if path, ok := strings.CutPrefix(line, "EnvironmentFile="); ok {
			for l := range strings.Lines(r.fake.Content(path)) {
				add(strings.TrimSpace(l))
			}
		}
	}
	// PATH and the trusted paths of mise from the unit, one line of each env file.
	if len(names) < 4 {
		t.Fatalf("read only %v from the unit and its env files", names)
	}
	for _, name := range names {
		if _, ok := leftOut[name]; !ok && !runner.AgentGets(agent.Claude{}, name) {
			t.Errorf("%s does not reach the agent: add it to the list of the runner, or name it here as left out", name)
		}
	}
}
