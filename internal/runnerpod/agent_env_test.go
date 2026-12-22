// SPDX-License-Identifier: Elastic-2.0

package runnerpod_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// A runner hands an agent only the variables on its list. Every variable the
// image and the chart give the runner of a pod is on the list of Claude Code,
// except the settings of the runner itself.
func TestEveryVariableOfThePodReachesTheAgent(t *testing.T) {
	sources := map[string]*regexp.Regexp{
		"../../charts/windkraft-runner/templates/deployment.yaml": regexp.MustCompile(`(?m)^\s*- name: ([A-Z][A-Z0-9_]*)\s*$`),
		"../../build/runner/Containerfile":                        regexp.MustCompile(`(?m)^(?:ENV)?\s+([A-Z][A-Z0-9_]*)=`),
	}
	for path, pattern := range sources {
		data, err := os.ReadFile(path) //nolint:gosec // files of this repository
		if err != nil {
			t.Fatal(err)
		}
		found := pattern.FindAllStringSubmatch(string(data), -1)
		if len(found) < 4 {
			t.Fatalf("read only %d variables from %s", len(found), path)
		}
		for _, m := range found {
			if name := m[1]; !strings.HasPrefix(name, "WINDKRAFT_") && !runner.AgentGets(agent.Claude{}, name) {
				t.Errorf("%s of %s does not reach the agent: add it to the list of the runner", name, path)
			}
		}
	}
}
