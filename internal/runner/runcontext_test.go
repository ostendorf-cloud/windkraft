// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// The export of the agent holds commands and tool input. Of it only the numbers
// of the requests and the name of the skill leave the runner.
func TestOnlyTheNameOfASkillLeavesTheRunner(t *testing.T) {
	t.Parallel()
	logs := &testutil.LogBuffer{}
	g := newRig(t, withUsage, func(o *runner.Options) {
		o.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	start, fin := runOne(t, g, "mode=ok\nexport=3\n")
	if fin.Context == nil {
		t.Fatalf("frame %+v", fin)
	}
	if diff := cmp.Diff([]string{"skills:go"}, fin.Context.Skills); diff != "" {
		t.Errorf("skills (-want +got):\n%s", diff)
	}
	frame, err := json.Marshal(fin)
	if err != nil {
		t.Fatal(err)
	}
	const marker = "LEAK-MARKER"
	if bytes.Contains(frame, []byte(marker)) {
		t.Errorf("the frame holds the marker: %s", frame)
	}
	if bytes.Contains([]byte(logs.String()), []byte(marker)) {
		t.Errorf("the log holds the marker:\n%s", logs.String())
	}
	dir := mustRunDir(t, g, start)
	for _, name := range []string{"usage.jsonl", "run.json", "finished.json", "output.spool"} {
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a file of the run of the test
		if err != nil && name != "output.spool" {          // the acknowledgment may have removed it
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(marker)) {
			t.Errorf("%s holds the marker: %s", name, data)
		}
	}
}

func TestSkillsOfARun(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, brief string
		usage       bool
		want        []string
	}{
		{"collection off", "mode=ok\nexport=3\n", false, nil},
		{"no reported request", "mode=ok\n", true, nil},
		{"used", "mode=ok\nexport=1\n", true, []string{"skills:go"}},
		{"failed run", "mode=exit1\nexport=1\n", true, []string{"skills:go"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var opts []rigOption
			if tt.usage {
				opts = append(opts, withUsage)
			}
			g := newRig(t, opts...)
			_, fin := runOne(t, g, tt.brief)
			if fin.Context == nil || fin.Context.BriefBytes == nil || *fin.Context.BriefBytes != int64(len(tt.brief)) {
				t.Fatalf("frame %+v", fin)
			}
			if diff := cmp.Diff(tt.want, fin.Context.Skills); diff != "" {
				t.Errorf("skills (-want +got):\n%s", diff)
			}
		})
	}
}

func TestTimedOutRunSendsItsContext(t *testing.T) {
	t.Parallel()
	g := newRig(t, withUsage)
	const brief = "mode=hang\nexport=1\n"
	_, fin := runOne(t, g, brief, func(s *wire.Start) { s.TimeoutSecs = 2 })
	if !fin.TimedOut || fin.Context == nil || fin.Context.BriefBytes == nil {
		t.Fatalf("frame %+v", fin)
	}
}

func TestStoppedRunSendsItsContext(t *testing.T) {
	t.Parallel()
	g := newRig(t, withUsage)
	start := newStart("mode=hang\nexport=1\n")
	g.start()
	g.srv.send(start)
	g.srv.waitFor("the export", func() bool { return bytes.Contains(g.srv.received[start.RunID], []byte("export status=200")) })
	g.srv.send(wire.Stop{Type: wire.TypeStop, RunID: start.RunID})
	fin := g.srv.waitFinished(start.RunID, 1)
	if !fin.Stopped || fin.Context == nil || fin.Context.BriefBytes == nil || len(fin.Context.Skills) != 1 {
		t.Fatalf("frame %+v", fin)
	}
}

func TestRestartSendsTheContextOfTheRun(t *testing.T) {
	t.Parallel()
	g := newRig(t, withUsage)
	taskID, runID := uuid.New(), uuid.New()
	dir, err := g.ws.RunDir(taskID, runID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"run.json": `{"lease":3,"brief_bytes":42,"plugins":[],"skills_collected":true}`,
		"usage.jsonl": `{"request_id":"req_1","model":"m","occurred_at":"2026-12-24T10:00:00Z"}` + "\n" +
			`{"skill":"b"}` + "\n" + `{"skill":"a"}` + "\n" + `{"skill":"b"}` + "\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g.start()
	fin := g.srv.waitFinished(runID, 1)
	size := int64(42)
	want := &wire.RunContext{BriefBytes: &size, Plugins: []wire.RunPlugin{}, Skills: []string{"a", "b"}}
	if diff := cmp.Diff(want, fin.Context); diff != "" {
		t.Errorf("context (-want +got):\n%s", diff)
	}
}

func TestRunThatFailsBeforeTheBriefSendsNoContext(t *testing.T) {
	t.Parallel()
	g := newRig(t, withUsage)
	_, fin := runOne(t, g, "mode=ok\n", func(s *wire.Start) { s.TimeoutSecs = -1 })
	if fin.Error == nil || fin.Context != nil {
		t.Fatalf("frame %+v", fin)
	}
}
