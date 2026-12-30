// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// A resumed Codex session reports the tokens of the whole thread. The two
// recordings belong to one thread, so the run of the resume reports the
// difference between them and not the total.
func TestUsageSinceOfTheRecordedCodexResume(t *testing.T) {
	t.Parallel()
	read := func(name string) (thread string, total usage.Event) {
		data, err := os.ReadFile(filepath.Join("agent", "testdata", "codex", name+".bin")) //nolint:gosec // the path is built from the names of the test
		if err != nil {
			t.Fatal(err)
		}
		for line := range bytes.SplitSeq(data, []byte("\n")) {
			e := agent.Codex{}.ReadEvent(line, time.Now())
			if e.SessionID != "" {
				thread = e.SessionID
			}
			if len(e.Usage) > 0 {
				total = e.Usage[0]
			}
		}
		return thread, total
	}
	thread, first := read("headless-run")
	resumedThread, total := read("headless-resume")
	got, known := usageSince(total, resumedThread, true, &workspace.UsageTotal{
		AgentSession: thread, InputTokens: first.InputTokens, OutputTokens: first.OutputTokens,
		CacheReadTokens: first.CacheReadTokens, CacheCreationTokens: first.CacheCreationTokens,
	})
	// The session file of Codex names the same numbers for the last turn: 11624
	// input tokens, 10980 of them cached, and 5 output tokens.
	if !known || got.InputTokens != 644 || got.CacheReadTokens != 10980 || got.OutputTokens != 5 || got.CacheCreationTokens != 0 {
		t.Fatalf("got %+v %v", got, known)
	}
}

func TestUsageSince(t *testing.T) {
	t.Parallel()
	total := usage.Event{InputTokens: 200, OutputTokens: 30, CacheReadTokens: 100, CacheCreationTokens: 4}
	prior := &workspace.UsageTotal{AgentSession: "t1", InputTokens: 120, OutputTokens: 20, CacheReadTokens: 60, CacheCreationTokens: 4}
	tests := []struct {
		name    string
		thread  string
		resumed bool
		prior   *workspace.UsageTotal
		want    usage.Event
		known   bool
	}{
		{"a fresh session counts in full", "t1", false, nil, total, true},
		{"a fresh session ignores totals of another thread", "t1", false, &workspace.UsageTotal{AgentSession: "t0", InputTokens: 999}, total, true},
		{"a resumed session reports the difference", "t1", true, prior, usage.Event{InputTokens: 80, OutputTokens: 10, CacheReadTokens: 40}, true},
		{"a total below the kept one is a new start", "t1", true, &workspace.UsageTotal{AgentSession: "t1", InputTokens: 500}, total, true},
		{"a resumed session without kept totals reports nothing", "t1", true, nil, usage.Event{}, false},
		{"kept totals of another thread are no base", "t1", true, &workspace.UsageTotal{AgentSession: "t9", InputTokens: 1}, usage.Event{}, false},
		{"nothing new", "t1", true, &workspace.UsageTotal{AgentSession: "t1", InputTokens: 200, OutputTokens: 30, CacheReadTokens: 100, CacheCreationTokens: 4}, usage.Event{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, known := usageSince(total, tt.thread, tt.resumed, tt.prior)
			if known != tt.known || (known && (got.InputTokens != tt.want.InputTokens || got.OutputTokens != tt.want.OutputTokens ||
				got.CacheReadTokens != tt.want.CacheReadTokens || got.CacheCreationTokens != tt.want.CacheCreationTokens)) {
				t.Fatalf("got %+v %v, want %+v %v", got, known, tt.want, tt.known)
			}
		})
	}
}

func TestCodexOTLPCompletionFallback(t *testing.T) {
	t.Parallel()
	var prior *workspace.UsageTotal
	for _, tc := range []struct {
		name   string
		weight int64
	}{{"fresh", 5377}, {"resume", 3944}} {
		data, err := os.ReadFile(filepath.Join("agent", "testdata", "codex", "otlp-"+tc.name+".json")) //nolint:gosec // fixed fixture names
		if err != nil {
			t.Fatal(err)
		}
		var fixture struct{ Events []json.RawMessage }
		if err := json.Unmarshal(data, &fixture); err != nil {
			t.Fatal(err)
		}
		var thread string
		var total usage.Event
		var sum usage.Report
		var completed bool
		var early, requests int
		for _, line := range fixture.Events {
			var event struct {
				MS      int64
				Records []struct {
					Type, Kind string
					IDs        map[string]string
					Usage      struct {
						Input  int64 `json:"input_tokens"`
						Read   int64 `json:"cached_input_tokens"`
						Write  int64 `json:"cache_write_input_tokens"`
						Output int64 `json:"output_tokens"`
					}
				}
			}
			if err := json.Unmarshal(line, &event); err != nil {
				t.Fatal(err)
			}
			for _, r := range event.Records {
				if r.Type != "codex.sse_event" {
					continue
				}
				if r.Kind != "response.completed" || thread == "" || len(r.IDs) != 1 || r.IDs["conversation.id"] != thread {
					t.Fatalf("recheck request identity for %+v", r)
				}
				requests++
				if !completed {
					early++
				}
				sum.InputTokens += r.Usage.Input - r.Usage.Read - r.Usage.Write
				sum.CacheReadTokens += r.Usage.Read
				sum.CacheCreationTokens += r.Usage.Write
				sum.OutputTokens += r.Usage.Output
			}
			e := agent.Codex{}.ReadEvent(line, time.UnixMilli(event.MS))
			if e.SessionID != "" {
				thread = e.SessionID
			}
			if len(e.Usage) > 0 {
				if completed || !e.Final || !e.UsageTotal || len(e.Usage) != 1 {
					t.Fatalf("unexpected usage %+v", e)
				}
				total, completed = e.Usage[0], true
			}
		}
		delta, known := usageSince(total, thread, prior != nil, prior)
		if !known || !completed || requests != 4 || early != 3 || sum.WeightedTokens() != tc.weight ||
			delta.InputTokens != sum.InputTokens || delta.CacheCreationTokens != sum.CacheCreationTokens ||
			delta.CacheReadTokens != sum.CacheReadTokens || delta.OutputTokens != sum.OutputTokens {
			t.Fatalf("%s: %d/%d early, sum %+v, stdout delta %+v", tc.name, early, requests, sum, delta)
		}
		prior = &workspace.UsageTotal{
			AgentSession: thread, InputTokens: total.InputTokens, OutputTokens: total.OutputTokens,
			CacheReadTokens: total.CacheReadTokens, CacheCreationTokens: total.CacheCreationTokens,
		}
	}
}
