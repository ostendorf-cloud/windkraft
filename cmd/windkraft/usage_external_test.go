// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

var computerToken = "wku_" + strings.Repeat("a", 43)

// reportServer takes reports as the server does and keeps what it was sent.
type reportServer struct {
	*httptest.Server
	mu       sync.Mutex
	bodies   []string
	requests map[string]gen.ExternalUsageRequest
	fail     atomic.Bool
}

func newReportServer(t *testing.T) *reportServer {
	t.Helper()
	s := &reportServer{requests: map[string]gen.ExternalUsageRequest{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+computerToken {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"code":"unauthenticated","title":"Sign in to use the API","status":401,"type":"about:blank"}`)
			return
		}
		if s.fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var in gen.ExternalUsageSubmission
		if r.URL.Path != "/v1/usage/external-requests" || json.Unmarshal(body, &in) != nil || len(in.Requests) > 500 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.bodies = append(s.bodies, string(body))
		added := 0
		for _, req := range in.Requests {
			if _, ok := s.requests[req.RequestHash]; !ok {
				s.requests[req.RequestHash] = req
				added++
			}
		}
		_ = json.NewEncoder(w).Encode(gen.ExternalUsageReceipt{Name: "laptop", Account: "claude-a", Added: int64(added)})
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *reportServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// computer is a folder of Claude Code and a config directory, both of the test.
type computer struct {
	t                 *testing.T
	claude, config    string
	env               map[string]string
	server            *reportServer
	setup, transcript string
}

func newComputer(t *testing.T) *computer {
	t.Helper()
	dir := t.TempDir()
	c := &computer{t: t, claude: filepath.Join(dir, "claude"), config: filepath.Join(dir, "config"), server: newReportServer(t)}
	c.env = map[string]string{"CLAUDE_CONFIG_DIR": c.claude, "XDG_CONFIG_HOME": c.config, "HOME": dir, "AppData": dir}
	c.setup = cli.SetupPath(filepath.Join(c.config, "windkraft"), c.claude)
	c.transcript = filepath.Join(c.claude, "projects", "secret-project", "11111111-2222.jsonl")
	return c
}

func (c *computer) enable() {
	c.t.Helper()
	res := run(c.t, c.env, computerToken+"\n", "usage", "external", "enable", "--server", c.server.URL)
	if res.code != 0 {
		c.t.Fatalf("enable: %s", res.errOut)
	}
}

func (c *computer) write(path string, lines ...string) {
	c.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		c.t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // A file of the test.
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := io.WriteString(f, strings.Join(lines, "")); err != nil {
		c.t.Fatal(err)
	}
}

// The real hook ends while the sender it started still waits for the server.
func TestUsageExternalHookReturnsWhileTheServerHangs(t *testing.T) {
	t.Parallel()
	bin := filepath.Join(t.TempDir(), "windkraft")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".").CombinedOutput(); err != nil { //nolint:gosec // A path of the test.
		t.Fatalf("build the command: %v\n%s", err, out)
	}

	c := newComputer(t)
	c.enable()
	reported, release := make(chan struct{}), make(chan struct{})
	var once, free sync.Once
	answer := c.server.Config.Handler
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(reported) })
		<-release
		answer.ServeHTTP(w, r)
	}))
	t.Cleanup(slow.Close)
	// Runs before Close, which waits for the requests that are held.
	unblock := func() { free.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	setup, err := cli.LoadSetup(c.setup)
	if err != nil {
		t.Fatal(err)
	}
	setup.Server = slow.URL
	data, err := json.Marshal(setup)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.setup, data, 0o600); err != nil {
		t.Fatal(err)
	}
	c.write(c.transcript, line("req_1", 1))
	input, err := json.Marshal(map[string]string{"transcript_path": c.transcript})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	hook := exec.CommandContext(ctx, bin, "usage", "external", "hook", "--config", c.setup) //nolint:gosec // The binary built above.
	hook.Stdin = bytes.NewReader(input)
	// Only the variables of the test: in a run of windkraft the hook does nothing.
	for name, value := range c.env {
		hook.Env = append(hook.Env, name+"="+value)
	}
	// CombinedOutput also waits for every process that holds the pipes.
	if out, err := hook.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("hook: %v, printed %q", err, out)
	}
	select {
	case <-reported:
	case <-time.After(20 * time.Second):
		t.Fatal("the sender never reported")
	}

	// The sender ends before the test removes its folders.
	var before time.Time
	if last := setup.State().LastSuccess; last != nil {
		before = *last
	}
	unblock()
	finished := func() bool {
		last := setup.State().LastSuccess
		return last != nil && last.After(before)
	}
	for deadline := time.Now().Add(20 * time.Second); !finished(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the sender did not finish")
		}
	}
}

// hook runs the hook as Claude Code does, and returns what it started.
func (c *computer) hook(input string) (started []string, out string) {
	c.t.Helper()
	var stdout, stderr bytes.Buffer
	a := &app{
		stdin: strings.NewReader(input), stdout: &stdout, stderr: &stderr,
		lookup:      func(k string) (string, bool) { v, ok := c.env[k]; return v, ok },
		startSender: func(_ string, args ...string) error { started = args; return nil },
	}
	root := a.command()
	root.SetArgs([]string{"usage", "external", "hook", "--config", c.setup, "--of-a-newer-version"})
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	if err := root.ExecuteContext(c.t.Context()); err != nil {
		c.t.Errorf("the hook failed: %v", err)
	}
	return started, stdout.String() + stderr.String()
}

func (c *computer) stop() {
	c.t.Helper()
	input, err := json.Marshal(map[string]string{"transcript_path": c.transcript, "cwd": "/home/someone/secret-project"})
	if err != nil {
		c.t.Fatal(err)
	}
	if started, out := c.hook(string(input)); out != "" || !slices.Equal(started, []string{"usage", "external", "send", "--config", c.setup}) {
		c.t.Fatalf("hook: started %q, printed %q", started, out)
	}
}

func (c *computer) send() result {
	c.t.Helper()
	return run(c.t, c.env, "", "usage", "external", "send", "--config", c.setup)
}

// line is a line of a session file in the format of Claude Code 2.1.
func line(request string, output int) string {
	return `{"type":"assistant","requestId":"` + request + `","sessionId":"11111111-2222","timestamp":"2026-12-25T10:00:00.000Z",` +
		`"cwd":"/home/someone/secret-project","gitBranch":"secret-branch","userEmail":"someone@example.com",` +
		`"message":{"model":"claude-sonnet-5-6","content":[{"type":"text","text":"the secret answer"}],` +
		`"usage":{"input_tokens":2,"output_tokens":` + strconv.Itoa(output) + `,"cache_read_input_tokens":100,"cache_creation_input_tokens":30,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":20}}}}` + "\n"
}

func TestUsageExternalReportsNumbersOnly(t *testing.T) {
	c := newComputer(t)
	c.enable()
	c.write(c.transcript,
		`{"type":"user","sessionId":"11111111-2222","message":{"content":"the secret prompt"}}`+"\n",
		line("req_1", 1), line("req_1", 5),
		strings.Replace(line("req_synthetic", 1), "claude-sonnet-5-6", "<synthetic>", 1),
		strings.Replace(line("", 1), `"requestId":"",`, "", 1),
		"not JSON\n",
		// A line that is still being written.
		strings.TrimSuffix(line("req_3", 3), "\n"),
	)
	sub := filepath.Join(strings.TrimSuffix(c.transcript, ".jsonl"), "subagents", "agent-1.jsonl")
	c.write(sub, strings.Replace(line("req_2", 2), `,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":20}`, "", 1))
	// Agents in folders below, with files of one name in two of them.
	for run, output := range map[string]int{"wf_1": 7, "wf_2": 8} {
		c.write(filepath.Join(filepath.Dir(sub), "workflows", run, "agent-1.jsonl"), line("req_"+run, output))
	}
	c.stop()
	if res := c.send(); res.code != 0 {
		t.Fatal(res.errOut)
	}

	got := map[[3]int64]bool{}
	for _, r := range c.server.requests {
		got[[3]int64{r.OutputTokens, r.CacheWriteShortTokens, r.CacheWriteLongTokens}] = true
		if r.Model != "claude-sonnet-5-6" || len(r.SessionHash) != 64 {
			t.Errorf("request: %+v", r)
		}
	}
	if diff := cmp.Diff(map[[3]int64]bool{{5, 10, 20}: true, {2, 30, 0}: true, {7, 10, 20}: true, {8, 10, 20}: true}, got); diff != "" {
		t.Errorf("requests (-want +got):\n%s", diff)
	}
	sent := strings.Join(c.server.bodies, "\n")
	for _, secret := range []string{"secret", "someone", "example.com", "req_", "11111111", "jsonl", "/home"} {
		if strings.Contains(sent, secret) {
			t.Errorf("%q left the computer: %s", secret, sent)
		}
	}

	// The rest of the line arrives: only the new request is sent.
	c.write(c.transcript, "\n")
	before := len(c.server.bodies)
	c.send()
	if c.server.count() != 5 || len(c.server.bodies) != before+1 || strings.Count(c.server.bodies[before], "request_hash") != 1 {
		t.Errorf("after the file grew: %d requests, %q", c.server.count(), c.server.bodies[before:])
	}

	status := run(t, c.env, "", "usage", "external", "status")
	if status.code != 0 || !strings.Contains(status.out, "laptop") || !strings.Contains(status.out, "installed") || strings.Contains(status.out, computerToken) {
		t.Errorf("status:\n%s%s", status.out, status.errOut)
	}
}

func TestUsageExternalResends(t *testing.T) {
	c := newComputer(t)
	c.enable()
	c.write(c.transcript, line("req_1", 1))
	c.stop()
	c.server.fail.Store(true)
	if res := c.send(); res.code == 0 {
		t.Fatal("a send to a failing server succeeds")
	}
	status := run(t, c.env, "", "usage", "external", "status")
	if !strings.Contains(status.out, "Last error:") || strings.Contains(status.out, c.transcript) {
		t.Errorf("status after an outage:\n%s", status.out)
	}
	c.server.fail.Store(false)

	// Two senders at once, and a session that was noted before the outage.
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if res := c.send(); res.code != 0 {
				t.Error(res.errOut)
			}
		})
	}
	wg.Wait()
	if c.server.count() != 1 || len(c.server.bodies) != 2 {
		t.Errorf("%d requests in %d reports, want 1 in 2: the check of enable and one batch", c.server.count(), len(c.server.bodies))
	}
	if status := run(t, c.env, "", "usage", "external", "status"); strings.Contains(status.out, "Last error:") {
		t.Errorf("status after a success:\n%s", status.out)
	}

	// A file that is gone is forgotten.
	if err := os.Remove(c.transcript); err != nil {
		t.Fatal(err)
	}
	if res := c.send(); res.code != 0 {
		t.Fatal(res.errOut)
	}
	notes, err := os.ReadDir(filepath.Join(filepath.Dir(c.setup), "sessions"))
	if err != nil || len(notes) != 0 {
		t.Errorf("notes of a gone file: %v %v", notes, err)
	}
}

func TestUsageExternalSendsInBatches(t *testing.T) {
	c := newComputer(t)
	c.enable()
	var lines []string
	for i := range 1001 {
		lines = append(lines, line("req_"+strings.Repeat("x", i), 1))
	}
	c.write(c.transcript, lines...)
	c.stop()
	if res := c.send(); res.code != 0 || c.server.count() != 1001 || len(c.server.bodies) != 4 {
		t.Errorf("%d requests in %d reports: %s", c.server.count(), len(c.server.bodies), res.errOut)
	}
}

func TestUsageExternalHook(t *testing.T) {
	t.Run("inside a run", func(t *testing.T) {
		for _, name := range []string{"WINDKRAFT_BRIEF_FILE", "WINDKRAFT_NO_CONFIG"} {
			c := newComputer(t)
			c.enable()
			c.env[name] = "1"
			started, out := c.hook(`{"transcript_path":"/x.jsonl"}`)
			_, err := os.Stat(filepath.Join(filepath.Dir(c.setup), "sessions"))
			if started != nil || out != "" || !os.IsNotExist(err) {
				t.Errorf("%s: started %q, printed %q, notes %v", name, started, out, err)
			}
		}
	})
	t.Run("never fails", func(t *testing.T) {
		c := newComputer(t)
		if started, out := c.hook(`{}`); started != nil || out != "" {
			t.Errorf("without a setup: %q %q", started, out)
		}
		c.enable()
		if _, out := c.hook("not JSON"); out != "" {
			t.Errorf("broken input: %q", out)
		}
		// A state folder that cannot be written, as on a full disk.
		c.write(filepath.Join(filepath.Dir(c.setup), "sessions"), "a file")
		if _, out := c.hook(`{"transcript_path":"/x.jsonl"}`); out != "" {
			t.Errorf("unwritable state: %q", out)
		}
		c.server.Close()
		if _, out := c.hook(`{"transcript_path":"/x.jsonl"}`); out != "" {
			t.Errorf("dead server: %q", out)
		}
	})
}

func TestUsageExternalSettings(t *testing.T) {
	const before = `{
  "model": "opus",
  "hooks": {
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "a && b <c>"}]}],
    "Stop": [
      {
        "hooks": [
          {"type": "command", "command": "say done"}
        ]
      }
    ]
  },
  "env": {"B": "1", "A": 1.50}
}
`
	c := newComputer(t)
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	link := filepath.Join(c.claude, "settings.json")
	c.write(settingsPath, before)
	if err := os.Chmod(settingsPath, 0o640); err != nil { //nolint:gosec // The mode that has to stay.
		t.Fatal(err)
	}
	if err := os.MkdirAll(c.claude, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(settingsPath, link); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	read := func() string {
		t.Helper()
		data, err := os.ReadFile(settingsPath) //nolint:gosec // A file of the test.
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	compact := func(s string) string {
		var b bytes.Buffer
		if err := json.Compact(&b, []byte(s)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}

	c.enable()
	c.enable()
	got := read()
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string
				Args    []string
				Timeout int
				Async   bool
			}
		}
	}
	if err := json.Unmarshal([]byte(got), &settings); err != nil {
		t.Fatal(err)
	}
	if len(settings.Hooks["Stop"]) != 2 || len(settings.Hooks["SessionEnd"]) != 1 {
		t.Fatalf("enabled twice:\n%s", got)
	}
	stop, end := settings.Hooks["Stop"][1].Hooks[0], settings.Hooks["SessionEnd"][0].Hooks[0]
	if !stop.Async || end.Async || stop.Timeout != 5 || !filepath.IsAbs(stop.Command) ||
		!slices.Equal(stop.Args, []string{"usage", "external", "hook", "--config", c.setup}) {
		t.Errorf("hooks: %+v %+v", stop, end)
	}
	order := []string{`"model"`, `"hooks"`, `"PreToolUse"`, `"Stop"`, `"say done"`, `"SessionEnd"`, `"env"`, `"B"`, `"A"`}
	at := -1
	for _, key := range order {
		i := strings.Index(got, key)
		if i <= at {
			t.Errorf("%s is out of order:\n%s", key, got)
		}
		at = i
	}
	if !strings.Contains(got, `"a && b <c>"`) || !strings.Contains(got, "1.50") {
		t.Errorf("a value changed:\n%s", got)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v", err)
	}
	if info, err := os.Stat(settingsPath); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("mode: %v %v", info.Mode(), err)
	}
	if info, err := os.Stat(c.setup); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode of the token: %v %v", info, err)
	}

	if res := run(t, c.env, "", "usage", "external", "disable"); res.code != 0 || !strings.Contains(res.out, "revoke") {
		t.Fatal(res.out + res.errOut)
	}
	if diff := cmp.Diff(compact(before), compact(read())); diff != "" {
		t.Errorf("after disable (-before +after):\n%s", diff)
	}
	if _, err := os.Stat(filepath.Dir(c.setup)); !os.IsNotExist(err) {
		t.Errorf("the token stayed: %v", err)
	}

	// Invalid JSON is left alone, and nothing is stored.
	for _, broken := range []string{`{"hooks": `, `{"hooks": []}`, `{"hooks": {"Stop": {}}}`, `{} {}`} {
		if err := os.WriteFile(settingsPath, []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		res := run(t, c.env, computerToken, "usage", "external", "enable", "--server", c.server.URL)
		if res.code == 0 || read() != broken {
			t.Errorf("%q: exit %d, now %q", broken, res.code, read())
		}
		if _, err := os.Stat(c.setup); !os.IsNotExist(err) {
			t.Errorf("%q: a setup was stored", broken)
		}
	}
}

func TestUsageExternalEnableRefuses(t *testing.T) {
	c := newComputer(t)
	for _, tok := range []string{"", "wkp_" + strings.Repeat("a", 43), "wku_" + strings.Repeat("b", 43)} {
		res := run(t, c.env, tok, "usage", "external", "enable", "--server", c.server.URL)
		if res.code == 0 || (tok != "" && strings.Contains(res.errOut, tok)) {
			t.Errorf("%q: exit %d %s", tok, res.code, res.errOut)
		}
	}
	if _, err := os.Stat(filepath.Join(c.claude, "settings.json")); !os.IsNotExist(err) {
		t.Errorf("hooks without a token: %v", err)
	}
}
