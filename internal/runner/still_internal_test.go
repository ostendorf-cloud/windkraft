// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// stillStep is a sample a number of minutes after the start, and the answer to it.
type stillStep struct {
	minute   int
	commands string // the IDs, separated by spaces, of the commands of a waiting agent
	busy     bool   // the agent does not wait
	cpu      time.Duration
	unknown  bool
	written  int // the minute of the last output
	file     int64
	want     stillAction
}

func TestStillWatch(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		last  bool
		steps []stillStep
	}{
		"told after the limit, ended after the time of the message": {steps: []stillStep{
			{minute: 0, commands: "a"},
			{minute: 9, commands: "a"},
			{minute: 10, commands: "a", want: stillTell},
			{minute: 14, commands: "a"},
			{minute: 15, commands: "a", want: stillEnd},
		}},
		"output counts": {steps: []stillStep{
			{minute: 0}, {minute: 9, written: 9}, {minute: 18, written: 9}, {minute: 19, written: 9, want: stillTell},
		}},
		"a growing output file counts": {steps: []stillStep{
			{minute: 0, file: 1}, {minute: 9, file: 2}, {minute: 18, file: 2}, {minute: 19, file: 2, want: stillTell},
		}},
		"processor time counts": {steps: []stillStep{
			{minute: 0}, {minute: 10, cpu: 11 * time.Second}, {minute: 19, cpu: 20 * time.Second}, {minute: 20, cpu: 21 * time.Second, want: stillTell},
		}},
		"a process that ended counts": {steps: []stillStep{
			{minute: 0, cpu: time.Minute}, {minute: 10, cpu: time.Second}, {minute: 19, cpu: time.Second},
		}},
		"unknown processor time counts": {steps: []stillStep{
			{minute: 0, unknown: true}, {minute: 30, unknown: true},
		}},
		"an agent that does not wait is left alone": {steps: []stillStep{
			{minute: 0, busy: true}, {minute: 30, busy: true},
		}},
		"another command is a new hang": {steps: []stillStep{
			{minute: 0, commands: "a"},
			{minute: 10, commands: "a", want: stillTell},
			{minute: 15, commands: "b"},
			{minute: 20, commands: "b", want: stillTell},
			{minute: 25, commands: "b", want: stillEnd},
		}},
		"one named command that is left is the same hang": {steps: []stillStep{
			{minute: 0, commands: "a b"}, {minute: 10, commands: "a b", want: stillTell}, {minute: 15, commands: "b c", want: stillEnd},
		}},
		"no command both times is the same hang": {steps: []stillStep{
			{minute: 0}, {minute: 10, want: stillTell}, {minute: 15, want: stillEnd},
		}},
		"the last start ends after the limit": {last: true, steps: []stillStep{
			{minute: 0, commands: "a"}, {minute: 9, commands: "a"}, {minute: 10, commands: "a", want: stillEnd},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := &stillWatch{every: time.Minute, limit: 10 * time.Minute, end: 5 * time.Minute, busy: time.Second, last: tc.last}
			began := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
			for _, step := range tc.steps {
				s := stillSample{
					waiting: !step.busy, cpu: step.cpu, cpuKnown: !step.unknown, files: map[string]int64{"f": step.file},
					written: began.Add(time.Duration(step.written) * time.Minute),
				}
				for _, id := range strings.Fields(step.commands) {
					s.commands = append(s.commands, agent.OpenCommand{ID: id, Line: id})
				}
				if got := w.check(began.Add(time.Duration(step.minute)*time.Minute), s); got != step.want {
					t.Fatalf("minute %d: action %d, want %d", step.minute, got, step.want)
				}
			}
		})
	}
}

func TestStillLinesCannotEndAPaste(t *testing.T) {
	t.Parallel()
	u := newRun(uuid.New(), uuid.New(), uuid.New(), 1, 1<<20, slog.New(slog.DiscardHandler))
	long := strings.Repeat("ä", 300)
	got := stillLines(u, []agent.OpenCommand{{Line: "a\x1b[201~\rb\nc\u009bd"}, {Line: long}, {Line: "3"}, {Line: "4"}})
	want := []string{"`a[201~b cd`", "`" + strings.Repeat("ä", 200) + "…`", "`3`"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

// The environment file empties the input of each command of a real bash, after the file of the host.
func TestTheEnvironmentFileEmptiesTheInputOfACommand(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	tmp := t.TempDir()
	host := filepath.Join(t.TempDir(), "the host's env")
	if err := os.WriteFile(host, []byte("FROM_HOST=yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, adapter, envPath, err := newTurnFiles(tmp, tmp, host, agent.Claude{})
	if err != nil {
		t.Fatal(err)
	}
	if got := adapter.(agent.Claude).TurnFile; got != filepath.Join(tmp, "windkraft", "turn.json") {
		t.Fatalf("turn file %q", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	script := "cat; echo \"$FROM_HOST\"; echo piped | cat; cat <<E\nhere\nE"
	cmd := exec.CommandContext(ctx, bash, "-c", ". \"$1\"; "+script, "bash", envPath) //nolint:gosec // the test builds the line
	// An input that stays open, as the socket a real session can have.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close() }()
	out, err := cmd.Output()
	if err != nil || string(out) != "yes\npiped\nhere\n" {
		t.Fatalf("got %q %v", out, err)
	}
}

func TestAgentEnvReplacesTheEnvironmentFileOfTheHost(t *testing.T) {
	t.Parallel()
	prep := workspace.Prepared{EnvFileVar: "CLAUDE_ENV_FILE", EnvFile: "/tmp/windkraft/env"}
	got := agentEnv([]string{"CLAUDE_ENV_FILE=/host/env"}, envAllow{own: []string{"CLAUDE_*"}}, prep, "", "", uuid.New())
	var found []string
	for _, kv := range got {
		if strings.HasPrefix(kv, "CLAUDE_ENV_FILE=") {
			found = append(found, kv)
		}
	}
	if len(found) != 1 || found[0] != "CLAUDE_ENV_FILE=/tmp/windkraft/env" {
		t.Fatalf("got %q", found)
	}
}
