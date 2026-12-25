// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"errors"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
)

// newWithoutBox is New for a test that needs no box around an agent.
func newWithoutBox(t *testing.T, o Options) *Runner {
	t.Helper()
	o.Boundary = boundary.None{}
	r, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNewRefusesOptionsWithoutABoundary(t *testing.T) {
	r, err := New(Options{})
	if !errors.Is(err, ErrNoBoundary) || r != nil {
		t.Errorf("New returned a runner = %v and the error %v, want only ErrNoBoundary", r != nil, err)
	}
}
