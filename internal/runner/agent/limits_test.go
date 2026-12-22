// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name)) //nolint:gosec // the path is built from the names of the test
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// view is a limit without its reading time, so a test names what it expects.
type view struct {
	Window string
	Left   int // -1 when the limit has no value
	Reason string
	Resets int64
}

func viewOf(l []agent.Limit) []view {
	out := make([]view, 0, len(l))
	for _, x := range l {
		v := view{Window: x.Window, Left: -1, Reason: x.Unavailable}
		if x.LeftPercent != nil {
			v.Left = *x.LeftPercent
		}
		if x.ResetsAt != nil {
			v.Resets = x.ResetsAt.Unix()
		}
		out = append(out, v)
	}
	return out
}

func same(t *testing.T, got []agent.Limit, want []view) {
	t.Helper()
	g := viewOf(got)
	if len(g) != len(want) {
		t.Fatalf("limits = %+v, want %+v", g, want)
	}
	for i := range g {
		if g[i] != want[i] {
			t.Fatalf("limit %d = %+v, want %+v", i, g[i], want[i])
		}
	}
}

func TestParseClaudeStatusLine(t *testing.T) {
	t.Parallel()
	observed := time.Unix(1797887000, 0)
	before := time.Unix(1797887000, 0)
	tests := []struct {
		name string
		in   string
		now  time.Time
		want []view
	}{
		{"the recording: only the weekly limit", string(read(t, "claude-status-line.json")), before, []view{
			{"week", 59, "", 1798340400},
		}},
		{"a weekly limit that reset since is not reported", string(read(t, "claude-status-line.json")), time.Unix(1798340400, 0), []view{
			{"week", -1, "not_reported", 0},
		}},
		{"the constructed file: both windows and the weekly limit of Opus", string(read(t, "claude-status-line-constructed.json")), before, []view{
			{"five_hour", 62, "", 1797887400}, {"week", 41, "", 1798340400}, {"model:opus", 18, "", 1798340400},
		}},
		{"a window that reset since the file was written is not reported", string(read(t, "claude-status-line-constructed.json")), time.Unix(1797887500, 0), []view{
			{"five_hour", -1, "not_reported", 0}, {"week", 41, "", 1798340400}, {"model:opus", 18, "", 1798340400},
		}},
		{"rate_limits null", `{"rate_limits":null}`, before, []view{{"five_hour", -1, "not_reported", 0}, {"week", -1, "not_reported", 0}}},
		{"rate_limits empty", `{"rate_limits":{}}`, before, []view{{"five_hour", -1, "not_reported", 0}, {"week", -1, "not_reported", 0}}},
		{"only seven_day leaves out the five hour window", `{"rate_limits":{"seven_day":{"used_percentage":10,"resets_at":1798340400}}}`, before, []view{
			{"week", 90, "", 1798340400},
		}},
		{"a model limit alone leaves out both main windows", `{"rate_limits":{"seven_day_opus":{"used_percentage":10,"resets_at":1798340400}}}`, before, []view{
			{"model:opus", 90, "", 1798340400},
		}},
		{"a JSON without limits, as an API key shows it", `{"session_id":"x","model":{"id":"m"}}`, before, []view{
			{"five_hour", -1, "not_reported", 0}, {"week", -1, "not_reported", 0},
		}},
		{"only the five hour window", `{"rate_limits":{"five_hour":{"used_percentage":100,"resets_at":1797887400}}}`, before, []view{
			{"five_hour", 0, "", 1797887400},
		}},
		{"a window without a value", `{"rate_limits":{"five_hour":{"resets_at":1797887400},"seven_day":{"used_percentage":-3}}}`, before, []view{
			{"five_hour", -1, "not_reported", 0}, {"week", -1, "not_reported", 0},
		}},
		{"a used share above 100 leaves nothing", `{"rate_limits":{"five_hour":{"used_percentage":140,"resets_at":1797887400}}}`, before, []view{
			{"five_hour", 0, "", 1797887400},
		}},
		{"a reset time as text", `{"rate_limits":{"five_hour":{"used_percentage":10,"resets_at":"2026-12-21T22:30:00Z"}}}`, time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC), []view{
			{"five_hour", 90, "", time.Date(2026, 12, 21, 22, 30, 0, 0, time.UTC).Unix()},
		}},
		{"not JSON", `not json`, before, []view{{"five_hour", -1, "read_failed", 0}, {"week", -1, "read_failed", 0}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			same(t, agent.ParseClaudeStatusLine([]byte(tt.in), observed, tt.now), tt.want)
		})
	}
}

