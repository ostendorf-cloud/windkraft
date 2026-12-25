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
	// Run runs a command.
	Run(ctx context.Context, command string, stdin []byte) (Result, error)
	// Sudo runs a command as root.
	Sudo(ctx context.Context, command string, stdin []byte) (Result, error)
	// Close ends the connection.
	Close() error
}

// Quote quotes a string for a POSIX shell.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
