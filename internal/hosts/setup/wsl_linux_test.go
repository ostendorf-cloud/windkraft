// SPDX-License-Identifier: Elastic-2.0

//go:build linux

package setup_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// The check for a restart of WSL runs with a real shell. PID 1 started 5000 seconds after a boot
// at the second 1 000 000, and its name holds spaces and brackets.
func TestWSLRestartCheck(t *testing.T) {
	ticks, err := exec.CommandContext(t.Context(), "getconf", "CLK_TCK").Output()
	if err != nil {
		t.Fatal(err)
	}
	perSecond, err := strconv.Atoi(strings.TrimSpace(string(ticks)))
	if err != nil {
		t.Fatal(err)
	}
	const boot, after = 1_000_000, 5000
	proc := t.TempDir()
	if err := os.Mkdir(filepath.Join(proc, "1"), 0o700); err != nil {
		t.Fatal(err)
	}
	stat := "1 (a ) name) S " + strings.Repeat("0 ", 18) + strconv.Itoa(after*perSecond) + " 0 0\n"
	for file, content := range map[string]string{"stat": "cpu 1 2 3\nbtime " + strconv.Itoa(boot) + "\n", "1/stat": stat} {
		if err := os.WriteFile(filepath.Join(proc, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name    string
		changed int64
		stale   bool
	}{
		{name: "changed before the start", changed: boot + after - 1},
		// The time of /proc/1 would be later than this change and let it pass.
		{name: "changed just after the start", changed: boot + after + 1, stale: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := filepath.Join(t.TempDir(), "wsl.conf")
			if err := os.WriteFile(config, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(config, time.Unix(tt.changed, 0), time.Unix(tt.changed, 0)); err != nil {
				t.Fatal(err)
			}
			out, err := exec.CommandContext(t.Context(), "sh", "-c", setup.WSLStaleScript(config, proc)).CombinedOutput() //nolint:gosec // The script of the setup on files of the test.
			if (err != nil) != tt.stale {
				t.Fatalf("stale = %v, want %v: %s", err != nil, tt.stale, out)
			}
		})
	}
	// On the real /proc, a file written now is younger than PID 1.
	config := filepath.Join(t.TempDir(), "wsl.conf")
	if err := os.WriteFile(config, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(config, later, later); err != nil {
		t.Fatal(err)
	}
	if exec.CommandContext(t.Context(), "sh", "-c", setup.WSLStaleScript(config, "/proc")).Run() == nil { //nolint:gosec // As above.
		t.Fatal("a file younger than PID 1 passed")
	}
}
