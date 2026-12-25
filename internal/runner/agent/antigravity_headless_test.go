// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestAntigravityIsHeadless(t *testing.T) {
	t.Parallel()
	var _ agent.Headless = agent.Antigravity{}
}

func TestAntigravityHeadlessCommand(t *testing.T) {
	t.Parallel()
	a := agent.Antigravity{Binary: "agy"}
	id := "666a7068-7a03-47b8-9dc6-842776258c3f"
	settings := `{"useG1Credits":false}`
	tests := []struct {
		name string
		spec agent.Spec
		want []string
	}{
		{
			name: "first run",
			spec: agent.Spec{Model: "m"},
			want: []string{"--output-format", "stream-json", "--no-server", "--dangerously-skip-permissions", "--model", "m", "--settings", settings, "-p=" + agent.Prompt},
		},
		{
			name: "read-only directories",
			spec: agent.Spec{Model: "m", AddDirs: []string{"/ro", "/ro2"}},
			want: []string{"--output-format", "stream-json", "--no-server", "--dangerously-skip-permissions", "--model", "m", "--add-dir", "/ro", "--add-dir", "/ro2", "--settings", settings, "-p=" + agent.Prompt},
		},
		{
			name: "the default model passes no --model",
			spec: agent.Spec{},
			want: []string{"--output-format", "stream-json", "--no-server", "--dangerously-skip-permissions", "--settings", settings, "-p=" + agent.Prompt},
		},
		{
			name: "the session ID of windkraft is not used",
			spec: agent.Spec{Model: "m", SessionID: "6e0c7b8a-0e7c-4a88-9a0d-0c3c1d6f5a11"},
			want: []string{"--output-format", "stream-json", "--no-server", "--dangerously-skip-permissions", "--model", "m", "--settings", settings, "-p=" + agent.Prompt},
		},
		{
			name: "resume keeps the directories",
			spec: agent.Spec{Model: "m", AddDirs: []string{"/ro"}, Resume: true, AgentSessionID: id},
			want: []string{"--output-format", "stream-json", "--no-server", "--dangerously-skip-permissions", "--model", "m", "--add-dir", "/ro", "--settings", settings, "--conversation", id, "-p=" + agent.Prompt},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := a.HeadlessCommand(tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			if got.Path != "agy" || !slices.Equal(got.Args, tt.want) {
				t.Fatalf("got %s %q, want %q", got.Path, got.Args, tt.want)
			}
			if !slices.Contains(got.Args, "--dangerously-skip-permissions") {
				t.Fatal("the run has no full rights")
			}
			var s map[string]any
			raw := got.Args[slices.Index(got.Args, "--settings")+1]
			if err := json.Unmarshal([]byte(raw), &s); err != nil || len(s) != 1 || s["useG1Credits"] != false {
				t.Fatalf("settings %q decode to %v (%v)", raw, s, err)
			}
			if last := got.Args[len(got.Args)-1]; last != "-p="+agent.Prompt {
				t.Fatalf("the last argument is %q", last)
			}
		})
	}
}

func TestAntigravityHeadlessResumeRefusesAnIDThatIsNoToken(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"", "--last", "a b", "../x", strings.Repeat("a", 129)} {
		if _, err := (agent.Antigravity{Binary: "agy"}).HeadlessCommand(agent.Spec{Model: "m", Resume: true, AgentSessionID: id}); err == nil {
			t.Errorf("the ID %q resumes", id)
		}
	}
}

