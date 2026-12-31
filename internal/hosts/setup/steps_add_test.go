// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestAddPreservesRunnerSettings(t *testing.T) {
	t.Parallel()
	base := "server: https://example.com\ntoken_file: " + tokenPath + "\nwork_dir: /work\nclaude_binary: \"\"\nantigravity_binary: /custom/agy\nextra: keep\n"
	data, err := addedConfig(base, "codex", "codex")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if yaml.Unmarshal(data, &got) != nil || len(got) != 7 || got["codex_binary"] != "codex" || got["claude_binary"] != "" || got["antigravity_binary"] != "/custom/agy" || got["extra"] != "keep" {
		t.Fatalf("config = %s", data)
	}
	for _, raw := range []string{"", "[", base + "codex_binary: [1]"} {
		if _, err := addedConfig(raw, "codex", "codex"); err == nil {
			t.Error("accepted a broken configuration")
		}
	}
	if again, err := addedConfig(string(data), "codex", "codex"); err != nil || again != nil {
		t.Error("retry changed the configuration")
	}
}