func TestClaudeLimitsReadTheFileOfTheStatusLine(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "status.json")
	c := agent.Claude{StatusLineFile: file}
	// Until a run reported, the windows are not reported.
	same(t, c.Limits(t.Context()), []view{{"five_hour", -1, "not_reported", 0}, {"week", -1, "not_reported", 0}})
	future := time.Now().Add(time.Hour).Unix()
	if err := os.WriteFile(file, []byte(`{"rate_limits":{"five_hour":{"used_percentage":25,"resets_at":`+itoa(future)+`}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := c.Limits(t.Context())
	if got[0].LeftPercent == nil || *got[0].LeftPercent != 75 || got[0].ObservedAt == nil {
		t.Fatalf("five hour = %+v, want 75 with a reading time", got[0])
	}
	if l := (agent.Claude{}).Limits(t.Context()); l != nil {
		t.Fatalf("a Claude without a status line file reports %+v", l)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestClaudeCommandSetsTheStatusLine(t *testing.T) {
	t.Parallel()
	c := agent.Claude{Binary: "claude", StatusLineCommand: "'/bin/runner' status-line --out '/w/s.json'"}
	got, err := c.Command(agent.Spec{Model: "m", SessionID: "6f1c3a52-0d5e-4f0a-9a43-1d4d5b2f7e10"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(got.Args, "\x00")
	want := "--settings\x00" + `{"attribution":{"commit":"","pr":""},"statusLine":{"command":"'/bin/runner' status-line --out '/w/s.json'","type":"command"}}`
	if !strings.Contains(joined, want) {
		t.Fatalf("args = %q, want them to hold %q", got.Args, want)
	}
	plain, _ := agent.Claude{Binary: "claude"}.Command(agent.Spec{Model: "m", SessionID: "6f1c3a52-0d5e-4f0a-9a43-1d4d5b2f7e10"})
	only := "--settings\x00" + `{"attribution":{"commit":"","pr":""}}` + "\x00--\x00"
	if !strings.Contains(strings.Join(plain.Args, "\x00"), only) {
		t.Fatalf("args of a Claude without a status line = %q, want them to hold %q", plain.Args, only)
	}
}

// answerTo finds the line of a recorded exchange that answers the id 2.
func answerTo(t *testing.T, name string) []agent.Limit {
	t.Helper()
	sc := bufio.NewScanner(bytes.NewReader(read(t, name)))
	sc.Buffer(make([]byte, 0, 1<<16), 1<<20)
	for sc.Scan() {
		if l, ok := agent.ParseCodexRateLimits(sc.Bytes(), time.Unix(1797887000, 0)); ok {
			return l
		}
	}
	t.Fatalf("%s has no answer to the id 2", name)
	return nil
}

func TestParseCodexRateLimits(t *testing.T) {
	t.Parallel()
	t.Run("the recorded answer of a signed-in host, after a notification", func(t *testing.T) {
		t.Parallel()
		same(t, answerTo(t, "codex-rate-limits.jsonl"), []view{
			{"five_hour", 73, "", 1797894000}, {"week", 39, "", 1798340400},
		})
	})
	t.Run("a constructed answer: windows by length and a bucket with a name of its own", func(t *testing.T) {
		t.Parallel()
		same(t, answerTo(t, "codex-rate-limits-named-bucket.jsonl"), []view{
			{"five_hour", 73, "", 1797894000}, {"week", 39, "", 1798340400}, {"model:GPT-5.3-Codex-Spark", 10, "", 1798340400},
		})
	})
	t.Run("the recorded answer of a signed-out host", func(t *testing.T) {
		t.Parallel()
		same(t, answerTo(t, "codex-rate-limits-signed-out.jsonl"), []view{{"five_hour", -1, "read_failed", 0}, {"week", -1, "read_failed", 0}})
	})
	t.Run("lines that are no answer to the read", func(t *testing.T) {
		t.Parallel()
		for _, line := range []string{`{"id":1,"result":{}}`, `{"method":"configWarning","params":{}}`, `garbage`, ``} {
			if _, ok := agent.ParseCodexRateLimits([]byte(line), time.Now()); ok {
				t.Errorf("%q counts as an answer", line)
			}
		}
	})
	t.Run("windows of other lengths are dropped", func(t *testing.T) {
		t.Parallel()
		line := `{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":720},"secondary":{"usedPercent":20,"windowDurationMins":1440}}}}`
		got, ok := agent.ParseCodexRateLimits([]byte(line), time.Now())
		if !ok {
			t.Fatal("no answer")
		}
		same(t, got, []view{{"five_hour", -1, "not_reported", 0}, {"week", -1, "not_reported", 0}})
	})
	t.Run("a window without a length is dropped", func(t *testing.T) {
		t.Parallel()
		line := `{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":10}}}}`
		got, _ := agent.ParseCodexRateLimits([]byte(line), time.Now())
		same(t, got, []view{{"five_hour", -1, "not_reported", 0}, {"week", -1, "not_reported", 0}})
	})
}

