// SPDX-License-Identifier: Elastic-2.0

//go:build !linux

package boundary

import "context"

// Unsupported is the boundary of a system on which no box can be built.
type Unsupported struct{}

// Boxed is true: a command never runs through it.
func (Unsupported) Boxed() bool { return true }

// Probe fails.
func (Unsupported) Probe(context.Context) error { return &Unavailable{Cause: CauseNotLinux} }

// Command fails.
func (Unsupported) Command(context.Context, Box, string, ...string) (*Command, error) {
	return nil, &Unavailable{Cause: CauseNotLinux}
}

// New returns the boundary of this system.
func New() Boundary { return Unsupported{} }
