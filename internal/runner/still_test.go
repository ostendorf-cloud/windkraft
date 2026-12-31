// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package runner_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// fakeTurns is the fake agent as an adapter in a terminal that reports the end of its turns.
type fakeTurns struct {
	fakeAdapter
	turnFile string
}

func (a fakeTurns) Command(spec agent.Spec) (agent.Command, error) {
	command, err := a.fakeAdapter.Command(spec)
	command.Args = append(command.Args, "--turn-file", a.turnFile)
	return command, err
}

func (a fakeTurns) WithTurnFile(file string) agent.Adapter {
	a.turnFile = file
	return a
}

func (fakeTurns) ReadTurnEnd(data []byte) (agent.TurnEnd, error) {
	return agent.Claude{}.ReadTurnEnd(data)
}

func (fakeTurns) EnvFileVar() string { return agent.Claude{}.EnvFileVar() }

// stillTimes are short times. The message test keeps a long time after the message, so a loaded
// host does not end an agent that is about to answer it.
func stillTimes(end time.Duration) rigOption {
	return func(o *runner.Options) {
		o.StillSample, o.StillLimit, o.StillEnd = 500*time.Millisecond, 2*time.Second, end
	}
}

func stillRig(t *testing.T, opts ...rigOption) (*rig, *testutil.LogBuffer) {
	t.Helper()
	logs := &testutil.LogBuffer{}
	g := newRig(t, append([]rigOption{func(o *runner.Options) {
		o.Adapters = []agent.Adapter{fakeTurns{fakeAdapter: fakeAdapter{bin: testutil.BuildTool(t, "fakeagent")}}}
		o.Logger = slogText(logs)
	}}, opts...)...)
	return g, logs
}

func errorOf(fin wire.Finished) string {
	if fin.Error == nil {
		return ""
	}
	return *fin.Error
}

func messages(g *rig, start wire.Start) int {
	return strings.Count(g.srv.output(start.RunID), "agent got message ")
}

func TestAnAgentThatStandsStillIsToldAndThenEnded(t *testing.T) {
	t.Parallel()
	g, logs := stillRig(t, stillTimes(time.Second))
	start, fin := runOne(t, g, "mode=still\nchild=cat\n")
	why := errorOf(fin)
	if fin.Result != nil || fin.TimedOut || !strings.Contains(why, "the agent stood still since ") ||
		!strings.Contains(why, "did not go on after a message: `cat` never ended") {
		t.Fatalf("got %+v error %q", fin, why)
	}
	if n := messages(g, start); n != 1 {
		t.Fatalf("%d messages:\n%s", n, g.srv.output(start.RunID))
	}
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "stands still") && (!strings.Contains(line, "run_id=") || strings.Contains(line, "cat")) {
			t.Errorf("log line %q", line)
		}
	}
}

func TestAnAgentThatGoesOnAfterTheMessageSucceeds(t *testing.T) {
	t.Parallel()
	g, _ := stillRig(t, stillTimes(30*time.Second))
	start, fin := runOne(t, g, "mode=still\nchild=cat\nafter=recover\n")
	if fin.Error != nil || fin.Result == nil || !strings.Contains(*fin.Result, "recovered after 1 messages") || messages(g, start) != 1 {
		t.Fatalf("got %+v error %q", fin, errorOf(fin))
	}
}

func TestASecondStandstillWithAnotherCommandGetsItsOwnMessage(t *testing.T) {
	t.Parallel()
	g, _ := stillRig(t, stillTimes(30*time.Second))
	_, fin := runOne(t, g, "mode=still\nchild=cat\nafter=again\n")
	if fin.Error != nil || fin.Result == nil || !strings.Contains(*fin.Result, "recovered after 2 messages") {
		t.Fatalf("got %+v error %q", fin, errorOf(fin))
	}
}

func TestATurnThatEndedWithoutACommandAndAResultIsEnded(t *testing.T) {
	t.Parallel()
	g, _ := stillRig(t, stillTimes(time.Second))
	start, fin := runOne(t, g, "mode=still\n")
	why := errorOf(fin)
	if !strings.HasSuffix(why, "did not go on after a message") || messages(g, start) != 1 {
		t.Fatalf("error %q, output:\n%s", why, g.srv.output(start.RunID))
	}
}

