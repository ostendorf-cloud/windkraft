// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// fakeHeadless is the fake agent as an adapter that runs without a terminal. It
// reads the event lines the fake agent prints for the "events=" line of the brief.
type fakeHeadless struct{ fakeAdapter }

func (fakeHeadless) ResumeWith(id string) bool { return id != "" && !strings.ContainsAny(id, " /") }

func (a fakeHeadless) HeadlessCommand(spec agent.Spec) (agent.Command, error) {
	args := []string{"--model", spec.Model, "--agent-session", spec.AgentSessionID, fmt.Sprintf("--resume=%v", spec.Resume)}
	if spec.Message != "" {
		args = append(args, "--message", spec.Message)
	}
	return agent.Command{Path: a.bin, Args: args}, nil
}

func (fakeHeadless) ReadEvent(line []byte, now time.Time) agent.Event {
	var e struct {
		Fake, ID, Reason, Command string
		In, Out                   int64
	}
	if json.Unmarshal(line, &e) != nil {
		return agent.Event{}
	}
	switch e.Fake {
	case "session":
		return agent.Event{SessionID: e.ID}
	case "open":
		return agent.Event{CommandStarted: &agent.OpenCommand{ID: e.ID, Line: e.Command}}
	case "final":
		return agent.Event{Final: true}
	case "failure":
		return agent.Event{Failure: e.Reason}
	case "limit":
		until := limitReset
		return agent.Event{Final: true, Failure: e.Reason, UsageLimit: agent.UsageLimit{Hit: true, Until: &until}}
	case "total":
		return agent.Event{UsageTotal: true, Usage: []usage.Event{{RequestID: fmt.Sprint(now.UnixNano()), InputTokens: e.In, OutputTokens: e.Out, OccurredAt: now}}}
	case "usage":
		return agent.Event{Usage: []usage.Event{{RequestID: fmt.Sprint(now.UnixNano()), InputTokens: e.In, OutputTokens: e.Out, OccurredAt: now}}}
	}
	return agent.Event{}
}

// limitReset is the reset time of the event "limit" of the fake agent.
var limitReset = time.Date(2027, 1, 5, 15, 45, 0, 0, time.UTC)

func headlessRig(t *testing.T) *rig {
	t.Helper()
	return newRig(t, func(o *runner.Options) {
		o.Adapters = []agent.Adapter{fakeHeadless{fakeAdapter{bin: testutil.BuildTool(t, "fakeagent")}}}
		o.Usage = true
	})
}

func TestHeadlessRunWithAValidResultIsDone(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	start, fin := runOne(t, g, "mode=ok\nevents=session:thread-1,usage,final\n")
	if fin.Error != nil || fin.Result == nil || !strings.Contains(*fin.Result, "all good") {
		t.Fatalf("got %+v", fin)
	}
	if fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("exit code %v", fin.ExitCode)
	}
	// The output of the program is in the spool, line by line.
	if out := g.srv.output(start.RunID); !strings.Contains(out, "agent start mode=ok\r\n") || !strings.Contains(out, `"fake":"session"`) {
		t.Fatalf("output:\n%s", out)
	}
	if fin.Usage == nil || fin.Usage.Requests != 1 || fin.Usage.InputTokens != 120 || fin.Usage.OutputTokens != 30 {
		t.Fatalf("usage %+v", fin.Usage)
	}
	if len(fin.Usage.Events) != 1 || fin.Usage.Events[0].Model != "sonnet" {
		t.Fatalf("the model of the start is missing in %+v", fin.Usage.Events)
	}
	if id, ok := g.ws.StoredAgentSession(start.TaskID, start.SessionID); !ok || id != "thread-1" {
		t.Fatalf("stored session %q %v", id, ok)
	}
}

func TestHeadlessStandardInputIsClosed(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	_, fin := runOne(t, g, "mode=stdin_eof\n")
	if fin.Error != nil || fin.Result == nil || !strings.Contains(*fin.Result, "stdin was closed") {
		t.Fatalf("got %+v error %v", fin, fin.Error)
	}
}

func TestHeadlessExitZeroWithoutAResultFails(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	_, fin := runOne(t, g, "mode=noresult\nevents=final\n")
	if fin.Result != nil || fin.Error == nil || fin.TimedOut {
		t.Fatalf("got %+v", fin)
	}
	if fin.ExitCode == nil || *fin.ExitCode != 0 {
		t.Fatalf("exit code %v", fin.ExitCode)
	}
}

