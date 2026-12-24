// SPDX-License-Identifier: Elastic-2.0

package runnerhub

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func readAll(t *testing.T, s *Store, id uuid.UUID, offset int64) string {
	t.Helper()
	rd, n, err := s.Reader(id, offset)
	if err != nil {
		t.Fatalf("Reader: %v", err)
	}
	defer func() { _ = rd.Close() }()
	data, err := io.ReadAll(rd)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if int64(len(data)) != n {
		t.Errorf("Reader promised %d bytes and gave %d", n, len(data))
	}
	return string(data)
}

func TestStoreOffsetsAndDuplicates(t *testing.T) {
	t.Parallel()
	s, err := openStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	id := uuid.New()

	steps := []struct {
		offset int64
		data   string
		size   int64
		gap    bool
	}{
		{0, "hello", 5, false},
		{0, "hello", 5, false},  // A duplicate.
		{3, "lo wor", 9, false}, // Overlaps two bytes.
		{20, "late", 9, true},   // A gap.
		{9, "ld", 11, false},
		{-1, "x", 0, true},
	}
	for _, st := range steps {
		got, err := s.Append(id, 0, st.offset, []byte(st.data))
		if st.gap != errors.Is(err, ErrGap) || (!st.gap && err != nil) {
			t.Fatalf("Append(%d, %q) = %v, gap wanted: %v", st.offset, st.data, err, st.gap)
		}
		if got != st.size {
			t.Errorf("Append(%d, %q) size = %d, want %d", st.offset, st.data, got, st.size)
		}
	}
	if got := readAll(t, s, id, 0); got != "hello world" {
		t.Errorf("recording = %q", got)
	}
	if got := readAll(t, s, id, 6); got != "world" {
		t.Errorf("from offset 6 = %q", got)
	}
	if got := readAll(t, s, id, 11); got != "" {
		t.Errorf("from the end = %q", got)
	}
	if got := readAll(t, s, id, 500); got != "" {
		t.Errorf("beyond the end = %q", got)
	}
	if got := readAll(t, s, uuid.New(), 0); got != "" {
		t.Errorf("unknown run = %q", got)
	}
}

func TestStoreCapCountsAndDropsTheRest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := openStore(dir, 10)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	id := uuid.New()

	if got, err := s.Append(id, 0, 0, []byte("0123456")); err != nil || got != 7 {
		t.Fatalf("first = %d, %v", got, err)
	}
	// Crosses the cap: 3 bytes are kept, 5 are counted and dropped.
	if got, err := s.Append(id, 0, 7, []byte("789ABCDE")); err != nil || got != 15 {
		t.Fatalf("second = %d, %v", got, err)
	}
	if got, err := s.Append(id, 0, 15, []byte("FG")); err != nil || got != 17 {
		t.Fatalf("third = %d, %v", got, err)
	}
	if got := readAll(t, s, id, 0); got != "0123456789" {
		t.Errorf("recording = %q, want the first 10 bytes", got)
	}
	st, err := os.Stat(filepath.Join(dir, recordingDir, FileName(id)))
	if err != nil || st.Size() != 10 {
		t.Errorf("file = %v, %v", st, err)
	}
	// A duplicate beyond the cap is still a duplicate, a gap is still a gap.
	if got, err := s.Append(id, 0, 12, []byte("CDE")); err != nil || got != 17 {
		t.Errorf("duplicate beyond the cap = %d, %v", got, err)
	}
	if _, err := s.Append(id, 0, 30, []byte("x")); !errors.Is(err, ErrGap) {
		t.Errorf("gap beyond the cap = %v", err)
	}

	// After a restart the dropped bytes are known from the database size.
	s2, err := openStore(dir, 10)
	if err != nil {
		t.Fatalf("openStore again: %v", err)
	}
	t.Cleanup(func() { _ = s2.Close() })
	if got, err := s2.Received(id, 17); err != nil || got != 17 {
		t.Errorf("Received after a restart = %d, %v", got, err)
	}
	if got, err := s2.Received(uuid.New(), 0); err != nil || got != 0 {
		t.Errorf("Received of a new run = %d, %v", got, err)
	}
}

