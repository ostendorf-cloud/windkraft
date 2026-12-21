// SPDX-License-Identifier: Elastic-2.0

//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

func newSession(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
