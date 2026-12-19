// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package main

import "syscall"

func makeFifo(path string) error { return syscall.Mkfifo(path, 0o600) }
