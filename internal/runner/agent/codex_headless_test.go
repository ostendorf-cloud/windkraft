// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestCodexIsHeadless(t *testing.T) {
	t.Parallel()
	var _ agent.Headless = agent.Codex{}
}

func TestCodexHeadlessCommand(t *testing.T) {
	t.Parallel()
	c := agent.Codex{Binary: "codex"}
	bypass := "--dangerously-bypass-approvals-and-sandbox"
	id := "019b4f2c-7a3e-7d10-8a55-3f0c9d2e1b64"
	tests := []struct {
		name string
		spec agent.Spec
		want []string
	}{
		{
			name: "first run",
			spec: agent.Spec{Model: "gpt-5"},
			want: []string{"exec", "--json", "--skip-git-repo-check", "--model", "gpt-5", bypass, "--", agent.Prompt},
		},
		{
			name: "read-only directories",
			spec: agent.Spec{Model: "gpt-5", AddDirs: []string{"/ro", "/ro2"}},
			want: []string{"exec", "--json", "--skip-git-repo-check", "--model", "gpt-5", "--add-dir", "/ro", "--add-dir", "/ro2", bypass, "--", agent.Prompt},
		},
		{
			name: "the default model passes no --model",
			spec: agent.Spec{},
			want: []string{"exec", "--json", "--skip-git-repo-check", bypass, "--", agent.Prompt},
		},
		{
			name: "the session ID of windkraft is not used",
			spec: agent.Spec{Model: "gpt-5", SessionID: "6e0c7b8a-0e7c-4a88-9a0d-0c3c1d6f5a11"},
			want: []string{"exec", "--json", "--skip-git-repo-check", "--model", "gpt-5", bypass, "--", agent.Prompt},
		},
		{
			// `codex exec resume` takes no --add-dir (0.179.0).
			name: "resume",
			spec: agent.Spec{Model: "gpt-5", AddDirs: []string{"/ro"}, Resume: true, AgentSessionID: id},
			want: []string{"exec", "resume", "--json", "--skip-git-repo-check", "--model", "gpt-5", bypass, id, "--", agent.Prompt},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := c.HeadlessCommand(tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			tt.want = slices.Insert(tt.want, slices.Index(tt.want, bypass), "-c", "features.omit_skill_descriptions=false",
				"-c", "plugins.pages@openai-curated-remote.enabled=false", "-c", "plugins.work-pets@openai-curated-remote.enabled=false", "-c", "plugins.plugin-management@openai-curated-remote.enabled=false")
			if got.Path != "codex" || !slices.Equal(got.Args, tt.want) {
				t.Fatalf("got %s %q, want %q", got.Path, got.Args, tt.want)
			}
		})
	}
}

func TestCodexHeadlessResumeRefusesAnIDThatIsNoToken(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"", "--last", "a b", "../x", strings.Repeat("a", 129)} {
		if _, err := (agent.Codex{Binary: "codex"}).HeadlessCommand(agent.Spec{Model: "m", Resume: true, AgentSessionID: id}); err == nil {
			t.Errorf("the ID %q resumes", id)
		}
	}
}

