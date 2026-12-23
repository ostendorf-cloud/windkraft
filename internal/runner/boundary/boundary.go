// SPDX-License-Identifier: Elastic-2.0

// Package boundary runs a command in a box: it sees the paths the box lists and
// nothing else of the host. It is the only package that knows how a box is
// built, so another way to build one replaces it here.
package boundary

import (
	"context"
	"os/exec"
)

// Mount shows a path of the host at another path in the box.
type Mount struct {
	Source, Target string
	Writable       bool
}

// Box is what a command in a box sees. Paths are absolute. A path that does not
// exist on the host is left out.
type Box struct {
	// Read and Write are paths that keep their place.
	Read, Write []string
	// Mounts are paths of the host that appear somewhere else.
	Mounts []Mount
	// Hide are paths below a readable one that the box does not see.
	Hide []string
	// Env is the whole environment of the command.
	Env []string
	// Dir is the working directory.
	Dir string
	// NoNetwork gives the box a network of its own that reaches nothing.
	NoNetwork bool
	// Terminal says that the command gets a pseudo terminal of its own, which
	// stays its controlling terminal. Every other command starts in a new
	// session, without the terminal of the caller.
	Terminal bool
}

// Boundary builds boxes.
type Boundary interface {
	// Boxed tells whether a command is separated from the host.
	Boxed() bool
	// Probe fails with an *Unavailable when no box can be built.
	Probe(ctx context.Context) error
	// Command builds the process of a command in a box. A nil ctx is not allowed.
	Command(ctx context.Context, box Box, path string, args ...string) (*Command, error)
}

// Command is a command in a box. Start it through its Cmd, then call Started
// once. Close ends every process of the box and must follow Wait.
type Command struct {
	*exec.Cmd
	box ending
}

// ending is how a boundary ends what it started.
type ending interface {
	started()
	terminate(cmd *exec.Cmd)
	kill(cmd *exec.Cmd)
}

// Started tells the command that Start was called, whether it worked or not.
func (c *Command) Started() { c.box.started() }

// Terminate asks the command to end.
func (c *Command) Terminate() { c.box.terminate(c.Cmd) }

// Close ends every process of the box at once. It may be called more than once.
func (c *Command) Close() { c.box.kill(c.Cmd) }
