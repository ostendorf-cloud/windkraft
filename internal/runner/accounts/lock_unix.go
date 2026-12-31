// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package accounts

import (
	"os"

	"golang.org/x/sys/unix"
)

// Update and the runner heartbeat can prepare the same account in separate
// processes. The account directory stays in place while plugins moves.
func lockAccount(dir string) (func(), error) {
	f, err := os.Open(dir) //nolint:gosec // Path validates the login and privateDir rejects links.
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
