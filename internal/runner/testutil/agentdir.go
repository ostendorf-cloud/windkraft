// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// LockAgentDir takes the lock of the directory that FAKE_AGENT_DIR names and
// returns the function that gives it back. Two fake agents can start at the same
// time, and a test adds to queue.json while they run: who reads and rewrites the
// queue or numbers a brief holds the lock.
//
// The lock is a file that only one process can create, because that works on
// every system. It has no order: with many agents one waits for all the others,
// so the deadline is only there for a lock that nobody gives back.
func LockAgentDir(dir string) (func(), error) {
	path := filepath.Join(dir, "lock")
	deadline := time.Now().Add(time.Minute)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // a path of the test
		if err == nil {
			return func() { _ = os.Remove(path) }, f.Close()
		}
		// Windows answers "access is denied" while the file is being removed, so every error but a missing directory is tried again.
		if errors.Is(err, os.ErrNotExist) || time.Now().After(deadline) {
			return nil, fmt.Errorf("lock the fake agent directory: %w", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
