// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func newTestRun(t *testing.T, limit int64) *run {
	t.Helper()
	u := newRun(uuid.New(), uuid.New(), uuid.New(), 1, limit, slog.New(slog.DiscardHandler))
	if err := u.setDir(filepath.Join(t.TempDir(), "run")); err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAppendOutputLimit(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 10)
	if err := u.appendOutput([]byte("12345678"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := u.appendOutput([]byte("abc"), time.Now()); err == nil {
		t.Fatal("output above the limit accepted")
	}
	if u.outputSize() != 8 || !u.stopRequested() || u.stopReason() != stopOutput || u.outputFailure() == "" {
		t.Fatalf("size %d, stop %v, failure %q", u.outputSize(), u.stopRequested(), u.outputFailure())
	}
	// Later bytes are dropped and the offsets stay.
	if err := u.appendOutput([]byte("z"), time.Now()); err != nil || u.outputSize() != 8 {
		t.Fatalf("size %d, %v", u.outputSize(), err)
	}
	data, err := os.ReadFile(u.spoolPath())
	if err != nil || string(data) != "12345678" {
		t.Fatalf("spool %q %v", data, err)
	}
}

func TestAppendOutputWriteFailure(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 1<<20)
	if err := u.appendOutput([]byte("abc"), time.Now()); err != nil {
		t.Fatal(err)
	}
	// A spool that cannot be written: replace it with a read-only handle.
	ro, err := os.Open(u.spoolPath())
	if err != nil {
		t.Fatal(err)
	}
	u.mu.Lock()
	_ = u.spool.Close()
	u.spool = ro
	u.mu.Unlock()

	if err := u.appendOutput([]byte("def"), time.Now()); err == nil {
		t.Fatal("a failed write was not reported")
	}
	if u.outputSize() != 3 || u.stopReason() != stopOutput {
		t.Fatalf("size %d, reason %v: the size must not move and the run must stop", u.outputSize(), u.stopReason())
	}
	if !strings.Contains(u.outputFailure(), "could not be stored") {
		t.Fatalf("failure %q", u.outputFailure())
	}
}

func TestFinishNeverLeavesARunUnreported(t *testing.T) {
	t.Parallel()
	u := newTestRun(t, 1<<20)
	huge := strings.Repeat("\x00", wire.MaxResultSize) // every byte becomes six in JSON
	u.finish(wire.Finished{Result: &huge})
	size, fin, _, _ := u.snapshot()
	if fin == nil || fin.Result != nil || fin.Error == nil || !strings.Contains(*fin.Error, "cannot be sent") {
		t.Fatalf("got %+v", fin)
	}
	if size != 0 {
		t.Fatal("size")
	}
	if _, err := wire.Marshal(fin); err != nil {
		t.Fatalf("the stored frame does not encode: %v", err)
	}
}

func TestHeartbeatIntervalIsClamped(t *testing.T) {
	t.Parallel()
	for in, want := range map[int]time.Duration{-5: time.Second, 0: time.Second, 1: time.Second, 15: 15 * time.Second, 300: 300 * time.Second, 100000: 300 * time.Second} {
		if got := heartbeatInterval(in); got != want {
			t.Errorf("heartbeatInterval(%d) = %v, want %v", in, got, want)
		}
	}
}
