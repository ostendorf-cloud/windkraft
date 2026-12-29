// SPDX-License-Identifier: Elastic-2.0

//go:build linux || darwin

package main

import (
	"errors"
	"os"
	"os/signal"
	"runtime"

	"golang.org/x/sys/unix"
)

// hideInput returns a restore function for a terminal and nil for redirected input.
func hideInput(f *os.File) (func() error, error) {
	fd := int(f.Fd()) //nolint:gosec // A file descriptor fits an int.
	state, err := unix.IoctlGetTermios(fd, getTermios)
	// Darwin also reports EOPNOTSUPP for sockets and ENODEV for /dev/null.
	if errors.Is(err, unix.ENOTTY) || (runtime.GOOS == "darwin" &&
		(errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENODEV))) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hidden := *state
	hidden.Lflag &^= unix.ECHO
	hidden.Lflag |= unix.ICANON | unix.ISIG
	hidden.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, setTermios, &hidden); err != nil {
		return nil, err
	}
	return func() error { return unix.IoctlSetTermios(fd, setTermios, state) }, nil
}

// A write to stderr must return EPIPE so the caller can restore the terminal.
func catchPromptSIGPIPE() func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, unix.SIGPIPE)
	return func() { signal.Stop(ch) }
}