func TestStoreNamesComeFromUUIDsAndStayInTheDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := openStore(dir, 1<<20)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	id := uuid.New()
	if _, err := s.Append(id, 0, 0, []byte("x")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if got := FileName(id); got != id.String()+".rec" || strings.ContainsAny(got, `/\`) {
		t.Errorf("FileName = %q", got)
	}
	// The root refuses every name that leaves the directory.
	if err := os.WriteFile(filepath.Join(dir, "secret"), []byte("s"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	for _, name := range []string{"../secret", "../../secret", "a/../../secret", "/etc/passwd", "..", filepath.Join(dir, "secret")} {
		if f, err := s.open(name, os.O_RDONLY); err == nil {
			_ = f.Close()
			t.Errorf("open(%q) succeeded", name)
		}
	}
	// A symbolic link that points out is refused as well.
	if err := os.Symlink(filepath.Join(dir, "secret"), filepath.Join(dir, recordingDir, "link.rec")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if f, err := s.open("link.rec", os.O_RDONLY); err == nil {
		_ = f.Close()
		t.Error("open followed a link out of the directory")
	}
}

func TestStoreWatchAndEnd(t *testing.T) {
	t.Parallel()
	s, err := openStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	id := uuid.New()
	ch, stop := s.Watch(id)
	defer stop()
	if _, err := s.Append(id, 0, 0, []byte("a")); err != nil {
		t.Fatalf("Append: %v", err)
	}
	select {
	case <-ch:
	default:
		t.Error("no signal after an append")
	}
	if s.Ended(id) {
		t.Error("ended too early")
	}
	s.End(id)
	if !s.Ended(id) {
		t.Error("not ended")
	}
	select {
	case <-ch:
	default:
		t.Error("no signal after the end")
	}
	if err := s.Delete(id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := readAll(t, s, id, 0); got != "" {
		t.Errorf("recording after delete = %q", got)
	}
}

func TestStoreForgetsAnEndedRunWithoutWatchers(t *testing.T) {
	t.Parallel()
	s, err := openStore(t.TempDir(), 1<<20)
	if err != nil {
		t.Fatalf("openStore: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	count := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.runs)
	}
	plain := uuid.New()
	if _, err := s.Append(plain, 0, 0, []byte("a")); err != nil {
		t.Fatal(err)
	}
	s.End(plain)
	if got := count(); got != 0 {
		t.Errorf("entries after the end without a watcher = %d, want 0", got)
	}
	// The bytes are still there for a viewer that comes later.
	if got := readAll(t, s, plain, 0); got != "a" {
		t.Errorf("recording = %q", got)
	}

	watched := uuid.New()
	ch, stop := s.Watch(watched)
	s.End(watched)
	select {
	case <-ch:
	default:
		t.Error("the watcher was not told")
	}
	if got := count(); got != 1 {
		t.Errorf("entries while watched = %d, want 1", got)
	}
	stop()
	if got := count(); got != 0 {
		t.Errorf("entries after the last watcher left = %d, want 0", got)
	}
}

func TestOpenStoreRefusesAnUnwritableDirectory(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := t.TempDir()
	rec := filepath.Join(dir, "recordings")
	if err := os.Mkdir(rec, 0o500); err != nil { //nolint:gosec // A read-only directory is the point.
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(rec, 0o700) }) //nolint:gosec // So the test directory can be removed.
	store, err := OpenStore(dir)
	if err == nil {
		_ = store.Close()
		t.Fatal("OpenStore accepted a directory it cannot write to")
	}
	if !strings.Contains(err.Error(), "not writable") || !strings.Contains(err.Error(), dir) {
		t.Errorf("error = %v, want it to name the directory and say it is not writable", err)
	}
}

func TestStoreTheFileDecidesWhatIsHeld(t *testing.T) {
	t.Parallel()
	t.Run("the database is ahead of an empty store", func(t *testing.T) {
		t.Parallel()
		s, err := openStore(t.TempDir(), 1<<20)
		if err != nil {
			t.Fatalf("openStore: %v", err)
		}
		t.Cleanup(func() { _ = s.Close() })
		id := uuid.New()

		for range 2 {
			if n, err := s.Received(id, 8); n != 0 || err != nil {
				t.Fatalf("Received = %d, %v, want 0", n, err)
			}
			if n, err := s.Held(id, 8); n != 0 || err != nil {
				t.Fatalf("Held = %d, %v, want 0", n, err)
			}
		}
		if _, err := s.Append(id, 8, 0, []byte("abcdefghi")); err != nil {
			t.Fatalf("Append: %v", err)
		}
		if got := readAll(t, s, id, 0); got != "abcdefghi" {
			t.Errorf("recording = %q", got)
		}
	})
	t.Run("the file is lost while the store runs", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		s, err := openStore(dir, 1<<20)
		if err != nil {
			t.Fatalf("openStore: %v", err)
		}
		t.Cleanup(func() { _ = s.Close() })
		id := uuid.New()
		if _, err := s.Append(id, 0, 0, []byte("hello")); err != nil {
			t.Fatalf("Append: %v", err)
		}
		if err := os.Remove(filepath.Join(dir, recordingDir, FileName(id))); err != nil {
			t.Fatal(err)
		}

		if _, err := s.Append(id, 5, 5, []byte("x")); !errors.Is(err, ErrGap) {
			t.Errorf("Append after the loss = %v, want ErrGap", err)
		}
		if n, err := s.Received(id, 5); n != 0 || err != nil {
			t.Errorf("Received = %d, %v, want 0", n, err)
		}
	})
}
