// SPDX-License-Identifier: Elastic-2.0

package boundary

import (
	"context"
	"slices"
	"sync"
)

// State says whether agents run in a box.
type State string

// The states.
const (
	// StateActive is a runner that runs every agent in a box.
	StateActive State = "active"
	// StateOff is a runner that works without a box, as its operator allows.
	StateOff State = "off"
	// StateUnavailable is a runner that can build no box and refuses runs.
	StateUnavailable State = "unavailable"
)

// Selected is the boundary of a runner: the box when it can be built, none when
// it cannot and the operator allows work without it. Once a box was built, the
// runner never goes back to none: a later failure is one of the box, so a run
// that was prepared in a box never goes on outside one.
type Selected struct {
	box   Boundary
	allow bool
	// hide is what no box of this runner sees.
	hide []string

	mu     sync.Mutex
	worked bool
	off    bool
	reason string
}

// Select returns the boundary of a runner. No box it builds shows the paths of
// hide, whoever asks for the box.
func Select(box Boundary, allowWithout bool, hide ...string) *Selected {
	return &Selected{box: box, allow: allowWithout, hide: slices.Clone(hide)}
}

func (s *Selected) current() Boundary {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.off {
		return None{}
	}
	return s.box
}

// Boxed tells whether commands run in a box, by the last probe.
func (s *Selected) Boxed() bool { return s.current().Boxed() }

// Probe tries to build a box and chooses. It fails when there is no box and
// none is not allowed.
func (s *Selected) Probe(ctx context.Context) error {
	err := s.box.Probe(ctx)
	if ctx.Err() != nil {
		return ctx.Err() // no answer changes the choice
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.off, s.reason = err != nil && s.allow && !s.worked, ""
	s.worked = s.worked || err == nil
	if err != nil {
		s.reason = err.Error()
	}
	if s.off {
		return nil
	}
	return err
}

// State is what the last probe found, and why no box can be built.
func (s *Selected) State() (State, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.off:
		return StateOff, s.reason
	case s.reason != "":
		return StateUnavailable, s.reason
	}
	return StateActive, ""
}

// Command builds a command in the box, or on the host when work without a box
// was chosen.
func (s *Selected) Command(ctx context.Context, box Box, path string, args ...string) (*Command, error) {
	box.Hide = slices.Concat(box.Hide, s.hide)
	return s.current().Command(ctx, box, path, args...)
}
