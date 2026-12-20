// SPDX-License-Identifier: Elastic-2.0

package plugins_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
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
	 {"id":"off@m","version":"1","enabled":false,"installPath":` + string(path) + `},
	 {"id":"on@m","version":"abc","enabled":true,"installPath":` + string(path) + `}]`
	got, err := plugins.Loaded(context.Background(), fake(checks.Output{Stdout: list}, nil), "claude")
	want := []plugins.Plugin{{ID: "on@m", Version: "abc", Skills: []string{"api", "go"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err = plugins.Loaded(context.Background(), fake(checks.Output{}, errors.New("boom")), "claude"); err == nil {
		t.Fatal("exec error must be an error")
	}
	if _, err = plugins.Loaded(context.Background(), fake(checks.Output{ExitCode: 1, Stderr: "bad\nmore"}, nil), "claude"); err == nil {
		t.Fatal("exit code must be an error")
	}
	if _, err = plugins.Loaded(context.Background(), fake(checks.Output{Stdout: "x"}, nil), "claude"); err == nil {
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
	want := "Plugins loaded in this session: a@m, b@m. Their skills hold the conventions of the repository."
	if got := plugins.Line([]plugins.Plugin{{ID: "a@m"}, {ID: "b@m"}}); got != want {
		t.Fatalf("got %q", got)
	}
}
