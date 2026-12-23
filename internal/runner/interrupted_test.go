// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// running waits until the agent of a run printed its first line.
func running(g *rig, start wire.Start) {
	g.srv.waitFor("output", func() bool { return strings.Contains(string(g.srv.received[start.RunID]), "cwd=") })
}

func TestAShutdownInterruptsARunAndRefusesItsRepeat(t *testing.T) {
	g := newRig(t, func(o *runner.Options) { o.ShutdownLinger = 3 * time.Second })
	first, _ := runOne(t, g, "mode=ok\n")
	g.srv.ack(first.RunID)

	second := newStart("mode=hang\n")
	second.TaskID = first.TaskID
	g.srv.send(second)
	running(g, second)
	g.cancel()
	fin := g.srv.waitFinished(second.RunID, 1)
	if !fin.Interrupted || fin.Stopped || fin.Result != nil {
		t.Errorf("finished = %+v, want interrupted", fin)
	}
	// The agent of the first run pushed the branch, and this run says so.
	if fin.Pushed == nil || !*fin.Pushed {
		t.Errorf("pushed = %v, want true", fin.Pushed)
	}

	// The server repeats the run at once, on the connection that is closing.
	repeat := newStart("mode=hang\n")
	repeat.TaskID = first.TaskID
	g.srv.send(repeat)
	g.srv.waitFor("the refusal", func() bool { return len(g.srv.refused[repeat.RunID]) == 1 })
}

func TestAShutdownAfterAValidResultIsNoInterruption(t *testing.T) {
	g := newRig(t, func(o *runner.Options) { o.Settle = time.Minute })
	g.start()
	start := newStart("mode=result_hang\n")
	g.srv.send(start)
	running(g, start)
	result := filepath.Join(mustRunDir(t, g, start), "out", "result.json")
	g.srv.waitFor("the started frame", func() bool { return g.srv.started[start.RunID] == 1 })
	deadline := time.Now().Add(20 * time.Second)
	for {
		if st, err := os.Stat(result); err == nil && st.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the agent wrote no result")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	if fin := g.srv.waitFinished(start.RunID, 1); fin.Interrupted || fin.Result == nil {
		t.Errorf("finished = %+v, want the result and no interruption", fin)
	}
}

func TestASecondRunOfATaskWaitsForTheFirst(t *testing.T) {
	g := newRig(t)
	g.start()
	first := newStart("mode=hang\n")
	g.srv.send(first)
	running(g, first)
	second := newStart("mode=noresult\n")
	second.TaskID = first.TaskID
	g.srv.send(second)
	// A run of another task that ends shows that the runner took the second start.
	marker := newStart("mode=noresult\n")
	g.srv.send(marker)
	g.srv.waitFinished(marker.RunID, 1)
	g.srv.mu.Lock()
	early := g.srv.started[second.RunID]
	g.srv.mu.Unlock()
	if early != 0 {
		t.Error("the second run started while the first one ran")
	}

	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: first.RunID})
	g.srv.waitFinished(second.RunID, 1)
	g.srv.mu.Lock()
	defer g.srv.mu.Unlock()
	stopped := slices.Index(g.srv.frames, "finished "+first.RunID.String())
	started := slices.Index(g.srv.frames, "started "+second.RunID.String())
	if stopped < 0 || started < stopped {
		t.Errorf("frames = %v", g.srv.frames)
	}
}
