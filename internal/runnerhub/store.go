// SPDX-License-Identifier: Elastic-2.0

// Package runnerhub is the part of the server that talks to runners: the
// websocket of the runner connection, the recording store of terminal output,
// the live terminal of the web app and the endpoints of sessions and runs.
// It never moves a task: it reports what the runners say to the engine.
package runnerhub

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"

	"github.com/google/uuid"
)

// MaxRecordingBytes is how many bytes of output the store keeps per run. More
// output is counted and dropped.
const MaxRecordingBytes = 50 << 20

// recordingDir is the directory of the recordings inside the data directory.
const recordingDir = "recordings"

// ErrGap says a chunk starts behind the end of what the store holds.
var ErrGap = errors.New("the output has a gap")

// Store keeps the terminal output of runs in files, one per run, written by
// offset. The names come from UUIDs only and every file is opened under an
// os.Root, so no name can leave the directory.
type Store struct {
	root *os.Root
	// max is the number of bytes kept per run.
	max int64

	mu   sync.Mutex
	runs map[uuid.UUID]*runFile
}

// runFile is the state of one recording in memory.
type runFile struct {
	mu sync.Mutex
	// counted is the number of bytes counted, also the dropped ones. -1 means
	// it is not loaded yet. Below the limit it is the size of the file, which
	// load reads on every call.
	counted int64
	// watchers are told when the recording grew or ended.
	watchers map[chan struct{}]struct{}
	ended    bool
}

// OpenStore opens the store in a data directory and creates the directory of
// the recordings.
func OpenStore(dataDir string) (*Store, error) {
	return openStore(dataDir, MaxRecordingBytes)
}

func openStore(dataDir string, limit int64) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create the data directory: %w", err)
	}
	data, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, fmt.Errorf("open the data directory: %w", err)
	}
	defer func() { _ = data.Close() }()
	if err := data.Mkdir(recordingDir, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("create the recording directory: %w", err)
	}
	root, err := data.OpenRoot(recordingDir)
	if err != nil {
		return nil, fmt.Errorf("open the recording directory: %w", err)
	}
	// A directory the server cannot write to would fail on the first run, long
	// after the start: probe it now.
	const probe = ".write-probe"
	f, err := root.Create(probe)
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("the data directory %s is not writable by the server: %w", dataDir, err)
	}
	_ = f.Close()
	if err := root.Remove(probe); err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("the data directory %s is not writable by the server: %w", dataDir, err)
	}
	return &Store{root: root, max: limit, runs: map[uuid.UUID]*runFile{}}, nil
}

// Close releases the directory.
func (s *Store) Close() error { return s.root.Close() }

// FileName is the name of the recording file of a run.
func FileName(runID uuid.UUID) string { return runID.String() + ".rec" }

func (s *Store) run(id uuid.UUID) *runFile {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.runs[id]
	if !ok {
		r = &runFile{counted: -1, watchers: map[chan struct{}]struct{}{}}
		s.runs[id] = r
	}
	return r
}

func (s *Store) open(name string, flag int) (*os.File, error) {
	return s.root.OpenFile(name, flag, 0o640)
}

// size is the size of the file of a run, 0 when there is none.
func (s *Store) size(id uuid.UUID) (int64, error) {
	f, err := s.open(FileName(id), os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("open the recording: %w", err)
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return 0, fmt.Errorf("stat the recording: %w", err)
	}
	return st.Size(), nil
}

// load sets the counted size. The size of the file decides it: a lost or cut
// file counts only what it still holds, so the runner sends the rest again.
// Only a full file takes the counter in memory and the size the database
// remembers. The caller holds r.mu.
func (s *Store) load(id uuid.UUID, r *runFile, known int64) error {
	n, err := s.size(id)
	if err != nil {
		return err
	}
	// A file below the limit holds every byte counted. A file at the limit may
	// have dropped bytes after it, which only the counter knows.
	if n < s.max {
		r.counted = n
	} else {
		r.counted = max(n, r.counted, known)
	}
	return nil
}