func TestHeadlessExitWithAnErrorNamesTheReason(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	_, fin := runOne(t, g, "mode=stderr_exit1\n")
	if fin.Result != nil || fin.Error == nil || !strings.Contains(*fin.Error, "exit code 1") || !strings.Contains(*fin.Error, "Not logged in") {
		t.Fatalf("got %+v error %v", fin, fin.Error)
	}
}

func TestHeadlessFinalEventWithoutExitEndsTheProgramAfterTheSettleTime(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	began := time.Now()
	_, fin := runOne(t, g, "mode=hang\nevents=final\n")
	if fin.TimedOut || fin.Stopped || fin.Result != nil || fin.Error == nil {
		t.Fatalf("got %+v", fin)
	}
	if fin.ExitCode == nil || *fin.ExitCode != 143 {
		t.Fatalf("exit code %v", fin.ExitCode)
	}
	if time.Since(began) > 30*time.Second {
		t.Fatal("the program ended by the timeout and not after the final event")
	}
}

func TestHeadlessFinalEventWaitsForTheResultFile(t *testing.T) {
	t.Parallel()
	// The final event comes 500 ms before the file. The settle time leaves a loaded host time to write it.
	g := newRig(t, func(o *runner.Options) {
		o.Adapters = []agent.Adapter{fakeHeadless{fakeAdapter{bin: testutil.BuildTool(t, "fakeagent")}}}
		o.Settle = 5 * time.Second
	})
	_, fin := runOne(t, g, "mode=result_hang\nwork=500ms\nevents=early_final\n")
	if fin.Error != nil || fin.Result == nil || !strings.Contains(*fin.Result, "written, then idle") {
		t.Fatalf("got %+v error %v", fin, fin.Error)
	}
}

// The fake agent ends its turn after its work, as a real one does. Work that takes longer than the
// settle time, as on a loaded host, neither ends the run early nor starts a resumed one twice.
func TestHeadlessWorkLongerThanTheSettleTimeIsNoEndOfTheTurn(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	first, fin := runOne(t, g, "mode=ok\nwork=1200ms\nevents=session:thread-8,total:100:20,final\n")
	if fin.Error != nil || fin.Result == nil {
		t.Fatalf("first run: %+v error %v", fin, fin.Error)
	}
	second := newStart("mode=ok\nwork=1200ms\nevents=session:thread-8,total:180:35,final\n", func(s *wire.Start) {
		s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true
	})
	g.srv.send(second)
	fin = g.srv.waitFinished(second.RunID, 1)
	if fin.Error != nil || fin.Result == nil || fin.Usage == nil || fin.Usage.Requests != 1 || fin.Usage.InputTokens != 80 || fin.Usage.OutputTokens != 15 {
		t.Fatalf("resumed run: %+v usage %+v error %v", fin, fin.Usage, fin.Error)
	}
	if out := g.srv.output(second.RunID); strings.Count(out, "agent start mode=ok") != 1 {
		t.Fatalf("the agent started more than once:\n%s", out)
	}
}

func TestHeadlessFailureEventFailsTheRunAtOnce(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	began := time.Now()
	_, fin := runOne(t, g, "mode=hang\nevents=failure:tool bash was denied\n")
	if fin.Result != nil || fin.TimedOut || fin.Error == nil || !strings.Contains(*fin.Error, "tool bash was denied") {
		t.Fatalf("got %+v error %v", fin, fin.Error)
	}
	if time.Since(began) > 30*time.Second {
		t.Fatal("the run waited for the timeout")
	}
}

// Codex reports a spent quota as a failed turn: the run keeps the message and
// reports the limit, so that the account pauses.
func TestHeadlessFailureWithAUsageLimitReportsTheLimit(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"hang", "noresult"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			g := headlessRig(t)
			_, fin := runOne(t, g, "mode="+mode+"\nevents=limit:the quota is spent\n")
			if !fin.UsageLimit || fin.UsageLimitUtil == nil || !fin.UsageLimitUtil.Equal(limitReset) {
				t.Fatalf("got %+v", fin)
			}
			if fin.Result != nil || fin.TimedOut || fin.Error == nil || !strings.Contains(*fin.Error, "the quota is spent") {
				t.Fatalf("got %+v error %v", fin, fin.Error)
			}
		})
	}
}

func TestHeadlessHangEndsWithTheTimeout(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	_, fin := runOne(t, g, "mode=hang\n", func(s *wire.Start) { s.TimeoutSecs = 1 })
	if !fin.TimedOut || fin.Result != nil || fin.ExitCode == nil || *fin.ExitCode != 143 {
		t.Fatalf("got %+v", fin)
	}
}