// Each of these agents waits longer than the times of the standstill and then writes its result.
func TestAnAgentThatDoesNotStandStillIsLeftAlone(t *testing.T) {
	t.Parallel()
	for name, brief := range map[string]string{
		"its command uses processor time":    "child=while :; do :; done\n",
		"its command writes its output file": `child=d="$TMPDIR/claude-1/p/s/tasks"; mkdir -p "$d"; while :; do echo x >>"$d/c1.output"; sleep 0.1; done` + "\n",
		"it wakes itself up":                 "child=cat\nturn=" + `{"hook_event_name":"Stop","session_crons":[{"id":"w"}]}` + "\n",
		"a subagent runs":                    "child=cat\nturn=" + `{"hook_event_name":"Stop","background_tasks":[{"id":"a","type":"subagent","status":"running"}]}` + "\n",
		"it wrote no turn file":              "child=cat\nturn=none\n",
		"the turn file is broken":            "child=cat\nturn={\n",
		"the turn file is a link":            "child=cat\nturn=link\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, logs := stillRig(t, stillTimes(time.Second))
			start, fin := runOne(t, g, "mode=still\nfinish=5s\n"+brief)
			if fin.Error != nil || fin.Result == nil || !strings.Contains(*fin.Result, "finished") {
				t.Fatalf("got %+v error %q", fin, errorOf(fin))
			}
			if messages(g, start) != 0 || strings.Contains(logs.String(), "stands still") {
				t.Fatalf("the agent was told:\n%s", logs.String())
			}
		})
	}
}

// The sample runs in the loop that also ends the run at its time limit.
func TestTheTimeLimitEndsARunWithAPipeInTheWayOfTheSample(t *testing.T) {
	t.Parallel()
	g, _ := stillRig(t, stillTimes(time.Second), func(o *runner.Options) { o.StillLimit = time.Hour })
	made := filepath.Join(t.TempDir(), "made")
	_, fin := runOne(t, g, "mode=still\nchild=mkfifo \"$TMPDIR/claude-1\" && touch '"+made+"' && exec cat\n",
		func(s *wire.Start) { s.TimeoutSecs = 5 })
	if _, err := os.Stat(made); err != nil || !fin.TimedOut {
		t.Fatalf("got %+v error %q, the pipe: %v", fin, errorOf(fin), err)
	}
}

func TestTheWorkOfAnAgentThatStoodStillStaysForTheNextRun(t *testing.T) {
	t.Parallel()
	g, _ := stillRig(t, stillTimes(time.Second))
	start, fin := runOne(t, g, "mode=still\nchild=echo half >uncommitted.txt; cat\n")
	if errorOf(fin) == "" {
		t.Fatalf("got %+v", fin)
	}
	next := newStart("mode=ok\n", func(s *wire.Start) { s.TaskID, s.SessionID = start.TaskID, start.SessionID })
	g.srv.send(next)
	g.srv.waitFinished(next.RunID, 1)
	dir, err := g.ws.TaskDir(start.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "worktree", "uncommitted.txt")) //nolint:gosec // a directory of the test
	if err != nil || string(data) != "half\n" {
		t.Fatalf("the file is gone: %q %v", data, err)
	}
}

func TestASecretInTheCommandIsReplacedInTheReason(t *testing.T) {
	t.Parallel()
	g, _ := stillRig(t, stillTimes(time.Second))
	const token = "read-token-of-this-run-0123456789" //nolint:gosec // no real token
	_, fin := runOne(t, g, "mode=still\nchild=cat; : "+token+"\n", func(s *wire.Start) { s.ReadToken = token })
	if why := errorOf(fin); !strings.Contains(why, "`cat; : ") || strings.Contains(why, token) {
		t.Fatalf("error %q", why)
	}
}

