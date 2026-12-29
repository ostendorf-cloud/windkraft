// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// configHome is an environment with a config directory of its own and nothing else.
func configHome(t *testing.T) (env map[string]string, dir string) {
	t.Helper()
	home := t.TempDir()
	return map[string]string{"XDG_CONFIG_HOME": home}, filepath.Join(home, "windkraft")
}

// with is env with more entries.
func with(env map[string]string, pairs ...string) map[string]string {
	out := map[string]string{}
	for k, v := range env {
		out[k] = v
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i]] = pairs[i+1]
	}
	return out
}

// runContext runs a command and checks that no output holds the token.
func runContext(t *testing.T, env map[string]string, stdin string, args ...string) result {
	t.Helper()
	got := run(t, env, stdin, args...)
	if strings.Contains(got.out+got.errOut, secret) {
		t.Fatalf("%v shows the token: stdout %q, stderr %q", args, got.out, got.errOut)
	}
	return got
}

func mustRun(t *testing.T, env map[string]string, stdin string, args ...string) string {
	t.Helper()
	got := runContext(t, env, stdin, args...)
	if got.code != 0 {
		t.Fatalf("%v: exit %d, stderr %q", args, got.code, got.errOut)
	}
	return got.out
}

func create(t *testing.T, env map[string]string, name string, srv *httptest.Server) {
	t.Helper()
	mustRun(t, env, secret+"\n", "context", "create", name, "--server", srv.URL)
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // A file of the test.
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func put(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func TestContexts(t *testing.T) {
	t.Parallel()
	_, srv := newFake(t)
	// Nothing listens there: a command that picks it fails.
	const dead = "http://127.0.0.1:1"
	env, dir := configHome(t)
	create(t, env, "prod", srv)
	mustRun(t, env, "wkp_wrong", "context", "create", "other", "--server", dead)
	good := tokenFile(t, secret, 0o600)
	bad := tokenFile(t, "wkp_wrong", 0o600)

	for _, c := range []struct {
		name string
		env  map[string]string
		args []string
		code int
		want string
	}{
		{"the current context", env, nil, 0, ""},
		{"HOME without XDG_CONFIG_HOME finds nothing", map[string]string{"XDG_CONFIG_HOME": "", "HOME": t.TempDir()}, nil, 2, "windkraft context create"},
		{"the server of the environment wins", with(env, "WINDKRAFT_SERVER", dead), nil, 1, "127.0.0.1:1"},
		{"the server flag wins", env, []string{"--server", dead}, 1, "127.0.0.1:1"},
		{"the token file flag wins", env, []string{"--token-file", bad}, 1, "401"},
		{"the token file of the environment wins", with(env, "WINDKRAFT_TOKEN_FILE", bad), nil, 1, "401"},
		{"the token variable wins", with(env, "WINDKRAFT_TOKEN", "wkp_wrong"), nil, 1, "401"},
		{"the context flag", env, []string{"--context", "other"}, 1, "127.0.0.1:1"},
		{"the context variable", with(env, "WINDKRAFT_CONTEXT", "other"), nil, 1, "127.0.0.1:1"},
		{"the context flag wins over the variable", with(env, "WINDKRAFT_CONTEXT", "other"), []string{"--context", "prod"}, 0, ""},
		{"an unknown context", env, []string{"--context", "nope"}, 2, `no context "nope"`},
		{"an unknown context with every setting", with(env, "WINDKRAFT_SERVER", srv.URL, "WINDKRAFT_TOKEN_FILE", good), []string{"--context", "nope"}, 2, `no context "nope"`},
		{"no config", with(env, "WINDKRAFT_NO_CONFIG", "1"), nil, 2, "no server configured"},
		{"no config with a named context", with(env, "WINDKRAFT_NO_CONFIG", "1"), []string{"--context", "prod"}, 2, "WINDKRAFT_NO_CONFIG"},
		{"no config with a server only", with(env, "WINDKRAFT_NO_CONFIG", "1", "WINDKRAFT_SERVER", srv.URL), nil, 2, "no token configured"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := runContext(t, c.env, "", append([]string{"projects", "list"}, c.args...)...)
			if got.code != c.code || !strings.Contains(got.errOut, c.want) {
				t.Errorf("exit %d, stderr %q, want %d with %q", got.code, got.errOut, c.code, c.want)
			}
		})
	}

	if got := read(t, filepath.Join(dir, "config.yaml")); strings.Contains(got, secret) || !strings.Contains(got, "token_file:") {
		t.Errorf("config file:\n%s", got)
	}
}

func TestContextTokenFiles(t *testing.T) {
	t.Parallel()
	_, srv := newFake(t)

	env, dir := configHome(t)
	put(t, filepath.Join(dir, "config.yaml"), "current: a\ncontexts:\n  a:\n    server: "+srv.URL+"\n", 0o600)
	if got := runContext(t, env, "", "projects", "list"); got.code != 2 || !strings.Contains(got.errOut, "no token configured") {
		t.Errorf("without a token file: exit %d, stderr %q", got.code, got.errOut)
	}
	put(t, filepath.Join(dir, "token"), secret+"\n", 0o600)
	mustRun(t, env, "", "projects", "list")

	// A broken config file is not read when the environment holds both settings.
	put(t, filepath.Join(dir, "config.yaml"), "token: x\n", 0o600)
	mustRun(t, with(env, "WINDKRAFT_SERVER", srv.URL, "WINDKRAFT_TOKEN", secret), "", "projects", "list")
	if got := runContext(t, env, "", "projects", "list"); got.code != 2 || !strings.Contains(got.errOut, "never a token") {
		t.Errorf("a broken config file: exit %d, stderr %q", got.code, got.errOut)
	}

	put(t, filepath.Join(dir, "config.yaml"), "current: gone\n", 0o600)
	if got := runContext(t, env, "", "projects", "list"); got.code != 2 || !strings.Contains(got.errOut, `no context "gone"`) {
		t.Errorf("a current context that is gone: exit %d, stderr %q", got.code, got.errOut)
	}

	if runtime.GOOS == "windows" {
		return
	}
	put(t, filepath.Join(dir, "config.yaml"), "current: a\ncontexts:\n  a:\n    server: "+srv.URL+"\n", 0o600)
	put(t, filepath.Join(dir, "token"), secret, 0o644)
	if got := runContext(t, env, "", "projects", "list"); got.code != 2 || !strings.Contains(got.errOut, "chmod 600") {
		t.Errorf("a token file others can read: exit %d, stderr %q", got.code, got.errOut)
	}
	if out := mustRun(t, env, "", "context", "show"); !strings.Contains(out, "chmod 600") {
		t.Errorf("context show: %q", out)
	}
}

func TestContextCreate(t *testing.T) {
	t.Parallel()
	env, dir := configHome(t)
	const server = "https://api.example.com"

	out := mustRun(t, env, "  "+secret+"\n", "context", "create", "prod", "--server", server+"/")
	if out != "Context prod created.\nIt is the current context.\n" {
		t.Errorf("output = %q", out)
	}
	path := filepath.Join(dir, "tokens", "prod")
	if got := read(t, path); got != secret+"\n" {
		t.Errorf("the token file holds %d bytes, want the token and a line break", len(got))
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("token file: %v, %v", info.Mode(), err)
	}
	want := "current: prod\ncontexts:\n    prod:\n        server: " + server + "\n        token_file: " + path + "\n"
	if got := read(t, filepath.Join(dir, "config.yaml")); got != want {
		t.Errorf("config file:\n%s\nwant:\n%s", got, want)
	}
	if out := mustRun(t, env, secret, "context", "create", "second", "--server", server); out != "Context second created.\n" {
		t.Errorf("second context: %q", out)
	}
	mustRun(t, env, secret, "context", "create", "prod", "--server", server, "--force")

	for _, c := range []struct {
		name  string
		env   map[string]string
		stdin string
		args  []string
		want  string
	}{
		{"an existing name", env, secret, []string{"prod", "--server", server}, "--force"},
		{"a name that differs in case", env, secret, []string{"Prod", "--server", server, "--force"}, "in case only"},
		{"clear text", env, secret, []string{"new", "--server", "http://api.example.com"}, "https"},
		{"no server", with(env, "WINDKRAFT_SERVER", server), secret, []string{"new"}, "--server is required"},
		{"a bad name", env, secret, []string{"../x", "--server", server}, "not valid"},
		{"no name", env, secret, []string{"--server", server}, "takes one name"},
		{"an empty token", env, "\n", []string{"new", "--server", server}, "empty"},
		{"a token with a space", env, "wkp_a b", []string{"new", "--server", server}, "white space"},
		{"a token file flag", env, secret, []string{"new", "--server", server, "--token-file", "x"}, "--token-file"},
		{"no config", with(env, "WINDKRAFT_NO_CONFIG", "1"), secret, []string{"new", "--server", server}, "WINDKRAFT_NO_CONFIG"},
		{"a wrong output", env, secret, []string{"new", "--server", server, "-o", "xml"}, "--output"},
	} {
		got := runContext(t, c.env, c.stdin, append([]string{"context", "create"}, c.args...)...)
		if got.code != 2 || !strings.Contains(got.errOut, c.want) {
			t.Errorf("%s: exit %d, stderr %q, want 2 with %q", c.name, got.code, got.errOut, c.want)
		}
	}
	if exists(t, filepath.Join(dir, "tokens", "new")) {
		t.Error("a refused create wrote a token file")
	}
}

func TestContextListUseShowDelete(t *testing.T) {
	t.Parallel()
	env, dir := configHome(t)
	if out := mustRun(t, env, "", "context", "list", "-o", "json"); strings.TrimSpace(out) != "[]" {
		t.Errorf("empty list = %q", out)
	}
	if got := runContext(t, env, "", "context", "show"); got.code != 2 || !strings.Contains(got.errOut, "windkraft context create") {
		t.Errorf("show without a context: exit %d, stderr %q", got.code, got.errOut)
	}
	mustRun(t, env, secret, "context", "create", "a", "--server", "https://a.example.com")
	mustRun(t, env, secret, "context", "create", "b", "--server", "https://b.example.com")

	if out := mustRun(t, env, "", "context", "list"); out != "CURRENT  NAME  SERVER\n*        a     https://a.example.com\n         b     https://b.example.com\n" {
		t.Errorf("list:\n%q", out)
	}
	mustRun(t, env, "", "context", "use", "b")
	var rows []contextRow
	if err := json.Unmarshal([]byte(mustRun(t, env, "", "context", "list", "-o", "json")), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Current || !rows[1].Current || rows[1].TokenFile != filepath.Join(dir, "tokens", "b") {
		t.Errorf("list = %+v", rows)
	}
	for _, args := range [][]string{{"context", "use", "nope"}, {"context", "show", "nope"}, {"context", "delete", "nope"}} {
		if got := runContext(t, env, "", args...); got.code != 2 || !strings.Contains(got.errOut, `no context "nope"`) {
			t.Errorf("%v: exit %d, stderr %q", args, got.code, got.errOut)
		}
	}

	for _, c := range []struct {
		env  map[string]string
		args []string
		name string
	}{
		{env, nil, "b"},
		{env, []string{"a"}, "a"},
		{env, []string{"--context", "a"}, "a"},
		{with(env, "WINDKRAFT_CONTEXT", "a"), nil, "a"},
	} {
		var shown map[string]string
		out := mustRun(t, c.env, "", append([]string{"context", "show", "-o", "json"}, c.args...)...)
		if err := json.Unmarshal([]byte(out), &shown); err != nil {
			t.Fatal(err)
		}
		if shown["name"] != c.name || shown["token_check"] != "ok" || shown["token_file"] != filepath.Join(dir, "tokens", c.name) {
			t.Errorf("show %v = %v", c.args, shown)
		}
	}
	if out := mustRun(t, env, "", "context", "show"); !strings.Contains(out, filepath.Join(dir, "tokens", "b")) || !strings.Contains(out, "ok") {
		t.Errorf("show:\n%s", out)
	}

	// delete removes the file create wrote and clears the current context.
	mustRun(t, env, "", "context", "delete", "b")
	if exists(t, filepath.Join(dir, "tokens", "b")) || !exists(t, filepath.Join(dir, "tokens", "a")) {
		t.Error("delete removed the wrong token file")
	}
	if got := read(t, filepath.Join(dir, "config.yaml")); strings.Contains(got, "current:") {
		t.Errorf("current is still set:\n%s", got)
	}

	// A token file the person named stays.
	own := tokenFile(t, secret, 0o600)
	put(t, filepath.Join(dir, "config.yaml"), "contexts:\n  hand:\n    server: https://a.example.com\n    token_file: "+own+"\n", 0o600)
	mustRun(t, env, "", "context", "delete", "hand")
	if !exists(t, own) {
		t.Error("delete removed a token file set by hand")
	}
}

func TestContextCreateFromFile(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"pipe", "file", "closed"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()

			var in *os.File
			if kind == "pipe" {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				in = r
				if _, err := w.WriteString(secret + "\n"); err != nil {
					t.Fatal(err)
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				path := filepath.Join(t.TempDir(), "input")
				put(t, path, secret+"\n", 0o600)
				f, err := os.Open(path) //nolint:gosec // The input file belongs to this test.
				if err != nil {
					t.Fatal(err)
				}
				in = f
			}
			if kind == "closed" {
				if err := in.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Cleanup(func() { _ = in.Close() })
			}
			checkContextInput(t, in, kind)
		})
	}
}

func checkContextInput(t *testing.T, in *os.File, kind string) {
	t.Helper()
	env, dir := configHome(t)
	var out, stderr bytes.Buffer
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	code := execute(t.Context(), []string{"context", "create", "prod", "--server", "https://api.example.com"}, in, &out, &stderr, lookup)
	if strings.Contains(stderr.String(), "Token: ") || strings.Contains(out.String()+stderr.String(), secret) {
		t.Error("unexpected prompt or token in output")
	}
	path := filepath.Join(dir, "tokens", "prod")
	if kind == "closed" {
		if code != exitFailed || !strings.Contains(stderr.String(), "prepare terminal for token input") || exists(t, path) {
			t.Error("expected terminal inspection to fail before reading")
		}
		return
	}
	if kind == "null" {
		if code != exitUsage || !strings.Contains(stderr.String(), "the token is empty") || exists(t, path) {
			t.Error("expected empty input without a token file")
		}
		return
	}
	if code != 0 || read(t, path) != secret+"\n" {
		t.Errorf("exit %d, expected saved token", code)
	}
}