func TestCodexResumeWith(t *testing.T) {
	t.Parallel()
	tests := []struct {
		id   string
		want bool
	}{
		{"019b4f2c-7a3e-7d10-8a55-3f0c9d2e1b64", true},
		{"thread_1", true},
		{"", false},
		{"-x y", false},
		{"a/b", false},
		{"id\n", false},
		{strings.Repeat("a", 128), true},
		{strings.Repeat("a", 129), false},
	}
	for _, tt := range tests {
		if got := (agent.Codex{}).ResumeWith(tt.id); got != tt.want {
			t.Errorf("ResumeWith(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

// The event lines are written by hand in the shape of the recordings and of the
// documentation of `codex exec --json`.
func TestCodexReadEvent(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		line string
		want func(t *testing.T, e agent.Event)
	}{
		{"thread started", `{"type":"thread.started","thread_id":"019b4f2c-7a3e-7d10-8a55-3f0c9d2e1b64"}`, func(t *testing.T, e agent.Event) {
			if e.SessionID != "019b4f2c-7a3e-7d10-8a55-3f0c9d2e1b64" || e.Final || e.Failure != "" || len(e.Usage) != 0 {
				t.Fatalf("got %+v", e)
			}
		}},
		{"turn completed", `{"type":"turn.completed","usage":{"input_tokens":1200,"cached_input_tokens":1000,"output_tokens":45}}`, func(t *testing.T, e agent.Event) {
			if !e.Final || e.Failure != "" || len(e.Usage) != 1 {
				t.Fatalf("got %+v", e)
			}
			u := e.Usage[0]
			// The input tokens of Codex hold the cached tokens, those of the report do not.
			if !e.UsageTotal || u.InputTokens != 200 || u.CacheReadTokens != 1000 || u.OutputTokens != 45 || u.CacheCreationTokens != 0 || u.CostMicros != nil || u.RequestID == "" || !u.OccurredAt.Equal(now) {
				t.Fatalf("usage %+v", u)
			}
		}},
		{"cache writes are taken out of the input and reasoning tokens are not added", `{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":40,"cache_write_input_tokens":10,"output_tokens":7,"reasoning_output_tokens":5}}`, func(t *testing.T, e agent.Event) {
			u := e.Usage[0]
			if u.InputTokens != 50 || u.CacheReadTokens != 40 || u.CacheCreationTokens != 10 || u.OutputTokens != 7 {
				t.Fatalf("usage %+v", u)
			}
			if got := float64(u.CacheReadTokens) / float64(u.InputTokens+u.CacheReadTokens+u.CacheCreationTokens); got != 0.4 {
				t.Errorf("cache share = %v, want 0.4", got)
			}
		}},
		{"turn completed with more cached than input tokens", `{"type":"turn.completed","usage":{"input_tokens":5,"cached_input_tokens":9,"output_tokens":1}}`, func(t *testing.T, e agent.Event) {
			if e.Usage[0].InputTokens != 0 || e.Usage[0].CacheReadTokens != 9 {
				t.Fatalf("usage %+v", e.Usage[0])
			}
		}},
		{"turn completed without usage", `{"type":"turn.completed"}`, func(t *testing.T, e agent.Event) {
			if !e.Final || len(e.Usage) != 0 {
				t.Fatalf("got %+v", e)
			}
		}},
		{"turn failed", `{"type":"turn.failed","error":{"message":"stream disconnected"}}`, func(t *testing.T, e agent.Event) {
			if !e.Final || e.Failure != "the Codex turn failed: stream disconnected" {
				t.Fatalf("got %+v", e)
			}
		}},
		{"turn failed without a message", `{"type":"turn.failed"}`, func(t *testing.T, e agent.Event) {
			if e.Failure != "the Codex turn failed" {
				t.Fatalf("got %+v", e)
			}
		}},
		{"an error event is a retry and no failure", `{"type":"error","message":"Reconnecting... 2/5"}`, func(t *testing.T, e agent.Event) {
			if e.Final || e.Failure != "" {
				t.Fatalf("got %+v", e)
			}
		}},
		{"an item says nothing", `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"ready"}}`, func(t *testing.T, e agent.Event) {
			if e.Final || e.Failure != "" || e.SessionID != "" || len(e.Usage) != 0 {
				t.Fatalf("got %+v", e)
			}
		}},
		{"a line that is no JSON", `Error: Not logged in. Run codex login or set CODEX_API_KEY.`, func(t *testing.T, e agent.Event) {
			if e.Final || e.Failure != "" || e.SessionID != "" {
				t.Fatalf("got %+v", e)
			}
		}},
		// The messages of the cases below are constructed from the text of
		// codex-rs/protocol/src/error.rs at rust-v0.179.0. None of them is a recording.
		{"an error event with the limit text is no limit", `{"type":"error","message":"You’ve hit your usage limit. Try again later."}`, func(t *testing.T, e agent.Event) {
			if e.Final || e.Failure != "" || e.UsageLimit.Hit {
				t.Fatalf("got %+v", e)
			}
		}},
		{"an agent message with the phrase is no limit", `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"You’ve hit your usage limit. Try again later."}}`, func(t *testing.T, e agent.Event) {
			if e.UsageLimit.Hit {
				t.Fatalf("got %+v", e)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.want(t, agent.Codex{}.ReadEvent([]byte(tt.line), now))
		})
	}
}

// Signed out, `codex exec --json` prints no event and ends with exit 1 and an error
// on standard error: no start-up screen, nothing that waits.
func TestCodexHeadlessSignedOutFixture(t *testing.T) {
	t.Parallel()
	out := fixture(t, "codex", "headless-signed-out")
	m := meta(t, "codex", "headless-signed-out")
	if m.Home != "empty" || !strings.Contains(m.Version, agent.Codex{}.VerifiedVersion()) {
		t.Fatalf("recorded with %+v", m)
	}
	for line := range bytes.SplitSeq(out, []byte("\n")) {
		if e := (agent.Codex{}).ReadEvent(line, time.Now()); e.Final || e.Failure != "" || e.SessionID != "" || e.UsageLimit.Hit {
			t.Fatalf("the line %q is an event: %+v", line, e)
		}
	}
	errOut := fixtureFile(t, "codex", "headless-signed-out", ".err")
	if !bytes.Contains(errOut, []byte("Not logged in")) {
		t.Fatalf("the error output does not say that Codex is not logged in:\n%s", errOut)
	}
}

// The recordings of a signed-in run are made on a host that is signed in. A missing one
// skips the test, so the gap is visible.
func TestCodexHeadlessRunFixture(t *testing.T) {
	t.Parallel()
	out := fixture(t, "codex", "headless-run")
	var session string
	var final, usage bool
	for line := range bytes.SplitSeq(out, []byte("\n")) {
		e := agent.Codex{}.ReadEvent(line, time.Now())
		if e.SessionID != "" {
			session = e.SessionID
		}
		final = final || e.Final
		usage = usage || len(e.Usage) > 0
		// The stream names no model, so a run without a chosen one has none.
		for _, u := range e.Usage {
			if u.Model != "" {
				t.Fatalf("the recording names the model %q", u.Model)
			}
		}
		if e.Failure != "" {
			t.Fatalf("the recorded run failed: %s", e.Failure)
		}
	}
	if session == "" || !final || !usage {
		t.Fatalf("session %q, final %v, usage %v", session, final, usage)
	}
	if !(agent.Codex{}).ResumeWith(session) {
		t.Fatalf("the adapter does not resume with the recorded ID %q", session)
	}
}

// The messages are constructed from the text of codex-rs/protocol/src/error.rs at
// rust-v0.179.0. No recording of a spent quota exists.
func TestCodexReadEventUsageLimit(t *testing.T) {
	t.Parallel()
	zone := time.FixedZone("UTC+2", 2*60*60)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, zone)
	at := func(year int, month time.Month, day, hour, minute int) time.Time {
		return time.Date(year, month, day, hour, minute, 0, 0, zone)
	}
	const start = "You’ve hit your usage limit."
	tests := []struct {
		name    string
		message string
		hit     bool
		until   time.Time // zero: no reset time
	}{
		{"try again at, the same day", start + " Try again at 3:45 PM.", true, at(2026, 12, 21, 15, 45)},
		{"or try again at", start + " Visit https://chatgpt.com/settings/usage to purchase more credits or try again at 3:45 PM.", true, at(2026, 12, 21, 15, 45)},
		{"try again later", start + " Try again later.", true, time.Time{}},
		{"or try again later", start + " Upgrade to Plus to continue using Codex (https://chatgpt.com/explore/plus), or try again later.", true, time.Time{}},
		{"another day, st", start + " Try again at Jan 1st, 2027 3:45 PM.", true, at(2027, 1, 1, 15, 45)},
		{"another day, nd", start + " Try again at Jan 2nd, 2027 9:05 AM.", true, at(2027, 1, 2, 9, 5)},
		{"another day, rd", start + " Try again at Jan 23rd, 2027 12:00 AM.", true, at(2027, 1, 23, 0, 0)},
		{"another day, th", start + " Try again at Jan 11th, 2027 12:30 PM.", true, at(2027, 1, 11, 12, 30)},
		{"a time that has just passed stays today", start + " Try again at 11:59 AM.", true, at(2026, 12, 21, 11, 59)},
		{"no time", start, true, time.Time{}},
		{"an unreadable time", start + " Try again at 25:00 PM.", true, time.Time{}},
		{"the limit of one model", "You’ve hit your usage limit for gpt-6. Switch to another model now, or try again at 3:45 PM.", true, at(2026, 12, 21, 15, 45)},
		{"a straight apostrophe", "You've hit your usage limit. Try again later.", true, time.Time{}},
		{"white space before the message", "  " + start + " Try again later. ", true, time.Time{}},
		{"the workspace is out of credits", "Your workspace is out of credits. Add credits to continue.", false, time.Time{}},
		{"the spend cap of the workspace", "You hit your spend cap set in your workspace. Increase your spend cap to continue.", false, time.Time{}},
		{"the spend cap set by the owner", "You hit your spend cap set by the owner of your workspace. Ask an owner to increase your spend cap to continue.", false, time.Time{}},
		{"the phrase in the middle", "stream error: the tool said “You’ve hit your usage limit. Try again later.”", false, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			line, err := json.Marshal(map[string]any{"type": "turn.failed", "error": map[string]string{"message": tt.message}})
			if err != nil {
				t.Fatal(err)
			}
			e := agent.Codex{}.ReadEvent(line, now)
			// The run still ends at once and keeps the message.
			if !e.Final || e.Failure != "the Codex turn failed: "+strings.TrimSpace(tt.message) {
				t.Fatalf("got %+v", e)
			}
			if e.UsageLimit.Hit != tt.hit {
				t.Fatalf("hit %v, want %v", e.UsageLimit.Hit, tt.hit)
			}
			switch until := e.UsageLimit.Until; {
			case tt.until.IsZero() && until != nil:
				t.Fatalf("a reset time %v", until)
			case !tt.until.IsZero() && (until == nil || !until.Equal(tt.until)):
				t.Fatalf("reset %v, want %v", until, tt.until)
			}
		})
	}
}

// The recordings show that turn.completed counts the whole thread: the resumed run reports the
// tokens of the first run again, on top of its own.
func TestCodexHeadlessResumeFixtureCountsTheWholeThread(t *testing.T) {
	t.Parallel()
	total := func(name string) agent.Event {
		var got agent.Event
		for line := range bytes.SplitSeq(fixture(t, "codex", name), []byte("\n")) {
			if e := (agent.Codex{}).ReadEvent(line, time.Now()); len(e.Usage) > 0 {
				got = e
			}
		}
		return got
	}
	first, resumed := total("headless-run"), total("headless-resume")
	if !first.UsageTotal || !resumed.UsageTotal {
		t.Fatal("the usage is not marked as a total")
	}
	f, r := first.Usage[0], resumed.Usage[0]
	if f.InputTokens != 1511 || f.CacheReadTokens != 9472 || f.OutputTokens != 5 || r.InputTokens != 2155 || r.CacheReadTokens != 20452 || r.OutputTokens != 10 {
		t.Fatalf("first %+v, resumed %+v", f, r)
	}
	// The share of the input that came from the cache, as the reports compute it.
	if got := float64(r.CacheReadTokens) / float64(r.InputTokens+r.CacheReadTokens+r.CacheCreationTokens); got != 20452.0/22607 {
		t.Errorf("cache share = %v, want %v", got, 20452.0/22607)
	}
	if got := sessionOf(t, "headless-run"); got == "" || got != sessionOf(t, "headless-resume") {
		t.Fatalf("the resume has another session ID: %q", got)
	}
}

func sessionOf(t *testing.T, name string) string {
	t.Helper()
	for line := range bytes.SplitSeq(fixture(t, "codex", name), []byte("\n")) {
		if e := (agent.Codex{}).ReadEvent(line, time.Now()); e.SessionID != "" {
			return e.SessionID
		}
	}
	return ""
}

func TestCodexHeadlessQuotaEndFixture(t *testing.T) {
	t.Parallel()
	out := fixture(t, "codex", "headless-quota-end")
	var hit bool
	for line := range bytes.SplitSeq(out, []byte("\n")) {
		hit = hit || (agent.Codex{}).ReadEvent(line, time.Now()).UsageLimit.Hit
	}
	if !hit {
		t.Fatal("the adapter reads no usage limit from the recording")
	}
}