func TestHeadlessStopEndsTheProgram(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	g.start()
	start := newStart("mode=hang\n")
	g.srv.send(start)
	g.srv.waitFor("started and output", func() bool {
		return g.srv.started[start.RunID] == 1 && strings.Contains(string(g.srv.received[start.RunID]), "cwd=")
	})
	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: start.RunID})
	fin := g.srv.waitFinished(start.RunID, 1)
	if !fin.Stopped || fin.TimedOut || fin.Result != nil || fin.ExitCode == nil || *fin.ExitCode != 143 {
		t.Fatalf("got %+v", fin)
	}
}

func TestHeadlessStoredSessionResumes(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	first, fin := runOne(t, g, "mode=noresult\nevents=session:thread-9\n")
	if fin.Error == nil {
		t.Fatal("the run without a result must fail")
	}
	second := newStart("mode=noresult\n", func(s *wire.Start) {
		s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true
	})
	g.srv.send(second)
	g.srv.waitFinished(second.RunID, 1)
	if out := g.srv.output(first.RunID); !strings.Contains(out, "--agent-session  --resume=false") {
		t.Fatalf("the first run is no fresh start:\n%s", out)
	}
	if out := g.srv.output(second.RunID); !strings.Contains(out, "--agent-session thread-9 --resume=true") {
		t.Fatalf("the second run did not resume:\n%s", out)
	}
}

