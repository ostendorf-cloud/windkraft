// SPDX-License-Identifier: Elastic-2.0

package ops

import (
	"context"
	"strings"
)

// Result is the outcome of one command.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Remote runs commands on a host.
type Remote interface {
	// Run runs a command as the login user.
	Run(ctx context.Context, command string, stdin []byte) (Result, error)
	// Sudo runs a command as root: directly when the login user is root, else through sudo -n.
	Sudo(ctx context.Context, command string, stdin []byte) (Result, error)
	// Root reports whether the login user is root.
	Root() bool
	// Close ends the connection.
	Close() error
}

// SudoCommand wraps a shell command so it runs as root.
func SudoCommand(root bool, command string) string {
	if root {
		return "sh -c " + Quote(command)
	}
	return "sudo -n sh -c " + Quote(command)
}

// Quote quotes a string for a POSIX shell.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
