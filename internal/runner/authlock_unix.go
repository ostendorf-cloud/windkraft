// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package runner

import (
	"golang.org/x/sys/unix"
	"os"
)

func lockAuth(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX) }
