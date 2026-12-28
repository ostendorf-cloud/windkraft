// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// TestATokenReadsAndStopsARun calls the server with an API token the way the
// command windkraft does: it lists the runs of a task, reads one with its
// recording as plain text and stops it.
func TestATokenReadsAndStopsARun(t *testing.T) {
	w := newWorld(t, 1)
	w.script(agentEntry{Mode: "hang"})
	task := w.newTask("Read me")
	var run uuid.UUID
	w.eventually("a running run with output", func() bool {
		for _, s := range w.sessions(task.Id) {
			for _, r := range s.Runs {
				if r.State == gen.RunStateRunning && r.RecordingSize > 0 {
					run = r.Id
				}
			}
		}
		return run != uuid.Nil
	})

	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")

	found, err := c.FindTask(t.Context(), "#"+strconv.Itoa(task.Number))
	if err != nil || found.Id != task.Id {
		t.Fatalf("FindTask = %+v, %v", found, err)
	}
	sessions, err := c.ListSessions(t.Context(), windkraftcli.SessionFilter{TaskID: &task.Id, Running: true}, 10)
	if err != nil || len(sessions) != 1 || sessions[0].RunnerId != w.runner.Id {
		t.Fatalf("ListSessions = %+v, %v", sessions, err)
	}
	if p := sessions[0].Projects; len(p) != 1 || p[0].Id != w.project.Id || p[0].Name != w.project.Name {
		t.Errorf("projects of the session = %+v", p)
	}
	runnerID, err := c.RunnerID(t.Context(), w.runner.Name)
	if err != nil || runnerID != w.runner.Id {
		t.Fatalf("RunnerID = %v, %v", runnerID, err)
	}
	session, got, err := c.FindRun(t.Context(), run)
	if err != nil || got.Id != run || session.Id != sessions[0].Id || !windkraftcli.RunActive(got) {
		t.Fatalf("FindRun = %+v, %v", got, err)
	}
	data, size, err := c.GetRunRecording(t.Context(), run, 0)
	if err != nil || size != int64(len(data)) || len(data) == 0 {
		t.Fatalf("GetRunRecording = %d bytes of %d, %v", len(data), size, err)
	}
	if text := windkraftcli.PlainText(data); strings.ContainsAny(text, "\x1b\x07") || !strings.Contains(text, "agent start") && !strings.Contains(text, "mode=hang") {
		t.Errorf("plain recording = %q", text)
	}

	stopped, err := c.StopRun(t.Context(), run)
	if err != nil || stopped.Id != run {
		t.Fatalf("StopRun = %+v, %v", stopped, err)
	}
	w.waitState(task.Id, "needs_attention")
	var problem *windkraftcli.ProblemError
	if _, err := c.StopRun(t.Context(), run); !errors.As(err, &problem) || problem.Status != http.StatusConflict {
		t.Errorf("a second stop: %v", err)
	}
}
