// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockAuth(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX) }

func tryLockAuth(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