// The marker and the processor time of the processes in a box are readable from outside, and the
// turn file arrives.
func TestAnAgentThatStandsStillInABoxIsNoticed(t *testing.T) {
	box := realBox(t)
	g, _ := stillRig(t, stillTimes(time.Second), func(o *runner.Options) { o.Boundary = box })
	start, fin := runOne(t, g, "mode=still\nchild=cat\n")
	if why := errorOf(fin); !strings.Contains(why, "`cat` never ended") || messages(g, start) != 1 {
		t.Fatalf("error %q, output:\n%s", why, g.srv.output(start.RunID))
	}
}

func headlessStillRig(t *testing.T) (*rig, *testutil.LogBuffer) {
	t.Helper()
	logs := &testutil.LogBuffer{}
	g := newRig(t, stillTimes(time.Second), func(o *runner.Options) {
		o.Adapters = []agent.Adapter{fakeHeadless{fakeAdapter{bin: testutil.BuildTool(t, "fakeagent")}}}
		o.Usage, o.Logger = true, slogText(logs)
	})
	return g, logs
}

func TestAHeadlessAgentThatStandsStillIsStartedAgainWithAMessage(t *testing.T) {
	t.Parallel()
	g, logs := headlessStillRig(t)
	start, fin := runOne(t, g, "mode=still_headless\nchild=cat\nafter=recover\nevents=session:thread-1,total:100:20\n")
	if fin.Error != nil || fin.Result == nil || !strings.Contains(*fin.Result, "resumed") {
		t.Fatalf("got %+v error %q", fin, errorOf(fin))
	}
	out := g.srv.output(start.RunID)
	if !strings.Contains(out, "--agent-session thread-1 --resume=true --message ") || !strings.Contains(out, "`cat`") ||
		strings.Count(out, "agent start mode=still_headless") != 2 {
		t.Fatalf("output:\n%s", out)
	}
	// The totals of the session count once.
	if fin.Usage == nil || fin.Usage.InputTokens != 180 || fin.Usage.OutputTokens != 35 {
		t.Fatalf("usage %+v", fin.Usage)
	}
	// The second start gets what is left of the minute.
	_, left, ok := strings.Cut(logs.String(), "seconds_left=")
	seconds := json.Number(strings.Fields(left + " x")[0])
	if n, err := seconds.Int64(); !ok || err != nil || n < 1 || n > 58 {
		t.Fatalf("seconds left %q", seconds)
	}
	g.srv.waitFor("one started frame", func() bool { return g.srv.started[start.RunID] == 1 })
}

func TestAHeadlessAgentThatStandsStillAgainIsEnded(t *testing.T) {
	t.Parallel()
	g, _ := headlessStillRig(t)
	start, fin := runOne(t, g, "mode=still_headless\nchild=cat\nevents=session:thread-1\n")
	if why := errorOf(fin); !strings.Contains(why, "did not go on after a message: `cat` never ended") {
		t.Fatalf("got %+v error %q", fin, why)
	}
	if n := strings.Count(g.srv.output(start.RunID), "agent start mode=still_headless"); n != 2 {
		t.Fatalf("%d starts", n)
	}
}

func TestAHeadlessAgentWithoutASessionIsEndedAtOnce(t *testing.T) {
	t.Parallel()
	g, _ := headlessStillRig(t)
	start, fin := runOne(t, g, "mode=still_headless\nchild=cat\n")
	if why := errorOf(fin); !strings.Contains(why, "its session cannot be resumed: `cat` never ended") {
		t.Fatalf("got %+v error %q", fin, why)
	}
	if n := strings.Count(g.srv.output(start.RunID), "agent start mode=still_headless"); n != 1 {
		t.Fatalf("%d starts", n)
	}
}

// A model can think for long: an open turn without an open command is left alone.
func TestAHeadlessAgentWithoutAnOpenCommandIsLeftAlone(t *testing.T) {
	t.Parallel()
	g, logs := headlessStillRig(t)
	_, fin := runOne(t, g, "mode=still_headless\nfinish=5s\nevents=session:thread-1\n")
	if fin.Error != nil || fin.Result == nil || strings.Contains(logs.String(), "stands still") {
		t.Fatalf("got %+v error %q", fin, errorOf(fin))
	}
}
