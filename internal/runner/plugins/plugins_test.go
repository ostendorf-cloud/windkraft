// SPDX-License-Identifier: Elastic-2.0

package plugins_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
)

func writeSettings(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestEnabled(t *testing.T) {
	t.Parallel()
	got, err := plugins.Enabled(writeSettings(t, `{"enabledPlugins":{"b@m":true,"a@m":true,"c@m":false}}`))
	if err != nil || !reflect.DeepEqual(got, []string{"a@m", "b@m"}) {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, err = plugins.Enabled(writeSettings(t, `{"other":1}`)); err != nil || len(got) != 0 {
		t.Fatalf("missing key: got %v, %v", got, err)
	}
	if got, err = plugins.Enabled(t.TempDir()); err != nil || len(got) != 0 {
		t.Fatalf("missing file: got %v, %v", got, err)
	}
	if _, err = plugins.Enabled(writeSettings(t, `{nope`)); err == nil {
		t.Fatal("invalid JSON must be an error")
	}
}

func fake(out checks.Output, err error) checks.Exec {
	return func(_ context.Context, name string, args ...string) (checks.Output, error) {
		if name != "claude" || strings.Join(args, " ") != "plugin list --json" {
			return checks.Output{}, errors.New("unexpected call")
		}
		return out, err
	}
}

func TestLoaded(t *testing.T) {
	t.Parallel()
	install := t.TempDir()
	for _, s := range []string{"go", "api"} {
		if err := os.MkdirAll(filepath.Join(install, "skills", s), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(install, "skills", "README.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// json.Marshal escapes the backslashes of a Windows path.
	path, err := json.Marshal(install)
	if err != nil {
		t.Fatal(err)
	}
	list := `[
	 {"id":"cc-plugin-easel@builtin","version":"unknown","enabled":true},
	 {"id":"broken@m","version":"1","enabled":true,"installPath":` + string(path) + `,"errors":["Marketplace m failed to load: cache-miss"]},
	 {"id":"off@m","version":"1","enabled":false,"installPath":` + string(path) + `},
	 {"id":"on@m","version":"abc","enabled":true,"installPath":` + string(path) + `,"errors":[]}]`
	installed, err := plugins.InstalledIn(t.Context(), fake(checks.Output{Stdout: list}, nil), "claude", "claude", "", plugins.ClaudeTree{})
	if err != nil || len(installed) != 2 || installed[1].ID != "off@m" || !installed[1].Disabled || len(installed[1].Skills) != 2 {
		t.Fatalf("installed %+v %v", installed, err)
	}
	got, err := plugins.Loaded(context.Background(), fake(checks.Output{Stdout: list}, nil), "claude", "")
	want := []plugins.Plugin{{ID: "on@m", Version: "abc", Skills: []string{"api", "go"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err = plugins.Loaded(context.Background(), fake(checks.Output{}, errors.New("boom")), "claude", ""); err == nil {
		t.Fatal("exec error must be an error")
	}
	if _, err = plugins.Loaded(context.Background(), fake(checks.Output{ExitCode: 1, Stderr: "bad\nmore"}, nil), "claude", ""); err == nil {
		t.Fatal("exit code must be an error")
	}
	if _, err = plugins.Loaded(context.Background(), fake(checks.Output{Stdout: "x"}, nil), "claude", ""); err == nil {
		t.Fatal("bad JSON must be an error")
	}
}

func TestMissingAndEnabling(t *testing.T) {
	t.Parallel()
	loaded := []plugins.Plugin{{ID: "a@m"}, {ID: "z@m"}}
	if got := plugins.Missing([]string{"a@m", "b@m"}, loaded); !reflect.DeepEqual(got, []string{"b@m"}) {
		t.Fatalf("got %v", got)
	}
	if got := plugins.Enabling([]string{"a@m"}, loaded); len(got) != 1 || got[0].ID != "a@m" {
		t.Fatalf("got %v", got)
	}
}

func TestLine(t *testing.T) {
	t.Parallel()
	if got := plugins.Line(nil); got != "" {
		t.Fatalf("got %q", got)
	}
	want := "Plugins loaded in this session: a@m@1.2, b@m. Their skills hold the conventions of the repository."
	if got := plugins.Line([]plugins.Plugin{{ID: "a@m", Version: "1.2"}, {ID: "b@m"}}); got != want {
		t.Fatalf("got %q", got)
	}
}

// install is one entry of the plugin list: an install at version, for the
// folder project or, when project is empty, for the whole host. Its one skill
// is named after the version.
type install struct{ version, project string }

func listOf(t *testing.T, installs []install) string {
	t.Helper()
	entries := make([]map[string]any, len(installs))
	for i, in := range installs {
		path := t.TempDir()
		if err := os.MkdirAll(filepath.Join(path, "skills", "of-"+in.version), 0o750); err != nil {
			t.Fatal(err)
		}
		entries[i] = map[string]any{"id": "a@m", "version": in.version, "enabled": true, "installPath": path}
		if in.project != "" {
			entries[i]["projectPath"] = in.project
		}
	}
	list, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return string(list)
}

func TestLoadedPicksTheInstallOfTheSession(t *testing.T) {
	t.Parallel()
	here, other := t.TempDir(), t.TempDir()
	tests := []struct {
		name     string
		dir      string
		installs []install
		// want is the loaded version, empty when nothing is loaded.
		want string
	}{
		{"user install listed first", here, []install{{"user", ""}, {"project", here}}, "user"},
		{"install of this folder listed first", here, []install{{"project", here}, {"user", ""}}, "project"},
		{"install of another folder listed first", here, []install{{"other", other}, {"user", ""}}, "user"},
		{"only an install of another folder", here, []install{{"other", other}}, ""},
		{"no folder", "", []install{{"project", here}, {"user", ""}}, "user"},
		{"no folder and no install for the host", "", []install{{"project", here}}, ""},
		{"a folder that is gone", filepath.Join(here, "gone"), []install{{"project", filepath.Join(here, "gone") + string(filepath.Separator)}}, "project"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := plugins.Loaded(context.Background(), fake(checks.Output{Stdout: listOf(t, tt.installs)}, nil), "claude", tt.dir)
			if err != nil {
				t.Fatal(err)
			}
			var want []plugins.Plugin
			var missing []string
			if tt.want == "" {
				missing = []string{"a@m"}
			} else {
				want = []plugins.Plugin{{ID: "a@m", Version: tt.want, Skills: []string{"of-" + tt.want}}}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
			if gotMissing := plugins.Missing([]string{"a@m"}, got); !reflect.DeepEqual(gotMissing, missing) {
				t.Errorf("missing %v, want %v", gotMissing, missing)
			}
		})
	}
}

func TestLoadedResolvesSymlinks(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(folder, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("Windows needs a privilege to make a symlink: %v", err)
		}
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, dir, project string }{
		{"the session is in the link", link, folder},
		{"the install names the link", folder, link},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			list := listOf(t, []install{{"project", tt.project}})
			got, err := plugins.Loaded(context.Background(), fake(checks.Output{Stdout: list}, nil), "claude", tt.dir)
			if err != nil || len(got) != 1 {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

// An entry without an installPath takes it from installed_plugins.json, from
// the install the session loads.
func TestLoadedReadsTheInstallPathOfTheSession(t *testing.T) {
	home, here := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	paths := map[string]string{}
	for _, name := range []string{"other", "host"} {
		paths[name] = t.TempDir()
		if err := os.MkdirAll(filepath.Join(paths[name], "skills", name), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	file, err := json.Marshal(map[string]any{"version": 2, "plugins": map[string]any{"a@m": []map[string]string{
		{"installPath": paths["other"], "projectPath": t.TempDir()},
		{"installPath": paths["host"]},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".claude", "plugins")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "installed_plugins.json"), file, 0o600); err != nil {
		t.Fatal(err)
	}
	list := `[{"id":"a@m","version":"1","enabled":true}]`
	got, err := plugins.Loaded(context.Background(), fake(checks.Output{Stdout: list}, nil), "claude", here)
	want := []plugins.Plugin{{ID: "a@m", Version: "1", Skills: []string{"host"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestNativeInventory(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ program, data, id string }{
		{"codex", `{"installed":[{"pluginId":"a@m","enabled":true,"installed":true,"version":"local"},{"pluginId":"b@m","installed":true,"enabled":false}]}`, "a@m"},
		{"antigravity", `[{"name":"a","enabled":true,"version":"local","source":"claude-code"},{"name":"b","enabled":false}]`, "a"},
	} {
		t.Run(tc.program, func(t *testing.T) {
			t.Parallel()
			got, err := plugins.Parse(tc.program, tc.data, "")
			if err != nil || len(got) != 1 || got[0].ID != tc.id || got[0].Version != "local" || !got[0].Matches("a@m") {
				t.Fatalf("%v %v", got, err)
			}
			if _, err := plugins.Parse(tc.program, "null", ""); err == nil {
				t.Fatal("accepted null inventory")
			}
		})
	}
}

func TestInventoryDistinguishesNoneFromUnknown(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ program, empty, incomplete string }{
		{"codex", `{"installed":[]}`, `{"installed":[{"pluginId":"one@market"}]}`},
		{"antigravity", "[]", `[{"name":"one"}]`},
	} {
		t.Run(tc.program, func(t *testing.T) {
			t.Parallel()
			if got, err := plugins.Parse(tc.program, tc.empty, ""); err != nil || len(got) != 0 {
				t.Fatalf("empty list %v, %v", got, err)
			}
			if _, err := plugins.Parse(tc.program, tc.incomplete, ""); err == nil || !strings.Contains(err.Error(), "incomplete") {
				t.Fatalf("incomplete list: %v", err)
			}
		})
	}
}