func TestAntigravityResumeWith(t *testing.T) {
	t.Parallel()
	tests := []struct {
		id   string
		want bool
	}{
		{"666a7068-7a03-47b8-9dc6-842776258c3f", true},
		{"conversation_1", true},
		{"", false},
		{"-x y", false},
		{"a/b", false},
		{"id\n", false},
		{strings.Repeat("a", 128), true},
		{strings.Repeat("a", 129), false},
	}
	for _, tt := range tests {
		if got := (agent.Antigravity{}).ResumeWith(tt.id); got != tt.want {
			t.Errorf("ResumeWith(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

// readStream reads every line of a recording and returns the events that say something.
func readStream(t *testing.T, kase string) []agent.Event {
	t.Helper()
	var events []agent.Event
	for line := range bytes.SplitSeq(fixture(t, "antigravity", kase), []byte("\n")) {
		events = append(events, (agent.Antigravity{}).ReadEvent(line, time.Now()))
	}
	return events
}

func lastFinal(t *testing.T, events []agent.Event) agent.Event {
	t.Helper()
	for _, e := range slices.Backward(events) {
		if e.Final {
			return e
		}
	}
	t.Fatal("the stream has no result")
	return agent.Event{}
}

func TestAntigravityHeadlessSignedOutFixture(t *testing.T) {
	t.Parallel()
	m := meta(t, "antigravity", "headless-signed-out")
	if m.Home != "empty" || !strings.Contains(m.Version, agent.Antigravity{}.VerifiedVersion()) {
		t.Fatalf("recorded with %+v", m)
	}
	e := lastFinal(t, readStream(t, "headless-signed-out"))
	if e.Failure != "the Antigravity run failed: authentication failed or timed out" || len(e.Usage) != 0 || e.SessionID != "" || e.UsageLimit.Hit {
		t.Fatalf("got %+v", e)
	}
	errOut := fixtureFile(t, "antigravity", "headless-signed-out", ".err")
	if !bytes.Contains(errOut, []byte("Authentication required")) || bytes.Contains(errOut, []byte("code_challenge")) {
		t.Fatalf("the error output:\n%s", errOut)
	}
}

func TestAntigravityHeadlessRunFixture(t *testing.T) {
	t.Parallel()
	e := lastFinal(t, readStream(t, "headless-run"))
	if e.Failure != "" || e.SessionID != "666a7068-7a03-47b8-9dc6-842776258c3f" || !e.UsageTotal || len(e.Usage) != 1 {
		t.Fatalf("got %+v", e)
	}
	u := e.Usage[0]
	if u.InputTokens != 15570 || u.OutputTokens != 26 || u.CacheReadTokens != 0 || u.CacheCreationTokens != 0 || u.CostMicros != nil || u.Model != "" || !strings.HasPrefix(u.RequestID, "antigravity-") {
		t.Fatalf("usage %+v", u)
	}
	if !(agent.Antigravity{}).ResumeWith(e.SessionID) {
		t.Fatalf("the adapter does not resume with the recorded ID %q", e.SessionID)
	}
}

// The resumed run reports the tokens of the whole conversation again, on top of its own.
func TestAntigravityHeadlessResumeFixtureCountsTheWholeConversation(t *testing.T) {
	t.Parallel()
	first, resumed := lastFinal(t, readStream(t, "headless-run")), lastFinal(t, readStream(t, "headless-resume"))
	if resumed.Failure != "" || !resumed.UsageTotal || resumed.SessionID != first.SessionID {
		t.Fatalf("first %+v, resumed %+v", first, resumed)
	}
	u := resumed.Usage[0]
	if u.InputTokens != 18010 || u.OutputTokens != 65 || u.CacheReadTokens != 13373 {
		t.Fatalf("usage %+v", u)
	}
	// The share of the input that came from the cache, as the reports compute it.
	if got := float64(u.CacheReadTokens) / float64(u.InputTokens+u.CacheReadTokens+u.CacheCreationTokens); got != 13373.0/31383 {
		t.Errorf("cache share = %v, want %v", got, 13373.0/31383)
	}
}

func TestAntigravityHeadlessDeniedToolFixture(t *testing.T) {
	t.Parallel()
	events := readStream(t, "headless-denied-tool")
	if first := events[0]; !reflect.DeepEqual(first, agent.Event{}) {
		t.Fatalf("the step_update is an event: %+v", first)
	}
	e := lastFinal(t, events)
	if !e.Final || !strings.Contains(e.Failure, "command (Bash)") || e.SessionID != "491c502c-0ddf-4e99-a682-cc31b8e5621a" {
		t.Fatalf("got %+v", e)
	}
}

func TestAntigravityReadEvent(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		line string
		want func(t *testing.T, e agent.Event)
	}{
		{"error without a text names the reason", `{"event":"result","result":{"status":"ERROR","error":"","finished_reason":"error"}}`, func(t *testing.T, e agent.Event) {
			if !e.Final || e.Failure != "the Antigravity run failed: (error)" {
				t.Fatalf("got %+v", e)
			}
		}},
		{"error without a text and a reason", `{"event":"result","result":{"status":"ERROR"}}`, func(t *testing.T, e agent.Event) {
			if e.Failure != "the Antigravity run failed: no reason given" {
				t.Fatalf("got %+v", e)
			}
		}},
		{"error comes before a denied action", `{"event":"result","result":{"status":"ERROR","error":"boom","denied_actions":[{"action":"command","display_name":"Bash"}]}}`, func(t *testing.T, e agent.Event) {
			if e.Failure != "the Antigravity run failed: boom" {
				t.Fatalf("got %+v", e)
			}
		}},
		{"several denied actions are all named", `{"event":"result","result":{"status":"SUCCESS","denied_actions":[{"action":"command","display_name":"Bash"},{"action":"write_file","display_name":"Write"}]}}`, func(t *testing.T, e agent.Event) {
			if e.Failure != "Antigravity denied the action command (Bash), write_file (Write)" {
				t.Fatalf("got %+v", e)
			}
		}},
		{"a success is no failure", `{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","usage":{"input_tokens":3,"output_tokens":1}}}`, func(t *testing.T, e agent.Event) {
			if !e.Final || e.Failure != "" || e.SessionID != "c1" || len(e.Usage) != 1 || !e.Usage[0].OccurredAt.Equal(now) {
				t.Fatalf("got %+v", e)
			}
		}},
		{"negative tokens count as 0", `{"event":"result","result":{"status":"SUCCESS","usage":{"input_tokens":-5,"output_tokens":4,"cache_read_tokens":-1}}}`, func(t *testing.T, e agent.Event) {
			u := e.Usage[0]
			if u.InputTokens != 0 || u.OutputTokens != 4 || u.CacheReadTokens != 0 {
				t.Fatalf("usage %+v", u)
			}
		}},
		{"only negative tokens give no usage", `{"event":"result","result":{"status":"SUCCESS","usage":{"input_tokens":-5}}}`, func(t *testing.T, e agent.Event) {
			if len(e.Usage) != 0 {
				t.Fatalf("got %+v", e)
			}
		}},
		{"thinking tokens are not added", `{"event":"result","result":{"status":"SUCCESS","usage":{"input_tokens":10,"output_tokens":5,"thinking_tokens":4}}}`, func(t *testing.T, e agent.Event) {
			if e.Usage[0].OutputTokens != 5 {
				t.Fatalf("usage %+v", e.Usage[0])
			}
		}},
		{"a result without usage", `{"event":"result","result":{"status":"SUCCESS"}}`, func(t *testing.T, e agent.Event) {
			if !e.Final || len(e.Usage) != 0 {
				t.Fatalf("got %+v", e)
			}
		}},
		{"a step update says nothing", `{"event":"step_update","step_update":{"state":"ERROR"}}`, func(t *testing.T, e agent.Event) {
			if !reflect.DeepEqual(e, agent.Event{}) {
				t.Fatalf("got %+v", e)
			}
		}},
		{"an unknown event", `{"event":"banner","result":{"status":"ERROR"}}`, func(t *testing.T, e agent.Event) {
			if !reflect.DeepEqual(e, agent.Event{}) {
				t.Fatalf("got %+v", e)
			}
		}},
		{"a line that is no JSON", `Authentication required. Please visit the URL to log in:`, func(t *testing.T, e agent.Event) {
			if !reflect.DeepEqual(e, agent.Event{}) {
				t.Fatalf("got %+v", e)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.want(t, agent.Antigravity{}.ReadEvent([]byte(tt.line), now))
		})
	}
}
