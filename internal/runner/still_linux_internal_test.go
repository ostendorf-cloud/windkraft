// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package runner

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestProcessorTime(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T, id uuid.UUID, line string) *exec.Cmd {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "sh", "-c", line) //nolint:gosec // a line of the test
		cmd.Env = append(os.Environ(), agent.EnvRunMarker+"="+id.String())
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		return cmd
	}
	// until polls the processor time until ok holds.
	until := func(t *testing.T, id uuid.UUID, ok func(time.Duration, bool) bool) time.Duration {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			got, known := processorTime(id)
			if ok(got, known) {
				return got
			}
			if time.Now().After(deadline) {
				t.Fatalf("processor time %s, known %v", got, known)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	known := func(_ time.Duration, known bool) bool { return known }

	t.Run("a busy process uses more and more", func(t *testing.T) {
		t.Parallel()
		id := uuid.New()
		start(t, id, "while :; do :; done")
		until(t, id, func(d time.Duration, known bool) bool { return known && d >= 200*time.Millisecond })
	})
	t.Run("an idle process uses almost none, and an ended one is unknown", func(t *testing.T) {
		t.Parallel()
		id := uuid.New()
		cmd := start(t, id, "exec sleep 60")
		if got := until(t, id, known); got > 100*time.Millisecond {
			t.Fatalf("sleep used %s", got)
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		until(t, id, func(_ time.Duration, known bool) bool { return !known })
	})
}
