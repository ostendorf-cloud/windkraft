// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package runner_test

import (
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// logBuffer collects the log lines of a runner.
type logBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func slogText(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// leftoverRig is a rig with a log buffer, a directory for the fake agent and a queue of one start.
func leftoverRig(t *testing.T, mode string) (*rig, *logBuffer, string) {
	t.Helper()
	dir := t.TempDir()
	queue := mustJSON([]map[string]string{{"mode": mode}})
	if err := os.WriteFile(filepath.Join(dir, "queue.json"), []byte(queue), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_AGENT_DIR", dir)
	logs := &logBuffer{}
	g := newRig(t, func(o *runner.Options) { o.Logger = slogText(logs) })
	return g, logs, dir
}

// alive tells whether a process runs. A zombie is gone.
func alive(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	text := string(data)
	fields := strings.Fields(text[strings.LastIndexByte(text, ')')+1:])
	return len(fields) > 0 && fields[0] != "Z"
}

// startLinger starts the fake agent as a process of its own session that carries the marker of a run.
// The test ends it when it ends, also when it fails.
func startLinger(t *testing.T, runID uuid.UUID, ignoreTerm bool) int {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), testutil.BuildTool(t, "fakeagent"), "linger") //nolint:gosec // the fake agent of the test
	cmd.Env = append(os.Environ(), agent.EnvRunMarker+"="+runID.String())
	if ignoreTerm {
		cmd.Env = append(cmd.Env, "FAKE_LINGER_IGNORE_TERM=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		_ = cmd.Wait()
	})
	return pid
}

// leftoverPID reads the PID the fake agent wrote and ends that process when the test ends.
func leftoverPID(t *testing.T, dir string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "leftover.pid")) //nolint:gosec // a directory of the test
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// pidLines returns the lines of the log that carry the field pid=<pid> as a
// whole field, so pid=12 does not match pid=123.
func pidLines(log string, pid int) []string {
	field := "pid=" + strconv.Itoa(pid)
	var out []string
	for _, line := range strings.Split(log, "\n") {
		for _, f := range strings.Fields(line) {
			if f == field {
				out = append(out, line)
				break
			}
		}
	}
	return out
}

func TestLeftoverOfARunEndsWithItsResult(t *testing.T) {
	g, logs, dir := leftoverRig(t, "detach")
	other := startLinger(t, uuid.New(), false)
	_, fin := runOne(t, g, "mode=ok\n")
	if fin.Result == nil || fin.Error != nil {
		t.Fatalf("finished = %+v", fin)
	}
	pid := leftoverPID(t, dir)
	if alive(pid) {
		t.Errorf("the process %d the run left behind still lives", pid)
	}
	if !alive(other) {
		t.Errorf("the process %d of another run was ended", other)
	}
	log := logs.String()
	lines := pidLines(log, pid)
	if len(lines) != 1 {
		t.Fatalf("want one log line for pid %d, got %d:\n%s", pid, len(lines), log)
	}
	for _, want := range []string{"ended a process the run left behind", "name=fakeagent", "age=", "signal=SIGTERM"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("the line of pid %d lacks %q:\n%s", pid, want, log)
		}
	}
	if len(pidLines(log, other)) != 0 {
		t.Errorf("the log names the process of another run:\n%s", log)
	}
}

func TestLeftoverThatIgnoresSIGTERMEndsWithSIGKILL(t *testing.T) {
	t.Setenv("FAKE_LINGER_IGNORE_TERM", "1")
	g, logs, dir := leftoverRig(t, "detach")
	_, fin := runOne(t, g, "mode=ok\n")
	if fin.Result == nil {
		t.Fatalf("finished = %+v", fin)
	}
	pid := leftoverPID(t, dir)
	if alive(pid) {
		t.Errorf("the process %d survived", pid)
	}
	log := logs.String()
	lines := pidLines(log, pid)
	if len(lines) != 1 {
		t.Fatalf("want one log line for pid %d, got %d:\n%s", pid, len(lines), log)
	}
	if !strings.Contains(lines[0], "name=fakeagent") || !strings.Contains(lines[0], "signal=SIGKILL") || strings.Contains(lines[0], "signal=SIGTERM") {
		t.Errorf("the line of pid %d must say SIGKILL only:\n%s", pid, log)
	}
}

func TestLeftoverEndsAfterAStopAndATimeout(t *testing.T) {
	tests := []struct {
		name  string
		mode  string
		start func(t *testing.T, g *rig, dir string) (uuid.UUID, int)
		want  func(t *testing.T, f wire.Finished)
	}{
		{
			name: "stop", mode: "detach_hang",
			start: func(t *testing.T, g *rig, dir string) (uuid.UUID, int) {
				t.Helper()
				start := newStart("mode=ok\n")
				g.srv.send(start)
				g.srv.waitFor("the leftover", func() bool {
					_, err := os.Stat(filepath.Join(dir, "leftover.pid"))
					return err == nil && g.srv.started[start.RunID] == 1
				})
				pid := leftoverPID(t, dir)
				g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: start.RunID})
				return start.RunID, pid
			},
			want: func(t *testing.T, f wire.Finished) {
				if !f.Stopped {
					t.Errorf("finished = %+v", f)
				}
			},
		},
		{
			name: "timeout", mode: "hang",
			start: func(t *testing.T, g *rig, _ string) (uuid.UUID, int) {
				t.Helper()
				start := newStart("mode=ok\n", func(s *wire.Start) { s.TimeoutSecs = 1 })
				// The deadline tests cleanup, independently of how soon the agent is scheduled.
				pid := startLinger(t, start.RunID, false)
				g.srv.send(start)
				return start.RunID, pid
			},
			want: func(t *testing.T, f wire.Finished) {
				if !f.TimedOut {
					t.Errorf("finished = %+v", f)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, logs, dir := leftoverRig(t, tt.mode)
			g.start()
			runID, pid := tt.start(t, g, dir)
			tt.want(t, g.srv.waitFinished(runID, 1))
			if alive(pid) {
				t.Errorf("the process %d the run left behind still lives", pid)
			}
			log := logs.String()
			lines := pidLines(log, pid)
			if len(lines) != 1 || !strings.Contains(lines[0], "ended a process the run left behind") {
				t.Errorf("want one line for pid %d with the message:\n%s", pid, log)
			}
		})
	}
}

func TestLeftoverOfARunBeforeARestartEnds(t *testing.T) {
	t.Parallel()
	g := newRig(t)
	runID := uuid.New()
	if _, err := g.ws.PrepareScratch(uuid.New(), runID, "brief"); err != nil {
		t.Fatal(err)
	}
	mine := startLinger(t, runID, false)
	unknown := startLinger(t, uuid.New(), false)
	g.start()
	g.srv.waitFinished(runID, 1)
	if alive(mine) {
		t.Errorf("the process %d of the recovered run still lives", mine)
	}
	if !alive(unknown) {
		t.Errorf("the process %d of an ID that is not in the work directory was ended", unknown)
	}
}
