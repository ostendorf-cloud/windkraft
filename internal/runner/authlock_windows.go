// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"os"

	"golang.org/x/sys/windows"
)

func lockAuth(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}

func tryLockAuth(f *os.File) error { return lockAuth(f) }
