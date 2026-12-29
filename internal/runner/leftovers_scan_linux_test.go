// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestEndLeftoversFindsAProcessThatExecs(t *testing.T) {
	t.Parallel()
	script := filepath.Join(t.TempDir(), "chain.sh")
	// Repeated execs widen the window in which /proc cannot show the run marker.
	if err := os.WriteFile(script, []byte(`n=$1; [ "$n" -eq 0 ] && exec sleep 60; exec sh "$0" $((n - 1))`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &Runner{o: Options{TermGrace: 200 * time.Millisecond}}
	log := slog.New(slog.DiscardHandler)
	missed := 0
	for range 25 {
		id := uuid.New()
		cmd := exec.CommandContext(t.Context(), "sh", script, "30") //nolint:gosec // a script of the test
		cmd.Env = append(os.Environ(), agent.EnvRunMarker+"="+id.String())
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		r.endLeftovers(log, id)
		// Until Wait reaps it, an exited child is visible as a zombie.
		p, ok := readStat(filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid)))
		if ok && p.state != 'Z' {
			missed++
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	if missed > 0 {
		t.Errorf("%d of 25 processes survived leftover cleanup", missed)
	}
}
