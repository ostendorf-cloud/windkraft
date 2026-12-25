// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	// reportBatch is the most requests the server takes at once.
	reportBatch = 500
	// lockWait is how long a sender waits for the one before it.
	lockWait = 30 * time.Second
	// sendLimit is how long one sender runs at most.
	sendLimit = 2 * time.Minute
	// maxHookInput bounds what the hook reads of its input.
	maxHookInput = 1 << 20
)

// sessionNote is one noted session: its file and how far each of its files was
// sent.
type sessionNote struct {
	Path    string           `json:"path"`
	Offsets map[string]int64 `json:"offsets,omitempty"`
}

// NoteSession is what the hook does with the input Claude Code gives it: it
// notes the session file, and reports whether a sender has something to do.
// Inside a run of windkraft, and without a setup, it does and writes nothing.
func NoteSession(setupPath string, input io.Reader, lookup Lookup) bool {
	for _, name := range []string{EnvBriefFile, EnvNoConfig} {
		if v, _ := lookup(name); v != "" {
			return false
		}
	}
	if _, err := LoadSetup(setupPath); err != nil {
		return false
	}
	var in struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if json.NewDecoder(io.LimitReader(input, maxHookInput)).Decode(&in) != nil || !filepath.IsAbs(in.TranscriptPath) {
		// An earlier session may still wait to be sent.
		return true
	}
	dir := filepath.Join(filepath.Dir(setupPath), reportSessions)
	path := filepath.Join(dir, hashID(in.TranscriptPath)+".json")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		// The sender owns a note that exists: its offsets must stay.
		_ = writeJSON(path, sessionNote{Path: in.TranscriptPath})
	}
	return true
}

// SendUsage reports the new requests of every noted session of a setup, so that
// an outage of the server or a line written late is made up for the next time.
// Only one sender of a setup runs at a time.
func SendUsage(ctx context.Context, setupPath, agent string) error {
	ctx, cancel := context.WithTimeout(ctx, sendLimit)
	defer cancel()
	setup, err := LoadSetup(setupPath)
	if err != nil {
		return err
	}
	unlock, err := lockFile(ctx, filepath.Join(filepath.Dir(setupPath), reportLock), lockWait)
	if err != nil {
		return err
	}
	defer unlock()

	dir := filepath.Join(filepath.Dir(setupPath), reportSessions)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the noted sessions: %w", err)
	}
	client := setup.client(agent)
	var reader sessionReader = claudeSessions{}
	sent := false
	var unreadable error
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, e.Name())
		var note sessionNote
		data, err := os.ReadFile(path) //nolint:gosec // A note of this setup.
		if err != nil || json.Unmarshal(data, &note) != nil || note.Path == "" {
			_ = os.Remove(path)
			continue
		}
		if _, err := os.Stat(note.Path); errors.Is(err, fs.ErrNotExist) {
			_ = os.Remove(path)
			continue
		}
		files, err := reader.files(note.Path)
		if err != nil {
			// Without a path or content: the state is read by status.
			unreadable = errors.New("a session folder cannot be read")
		}
		for _, file := range files {
			// The path below the folder of the session file: two folders of
			// subagents can hold files of one name.
			key, err := filepath.Rel(filepath.Dir(note.Path), file)
			if err != nil {
				unreadable = errors.New("a session file cannot be read")
				continue
			}
			requests, offset, err := reader.read(file, note.Offsets[key])
			if err != nil {
				unreadable = errors.New("a session file cannot be read")
				continue
			}
			for batch := range slices.Chunk(requests, reportBatch) {
				if _, err := client.reportUsage(ctx, batch); err != nil {
					err = reportError(err)
					setup.failed(err)
					return err
				}
				sent = true
			}
			// Only now: the server accepted the lines up to here.
			if offset != note.Offsets[key] {
				if note.Offsets == nil {
					note.Offsets = map[string]int64{}
				}
				note.Offsets[key] = offset
				if err := writeJSON(path, note); err != nil {
					return fmt.Errorf("note what was sent: %w", err)
				}
			}
		}
	}
	if unreadable != nil {
		setup.failed(unreadable)
		return unreadable
	}
	if sent {
		now := time.Now().UTC()
		setup.saveState(ReportState{LastSuccess: &now})
	}
	return nil
}

// reportError words a failed report for status, without an address of the
// request.
func reportError(err error) error {
	var unreachable *UnreachableError
	if errors.As(err, &unreachable) {
		return errors.New("the server cannot be reached")
	}
	var problem *ProblemError
	if errors.As(err, &problem) {
		return problem
	}
	return errors.New("the report failed")
}

func (s ReportSetup) failed(err error) {
	state := s.State()
	now := time.Now().UTC()
	state.LastError, state.LastErrorAt = err.Error(), &now
	s.saveState(state)
}

// lockFile takes an exclusive lock that ends with the process, also when it is
// killed. It waits at most wait for another holder.
func lockFile(ctx context.Context, path string, wait time.Duration) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // The lock of this setup.
	if err != nil {
		return nil, fmt.Errorf("open the lock: %w", err)
	}
	deadline := time.After(wait)
	for {
		if tryLock(f) {
			return func() { _ = f.Close() }, nil
		}
		select {
		case <-ctx.Done():
		case <-deadline:
		case <-time.After(100 * time.Millisecond):
			continue
		}
		_ = f.Close()
		return nil, errors.New("another sender is still running")
	}
}
