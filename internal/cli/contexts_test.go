// SPDX-License-Identifier: Elastic-2.0

package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func lookupIn(env map[string]string) cli.Lookup {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConfigDir(t *testing.T) {
	t.Parallel()
	home, xdg, appData := t.TempDir(), t.TempDir(), t.TempDir()
	for _, c := range []struct {
		name, goos string
		env        map[string]string
		want       string
	}{
		{"XDG_CONFIG_HOME", "linux", map[string]string{"XDG_CONFIG_HOME": xdg, "HOME": home}, filepath.Join(xdg, "windkraft")},
		{"HOME", "linux", map[string]string{"HOME": home}, filepath.Join(home, ".config", "windkraft")},
		{"a relative XDG_CONFIG_HOME is ignored", "linux", map[string]string{"XDG_CONFIG_HOME": "rel", "HOME": home}, filepath.Join(home, ".config", "windkraft")},
		{"macOS uses .config too", "darwin", map[string]string{"HOME": home}, filepath.Join(home, ".config", "windkraft")},
		{"Windows", "windows", map[string]string{"HOME": home, "AppData": appData}, filepath.Join(appData, "windkraft")},
		{"XDG_CONFIG_HOME on Windows", "windows", map[string]string{"XDG_CONFIG_HOME": xdg, "AppData": appData}, filepath.Join(xdg, "windkraft")},
		{"nothing set", "linux", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := cli.ConfigDir(lookupIn(c.env), c.goos)
			if got != c.want || (err != nil) != (c.want == "") {
				t.Errorf("ConfigDir = %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

func TestSaveAndLoad(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "windkraft")
	empty, err := cli.LoadFile(dir)
	if err != nil || empty.Current != "" || len(empty.Contexts) != 0 {
		t.Fatalf("LoadFile without a file = %+v, %v", empty, err)
	}
	want := cli.File{Current: "prod", Contexts: map[string]cli.Context{"prod": {Server: "https://api.example.com", TokenFile: "tokens/prod"}}}
	if err := want.Save(dir); err != nil {
		t.Fatal(err)
	}
	path, err := cli.WriteToken(dir, "prod", "wkp_example")
	if err != nil {
		t.Fatal(err)
	}
	got, err := cli.LoadFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("LoadFile (-want +got):\n%s", diff)
	}
	if runtime.GOOS == "windows" {
		return
	}
	for p, mode := range map[string]os.FileMode{dir: 0o700, filepath.Dir(path): 0o700, path: 0o600, cli.ConfigPath(dir): 0o600} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Errorf("%s has mode %04o, want %04o", p, info.Mode().Perm(), mode)
		}
	}
}

func TestLoadFile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, content, want string }{
		{"empty", "", ""},
		{"a server with a slash", "contexts:\n  a:\n    server: https://api.example.com/\n", ""},
		{"a token", "contexts:\n  a:\n    server: https://api.example.com\n    token: wkp_secretsecretsecret\n", "never a token"},
		{"a token in the wrong place", "contexts: wkp_secretsecretsecret\n", "never a token"},
		{"clear text", "contexts:\n  a:\n    server: http://api.example.com\n", "https"},
		{"a bad name", "contexts:\n  ../x:\n    server: https://api.example.com\n", "not valid"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeFile(t, cli.ConfigPath(dir), c.content)
			f, err := cli.LoadFile(dir)
			switch {
			case c.want == "" && err != nil:
				t.Fatal(err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("LoadFile = %v, want %q", err, c.want)
			case err != nil && strings.Contains(err.Error(), "wkp_sec"):
				t.Fatalf("the error shows the token: %v", err)
			}
			if s := f.Contexts["a"].Server; strings.HasSuffix(s, "/") {
				t.Errorf("server = %q keeps its slash", s)
			}
		})
	}
}

func TestValidName(t *testing.T) {
	t.Parallel()
	for name, valid := range map[string]bool{
		"prod": true, "a": true, "Home.server_2-b": true, strings.Repeat("a", 63): true,
		"": false, ".": false, "..": false, "../x": false, "a/b": false, `a\b`: false, "-a": false, "a b": false, strings.Repeat("a", 64): false,
	} {
		if err := cli.ValidName(name); (err == nil) != valid {
			t.Errorf("ValidName(%q) = %v, want valid %v", name, err, valid)
		}
	}
}

func TestTokenPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := cli.File{Contexts: map[string]cli.Context{"own": {}, "relative": {TokenFile: "other"}, "absolute": {TokenFile: filepath.Join(dir, "abs")}}}
	check := func(name, want string) {
		t.Helper()
		if got := f.TokenPath(dir, name); got != want {
			t.Errorf("TokenPath(%s) = %q, want %q", name, got, want)
		}
	}
	check("own", "")
	writeFile(t, filepath.Join(dir, "token"), "legacy")
	check("own", filepath.Join(dir, "token"))
	writeFile(t, filepath.Join(dir, "tokens", "own"), "own")
	check("own", filepath.Join(dir, "tokens", "own"))
	check("relative", filepath.Join(dir, "other"))
	check("absolute", filepath.Join(dir, "abs"))
}
