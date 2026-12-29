// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// hideInput treats only disks and pipes as redirected input. A failed
// console probe on a character device cannot rule out a terminal.
func hideInput(f *os.File) (func() error, error) {
	handle := windows.Handle(f.Fd())
	kind, err := windows.GetFileType(handle)
	if err != nil {
		return nil, err
	}
	if kind == windows.FILE_TYPE_PIPE || kind == windows.FILE_TYPE_DISK {
		return nil, nil
	}
	var state uint32
	if err := windows.GetConsoleMode(handle, &state); err != nil {
		return nil, err
	}
	hidden := state &^ windows.ENABLE_ECHO_INPUT
	hidden |= windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT
	if err := windows.SetConsoleMode(handle, hidden); err != nil {
		return nil, err
	}
	return func() error { return windows.SetConsoleMode(handle, state) }, nil
}

// Windows reports failed pipe writes without a signal.
func catchPromptSIGPIPE() func() { return func() {} }
