// SPDX-License-Identifier: Elastic-2.0

package boundary_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
)

type flaky struct {
	boundary.None
	err *error
}

func (f flaky) Boxed() bool                 { return true }
func (f flaky) Probe(context.Context) error { return *f.err }

func TestARunnerThatBuiltABoxNeverGoesBackToNone(t *testing.T) {
	t.Parallel()
	err := errors.New("broken")
	s := boundary.Select(flaky{err: &err}, true)
	if got := s.Probe(t.Context()); got != nil || s.Boxed() {
		t.Fatalf("allowed without a box: %v, boxed %v", got, s.Boxed())
	}
	err = nil
	if got := s.Probe(t.Context()); got != nil || !s.Boxed() {
		t.Fatalf("a box that works is used: %v, boxed %v", got, s.Boxed())
	}
	err = errors.New("broken again")
	if got := s.Probe(t.Context()); got == nil || !s.Boxed() {
		t.Errorf("after a box worked: %v, boxed %v", got, s.Boxed())
	}
	if state, _ := s.State(); state != boundary.StateUnavailable {
		t.Errorf("state = %s", state)
	}
}