func TestHeadlessRunWithoutAResumeFlagStartsFresh(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	first, _ := runOne(t, g, "mode=noresult\nevents=session:thread-9\n")
	second := newStart("mode=noresult\n", func(s *wire.Start) { s.TaskID, s.SessionID = first.TaskID, first.SessionID })
	g.srv.send(second)
	g.srv.waitFinished(second.RunID, 1)
	if out := g.srv.output(second.RunID); !strings.Contains(out, "--resume=false") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestHeadlessBrokenResumeStartsFresh(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	first, _ := runOne(t, g, "mode=noresult\nevents=session:thread-9\n")
	g.srv.ack(first.RunID)
	gate := filepath.Join(t.TempDir(), "finish")
	second := newStart("mode=resume_fail\ngate="+gate+"\n", func(s *wire.Start) {
		s.Lease = 4
		s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true
	})
	g.srv.send(second)
	g.srv.waitFor("resumed agent started", func() bool { return g.srv.started[second.RunID] == 1 })
	g.srv.dropCurrent()
	g.srv.waitConns(2)
	g.srv.mu.Lock()
	runs := g.srv.conns[1].hello.Runs
	g.srv.mu.Unlock()
	if len(runs) != 1 || runs[0].RunID != second.RunID || runs[0].State != wire.RunRunning ||
		runs[0].Lease != second.Lease || runs[0].UsageEnabled == nil || !*runs[0].UsageEnabled {
		t.Fatalf("reconnected runs = %+v, want lease 4 and usage enabled", runs)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fin := g.srv.waitFinished(second.RunID, 1)
	if fin.Result == nil || !strings.Contains(*fin.Result, "fresh session") || fin.Error != nil {
		t.Fatalf("got %+v error %v", fin, fin.Error)
	}
	out := g.srv.output(second.RunID)
	if !strings.Contains(out, "--resume=true") || !strings.Contains(out, "--resume=false") || !strings.Contains(out, "No conversation found") {
		t.Fatalf("both attempts expected in the output:\n%s", out)
	}
	g.srv.waitFor("one started frame", func() bool { return g.srv.started[second.RunID] == 1 })
}

// The tokens of a thread that the agent counts as a total are reported as the difference to the
// totals of the earlier runs of the session.
func TestHeadlessUsageTotalsAreReportedAsTheDifference(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	first, fin := runOne(t, g, "mode=ok\nevents=session:thread-5,total:100:20,final\n")
	if fin.Usage == nil || fin.Usage.InputTokens != 100 || fin.Usage.OutputTokens != 20 {
		t.Fatalf("first run: %+v", fin.Usage)
	}
	resume := func(brief string) wire.Finished {
		s := newStart(brief, func(s *wire.Start) { s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true })
		g.srv.send(s)
		return g.srv.waitFinished(s.RunID, 1)
	}
	if fin := resume("mode=ok\nevents=session:thread-5,total:180:35,final\n"); fin.Usage == nil || fin.Usage.InputTokens != 80 || fin.Usage.OutputTokens != 15 {
		t.Fatalf("resumed run: %+v", fin.Usage)
	}
	// A total below the kept one is a new start: it counts in full.
	if fin := resume("mode=ok\nevents=session:thread-5,total:50:10,final\n"); fin.Usage == nil || fin.Usage.InputTokens != 50 || fin.Usage.OutputTokens != 10 {
		t.Fatalf("after a reset: %+v", fin.Usage)
	}
}

func TestHeadlessResumeWithoutKnownTotalsReportsNoTokens(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	first, _ := runOne(t, g, "mode=noresult\nevents=session:thread-6\n")
	s := newStart("mode=ok\nevents=session:thread-6,total:900:90,final\n", func(s *wire.Start) {
		s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true
	})
	g.srv.send(s)
	fin := g.srv.waitFinished(s.RunID, 1)
	if fin.Usage != nil {
		t.Fatalf("the total of unknown earlier runs was reported: %+v", fin.Usage)
	}
	// The total is kept, so the next resume reports its own tokens.
	s2 := newStart("mode=ok\nevents=session:thread-6,total:1000:100,final\n", func(s *wire.Start) {
		s.TaskID, s.SessionID, s.Resume = first.TaskID, first.SessionID, true
	})
	g.srv.send(s2)
	if fin := g.srv.waitFinished(s2.RunID, 1); fin.Usage == nil || fin.Usage.InputTokens != 100 || fin.Usage.OutputTokens != 10 {
		t.Fatalf("next resume: %+v", fin.Usage)
	}
}

func TestHeadlessSeveralTurnsOfOneRunAddUp(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	_, fin := runOne(t, g, "mode=ok\nevents=session:thread-7,total:100:20,total:150:30,final\n")
	if fin.Usage == nil || fin.Usage.InputTokens != 150 || fin.Usage.OutputTokens != 30 || fin.Usage.Requests != 2 {
		t.Fatalf("got %+v", fin.Usage)
	}
}

func TestHeadlessRunWithoutAModelReportsItsTokens(t *testing.T) {
	t.Parallel()
	g := headlessRig(t)
	_, fin := runOne(t, g, "mode=ok\nevents=session:thread-1,total:120:30,final\n", func(s *wire.Start) { s.Model = "" })
	if fin.Usage == nil || fin.Usage.Requests != 1 || fin.Usage.InputTokens != 120 || fin.Usage.OutputTokens != 30 || fin.Usage.CostedRequests != 0 {
		t.Fatalf("usage %+v", fin.Usage)
	}
	if len(fin.Usage.Models) != 0 || len(fin.Usage.Events) != 1 || fin.Usage.Events[0].Model != "" || !fin.Usage.Valid() {
		t.Fatalf("usage %+v", fin.Usage)
	}
}

func TestCodexRejectsOnlyFailedStarts(t *testing.T) {
	t.Parallel()
	const diagnostic = "Error: Not logged in. Run `codex login` or set CODEX_API_KEY."
	for name, tc := range map[string]struct {
		body    string
		blocked bool
	}{
		"rejection":       {"echo '" + diagnostic + "' >&2\nexit 1", true},
		"success":         {"echo '" + diagnostic + "' >&2\nexit 0", false},
		"quotation":       {"echo 'task said: " + diagnostic + "' >&2\nexit 1", false},
		"standard output": {"echo '" + diagnostic + "'\nexit 1", false},
		"valid result":    {"echo '{\"outcome\":\"implemented\",\"comment\":\"ok\"}' > \"$WINDKRAFT_RESULT_FILE\"\necho '" + diagnostic + "' >&2\nexit 1", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			program := filepath.Join(t.TempDir(), "codex")
			script := "#!/bin/sh\n[ \"$1\" = exec ] || exit 0\n" + tc.body + "\n"
			if err := os.WriteFile(program, []byte(script), 0o700); err != nil { //nolint:gosec // executable test program
				t.Fatal(err)
			}
			g := newRig(t, func(o *runner.Options) { o.Adapters = []agent.Adapter{agent.Codex{Binary: program}} })
			base := g.ws.Environ
			g.ws.Environ = func() []string { return append(base(), "CODEX_HOME="+dir, "CODEX_API_KEY=") }
			start := func(s *wire.Start) { s.AgentType = gen.Codex }
			_, fin := runOne(t, g, "a task", start)
			if fin.SignedOut != tc.blocked {
				t.Fatal("wrong sign-out disposition")
			}
			if !tc.blocked {
				return
			}
			next := newStart("already dispatched", start)
			g.srv.send(next)
			refused := g.srv.waitFinished(next.RunID, 1)
			g.srv.mu.Lock()
			defer g.srv.mu.Unlock()
			if !refused.SignedOut || g.srv.started[next.RunID] != 0 {
				t.Error("another process started after rejection")
			}
		})
	}
}
