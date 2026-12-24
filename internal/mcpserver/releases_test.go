// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"net/http"
	"strings"
	"testing"
)

func TestReleaseTools(t *testing.T) {
	f := &fakeAPI{}
	cs := connect(t, f)

	res := callTool(t, cs, "task_set_target_release", map[string]any{"refs": []string{"42"}, "release": "v0.9.0"})
	// The fake API answers every task path with a task, which holds no items.
	if res.IsError {
		t.Fatalf("set target: %s", text(res))
	}
	got := f.last()
	if got.method != http.MethodPost || got.path != "/v1/tasks/target-release" || !strings.Contains(got.body, `"target_release":"0.9.0"`) {
		t.Errorf("call = %+v", got)
	}
	if res := callTool(t, cs, "task_set_target_release", map[string]any{"refs": []string{"42"}, "clear": true}); res.IsError {
		t.Fatalf("clear: %s", text(res))
	}
	if got := f.last(); !strings.Contains(got.body, `"target_release":null`) {
		t.Errorf("body = %s", got.body)
	}
	for name, args := range map[string]map[string]any{
		"neither":   {"refs": []string{"42"}},
		"both":      {"refs": []string{"42"}, "release": "next", "clear": true},
		"no tasks":  {"refs": []string{}, "release": "next"},
		"bad value": {"refs": []string{"42"}, "release": "soon"},
	} {
		if res := callTool(t, cs, "task_set_target_release", args); !res.IsError {
			t.Errorf("%s: no error", name)
		}
	}
	if res := callTool(t, cs, "release_publish", map[string]any{"project": "shop", "version": "next"}); !res.IsError {
		t.Error("publish accepted next")
	}

	res = callTool(t, cs, "release_check", map[string]any{"project": "shop", "version": "v0.9.0"})
	if got := f.last(); res.IsError || got.method != http.MethodPost || !strings.HasSuffix(got.path, "/releases/0.9.0/check") {
		t.Errorf("check: %+v: %s", got, text(res))
	}
	if res := callTool(t, cs, "release_check", map[string]any{"project": "shop", "version": "next"}); !res.IsError {
		t.Error("check accepted next")
	}

	for version, want := range map[string]string{
		"0.9.0": `"state":"pending"`, "1.0.0": `"state":"none"`, "2.0.0": `"reason":"no_permission"`, "3.0.0": `"title":"moved"`,
	} {
		res := callTool(t, cs, "release_show", map[string]any{"project": "shop", "release": version})
		if res.IsError || !strings.Contains(strings.ReplaceAll(text(res), `": `, `":`), want) {
			t.Errorf("%s lacks %s: %s", version, want, text(res))
		}
	}

	res = callTool(t, cs, "releases_list", map[string]any{})
	if res.IsError || f.last().path != "/v1/releases" || !strings.Contains(text(res), `"project_name"`) {
		t.Errorf("releases of all projects: %+v: %s", f.last(), text(res))
	}
	res = callTool(t, cs, "releases_list", map[string]any{"project": "shop"})
	if got := f.last().path; res.IsError || !strings.HasPrefix(got, "/v1/projects/") || !strings.HasSuffix(got, "/releases") {
		t.Errorf("releases of one project: %s: %s", got, text(res))
	}

	res = callTool(t, cs, "release_show", map[string]any{"project": "shop", "release": "0.9.0"})
	if res.IsError || !strings.Contains(text(res), `"moved_out"`) || !strings.Contains(text(res), `"too large"`) {
		t.Errorf("release_show: %s", text(res))
	}

	list, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		switch tool.Name {
		case "releases_list", "release_show":
			if !tool.Annotations.ReadOnlyHint {
				t.Errorf("%s is not read only", tool.Name)
			}
		case "release_publish":
			if tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
				t.Errorf("%s is not destructive", tool.Name)
			}
		}
	}
}
