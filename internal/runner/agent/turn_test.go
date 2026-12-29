// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

// stopInput is the input of the hook Stop of Claude Code 2.1.354 while a background command runs,
// recorded against a stand-in for the model API. The IDs and paths are replaced.
const stopInput = `{"session_id":"00000000-0000-4000-8000-000000000001","transcript_path":"/home/runner/.claude/projects/p/s.jsonl",` +
	`"cwd":"/work/worktree","prompt_id":"00000000-0000-4000-8000-000000000002","permission_mode":"bypassPermissions",` +
	`"effort":{"level":"medium"},"model":"claude-haiku-5-5","context_window":{"context_window_size":200000},"hook_event_name":"Stop",` +
	`"stop_hook_active":false,"last_assistant_message":"waiting for its run","background_tasks":[{"id":"b91z4egae","type":"shell",` +
	`"status":"running","description":"hang","command":"sleep 3000 | cat"}],"session_crons":[]}`

func TestClaudeReadTurnEnd(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		in   string
		want agent.TurnEnd
		fail bool
	}{
		"a background command": {in: stopInput, want: agent.TurnEnd{Commands: []agent.OpenCommand{{ID: "b91z4egae", Line: "sleep 3000 | cat"}}}},
		"nothing open":         {in: `{"hook_event_name":"Stop","background_tasks":[],"session_crons":[]}`},
		"an error of the API":  {in: `{"hook_event_name":"StopFailure","error":"rate_limit"}`},
		"a wake-up":            {in: `{"hook_event_name":"Stop","session_crons":[{"id":"w"}]}`, want: agent.TurnEnd{Waits: true}},
		"a subagent":           {in: `{"hook_event_name":"Stop","background_tasks":[{"id":"a","type":"subagent","status":"running"}]}`, want: agent.TurnEnd{Waits: true}},
		"a command that ended": {in: `{"hook_event_name":"Stop","background_tasks":[{"id":"a","status":"completed","command":"make"}]}`},
		"half a file":          {in: `{"hook_event_name":"St`, fail: true},
		"another input":        {in: `{}`, fail: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := agent.Claude{}.ReadTurnEnd([]byte(tc.in))
			if diff := cmp.Diff(tc.want, got); (err != nil) != tc.fail || diff != "" {
				t.Fatalf("error %v, difference %s", err, diff)
			}
		})
	}
}

// The hooks of a turn end write their input to the file, also below a path with a space and a quote.
func TestClaudeTurnHooksWriteTheirInput(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no sh")
	}
	dir := filepath.Join(t.TempDir(), "it's a folder")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "turn.json")
	command, err := agent.Claude{Binary: "claude"}.WithTurnFile(file).(agent.Claude).Command(agent.Spec{SessionID: uuid.NewString(), Message: "go on"})
	if err != nil {
		t.Fatal(err)
	}
	if last := command.Args[len(command.Args)-1]; last != "go on" {
		t.Fatalf("prompt %q", last)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
	}
	for i, a := range command.Args {
		if a == "--settings" {
			if err := json.Unmarshal([]byte(command.Args[i+1]), &settings); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, event := range []string{"Stop", "StopFailure"} {
		if len(settings.Hooks[event]) != 1 || len(settings.Hooks[event][0].Hooks) != 1 || settings.Hooks[event][0].Hooks[0].Type != "command" {
			t.Fatalf("hooks of %s: %+v", event, settings.Hooks[event])
		}
		cmd := exec.CommandContext(t.Context(), "sh", "-c", settings.Hooks[event][0].Hooks[0].Command) //nolint:gosec // the hook under test
		cmd.Stdin = strings.NewReader(event)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != event { //nolint:gosec // a directory of the test
			t.Fatalf("file %q %v", data, err)
		}
	}
}

func TestCodexReadsTheOpenCommands(t *testing.T) {
	t.Parallel()
	read := func(line string) agent.Event { return agent.Codex{}.ReadEvent([]byte(line), time.Now()) }
	got := read(`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"/bin/bash -lc 'sleep 3000'","status":"in_progress"}}`)
	if got.CommandStarted == nil || *got.CommandStarted != (agent.OpenCommand{ID: "item_1", Line: "/bin/bash -lc 'sleep 3000'"}) {
		t.Fatalf("got %+v", got)
	}
	if got := read(`{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"x"}}`); got.CommandEnded != "item_1" {
		t.Fatalf("got %+v", got)
	}
	if got := read(`{"type":"item.started","item":{"id":"item_2","type":"tool_call"}}`); got.CommandStarted != nil {
		t.Fatalf("got %+v", got)
	}
	command, err := agent.Codex{Binary: "codex"}.HeadlessCommand(agent.Spec{Resume: true, AgentSessionID: "t1", Message: "go on"})
	if err != nil || command.Args[len(command.Args)-1] != "go on" {
		t.Fatalf("got %+v %v", command, err)
	}
}

// Codex 0.179.0 returned 524288 bytes from each end of the 1288895-byte
// sequence. The fixture keeps eight and seven bytes around the original marker.
func TestCodexCommandOutput(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("testdata/codex/commands.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	for i, want := range []int64{5, 15} {
		start := agent.Codex{}.ReadEvent([]byte(lines[2*i]), time.Time{})
		end := agent.Codex{}.ReadEvent([]byte(lines[2*i+1]), time.Time{})
		if !end.CommandSucceeded || start.CommandStarted == nil || start.CommandStarted.ID != end.CommandEnded || end.CommandBytes == nil || *end.CommandBytes != want || end.CommandTruncated != (i == 1) {
			t.Errorf("pair %d: %+v", i, end)
		}
	}
	for _, extra := range []string{"", `,"aggregated_output":""`} {
		line := `{"type":"item.completed","item":{"id":"a","type":"command_execution"` + extra + "}}"
		ev := agent.Codex{}.ReadEvent([]byte(line), time.Time{})
		if ev.CommandEnded != "a" || (ev.CommandBytes == nil) != (extra == "") || ev.CommandBytes != nil && *ev.CommandBytes != 0 {
			t.Errorf("output for %s", extra)
		}
	}
}
