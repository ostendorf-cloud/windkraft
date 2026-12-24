// SPDX-License-Identifier: Elastic-2.0

// Package hoststest is a machine in the memory of a test. It answers commands from a table, so the
// code that sets up hosts runs without a host.
package hoststest

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

// Answer is the canned result of a command on the fake machine.
type Answer struct {
	Out string
	// Err is what the command writes to its standard error.
	Err  string
	Code int
}

// Host is an ops.Remote that runs as root and answers commands from a table.
type Host struct {
	mu sync.Mutex
	// answers maps a command to its result. A command not in the table exits with 127.
	answers map[string]Answer
	// ran is the list of commands the machine received.
	ran []string
	// stdin holds what each command received on its standard input, by index of ran.
	stdin [][]byte
	// handler answers a command that is not in the table, when set.
	handler func(command string, stdin []byte) Answer
	// refuse makes every new connection of Prove fail, refuseNext only that many.
	refuse     bool
	refuseNext int
}

var _ ops.Remote = (*Host)(nil)

// New returns a machine that answers from the table. The table may be nil.
func New(answers map[string]Answer) *Host { return &Host{answers: answers} }

// RefuseNextConnections makes the next n calls of Prove fail, as while sshd reloads.
func (f *Host) RefuseNextConnections(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuseNext = n
}

// RefuseConnections makes every call of Prove fail, or succeed again.
func (f *Host) RefuseConnections(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse = on
}

// Prove is the Prove of an ops.Target: a new connection from the machine to the server.
func (f *Host) Prove(context.Context, time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse || f.refuseNext > 0 {
		f.refuseNext = max(f.refuseNext-1, 0)
		return errors.New("a new connection to the server does not work after the change")
	}
	return nil
}

// Handle sets a function that answers the commands that are not in the table.
// It sees the standard input of the command too.
func (f *Host) Handle(fn func(command string, stdin []byte) Answer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handler = fn
}

// Run answers a command. A canceled ctx is the error, also when it ends during the command.
func (f *Host) Run(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	if err := ctx.Err(); err != nil {
		return ops.Result{}, err
	}
	in := slices.Clone(stdin)
	f.mu.Lock()
	f.ran = append(f.ran, command)
	f.stdin = append(f.stdin, in)
	a, ok := f.answers[command]
	h := f.handler
	f.mu.Unlock()
	switch {
	case ok:
	case h != nil:
		a = h(command, in)
	default:
		a = Answer{Code: 127}
	}
	if err := ctx.Err(); err != nil {
		return ops.Result{}, err
	}
	return ops.Result{Stdout: a.Out, Stderr: a.Err, ExitCode: a.Code}, nil
}

// Sudo runs a command as root, which the machine is.
func (f *Host) Sudo(ctx context.Context, command string, stdin []byte) (ops.Result, error) {
	return f.Run(ctx, command, stdin)
}

// Close has nothing to end.
func (f *Host) Close() error { return nil }

// Commands returns the commands the machine received.
func (f *Host) Commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.ran)
}

// Call is a command the machine received with what it read on its standard input.
type Call struct {
	Command string
	Stdin   []byte
}

// Runs returns the commands the machine received with their standard input.
func (f *Host) Runs() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Call, len(f.ran))
	for i, c := range f.ran {
		out[i] = Call{Command: c, Stdin: f.stdin[i]}
	}
	return out
}