// Received returns the number of bytes counted for a run. known is the size the
// database remembers, which can be ahead of the file when the file is full.
func (s *Store) Received(id uuid.UUID, known int64) (int64, error) {
	r := s.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := s.load(id, r, known); err != nil {
		return 0, err
	}
	return r.counted, nil
}

// Held returns the number of bytes the store holds of a run, which a client can
// read: the counted size, at most the limit.
func (s *Store) Held(id uuid.UUID, known int64) (int64, error) {
	n, err := s.Received(id, known)
	return min(n, s.max), err
}

// Append stores a chunk that starts at offset. Bytes the store has already
// are ignored. A chunk that starts behind the end is a gap, ErrGap. Bytes
// beyond the limit are counted and dropped. It returns the counted size.
func (s *Store) Append(id uuid.UUID, known, offset int64, data []byte) (int64, error) {
	if offset < 0 {
		return 0, ErrGap
	}
	r := s.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := s.load(id, r, known); err != nil {
		return 0, err
	}
	switch {
	case offset > r.counted:
		return r.counted, ErrGap
	case offset+int64(len(data)) <= r.counted:
		return r.counted, nil // A duplicate.
	}
	data = data[r.counted-offset:] // Skip the part that is stored already.

	if keep := min(int64(len(data)), s.max-r.counted); keep > 0 {
		f, err := s.open(FileName(id), os.O_WRONLY|os.O_CREATE)
		if err != nil {
			return r.counted, fmt.Errorf("open the recording: %w", err)
		}
		_, err = f.WriteAt(data[:keep], r.counted)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return r.counted, fmt.Errorf("write the recording: %w", err)
		}
	}
	r.counted += int64(len(data))
	r.notify()
	return r.counted, nil
}

// End tells the watchers of a run that no more output follows. The state of
// the run in memory is dropped when no one watches it: a viewer that comes
// later learns about the end from the database.
func (s *Store) End(id uuid.UUID) {
	r := s.run(id)
	r.mu.Lock()
	r.ended = true
	r.notify()
	r.mu.Unlock()
	s.forgetIfIdle(id, r)
}

// forgetIfIdle removes the entry of an ended run that has no watcher.
func (s *Store) forgetIfIdle(id uuid.UUID, r *runFile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended && len(r.watchers) == 0 && s.runs[id] == r {
		delete(s.runs, id)
	}
}

func (r *runFile) notify() {
	for ch := range r.watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Watch returns a channel that gets a signal when the recording grew or the
// run ended, and a function that stops watching.
func (s *Store) Watch(id uuid.UUID) (<-chan struct{}, func()) {
	r := s.run(id)
	ch := make(chan struct{}, 1)
	r.mu.Lock()
	r.watchers[ch] = struct{}{}
	r.mu.Unlock()
	return ch, func() {
		r.mu.Lock()
		delete(r.watchers, ch)
		r.mu.Unlock()
		s.forgetIfIdle(id, r)
	}
}

// Ended reports whether the hub told the store that the run ended.
func (s *Store) Ended(id uuid.UUID) bool {
	r := s.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ended
}

// Reader returns a reader of the stored bytes from offset on, and their
// number. The reader never reads beyond the size at the time of the call.
func (s *Store) Reader(id uuid.UUID, offset int64) (io.ReadCloser, int64, error) {
	f, err := s.open(FileName(id), os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return io.NopCloser(eof{}), 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("open the recording: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, fmt.Errorf("stat the recording: %w", err)
	}
	if offset >= st.Size() {
		_ = f.Close()
		return io.NopCloser(eof{}), 0, nil
	}
	n := st.Size() - offset
	return &sectionReader{Reader: io.NewSectionReader(f, offset, n), f: f}, n, nil
}

type eof struct{}

func (eof) Read([]byte) (int, error) { return 0, io.EOF }

type sectionReader struct {
	io.Reader
	f *os.File
}

func (r *sectionReader) Close() error { return r.f.Close() }

// Delete removes the recording of a run.
func (s *Store) Delete(id uuid.UUID) error {
	if err := s.root.Remove(FileName(id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the recording: %w", err)
	}
	s.mu.Lock()
	delete(s.runs, id)
	s.mu.Unlock()
	return nil
}