func TestParseAntigravityUsage(t *testing.T) {
	t.Parallel()
	now := time.Unix(1797887000, 0)
	recorded := string(fixture(t, "antigravity", "quota-reading"))
	week := time.Date(2026, 12, 28, 12, 32, 14, 0, time.UTC).Unix()
	five := time.Date(2026, 12, 21, 17, 32, 14, 0, time.UTC).Unix()
	tests := []struct {
		name string
		in   string
		want []view
	}{
		{"the recording: Gemini is the two windows, the other group has a limit of its own each", recorded, []view{
			{"five_hour", 68, "", five},
			{"week", 92, "", week},
			{"model:Claude and GPT models weekly", 100, "", 0},
			{"model:Claude and GPT models 5h", 100, "", 0},
		}},
		{"rounded down", `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.999}]}]}}}`, []view{
			{"five_hour", 99, "", 0}, {"week", -1, "read_failed", 0},
		}},
		{"spent", `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"weekly","remaining_fraction":0}]}]}}}`, []view{
			{"five_hour", -1, "read_failed", 0}, {"week", 0, "", 0},
		}},
		{"an error status", `{"status":"ERROR","error":"authentication failed or timed out"}`, []view{{"five_hour", -1, "read_failed", 0}, {"week", -1, "read_failed", 0}}},
		{"no bucket", `{"status":"SUCCESS","command":{"data":{"groups":[]}}}`, []view{{"five_hour", -1, "read_failed", 0}, {"week", -1, "read_failed", 0}}},
		{"a value out of range", `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":1.5}]}]}}}`, []view{
			{"five_hour", -1, "read_failed", 0}, {"week", -1, "read_failed", 0},
		}},
		{"not JSON", `Please sign in to view account usage.`, []view{{"five_hour", -1, "read_failed", 0}, {"week", -1, "read_failed", 0}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.ParseAntigravityUsage([]byte(tt.in), now)
			// The other group lists its buckets in the order of the program: weekly first.
			same(t, got, tt.want)
		})
	}
}

func TestOpenCodeHasNoReading(t *testing.T) {
	t.Parallel()
	same(t, agent.OpenCode{}.Limits(t.Context()), []view{
		{"five_hour", -1, wire.LimitProgramHasNoReading, 0}, {"week", -1, wire.LimitProgramHasNoReading, 0},
	})
}
