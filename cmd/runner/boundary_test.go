// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
)

// The tests of this package run on hosts with and without bubblewrap.
func init() { newBoundary = func() boundary.Boundary { return boundary.None{} } }

// noBox is a host on which no box can be built.
type noBox struct{ boundary.None }

func (noBox) Probe(context.Context) error { return &boundary.Unavailable{Cause: boundary.CauseMissing} }

func TestCheckReportsAHostWithoutABox(t *testing.T) {
	newBoundary = func() boundary.Boundary { return noBox{} }
	t.Cleanup(func() { newBoundary = func() boundary.Boundary { return boundary.None{} } })
	for _, tt := range []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{name: "refused by default", want: "problem: agents cannot run in a box: bubblewrap (bwrap) is not installed"},
		{name: "allowed by the flag", args: []string{"--allow-without-boundary"}, want: "warning: agents run without a box"},
		{name: "allowed by the environment", env: map[string]string{"WINDKRAFT_RUNNER_ALLOW_WITHOUT_BOUNDARY": "true"}, want: "warning: agents run without a box"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			execute(t.Context(), append([]string{"check", "--claude-binary", filepath.Join(os.TempDir(), "no-claude")}, tt.args...), &out, &out,
				func(name string) (string, bool) { v, ok := tt.env[name]; return v, ok })
			if !strings.Contains(out.String(), tt.want) {
				t.Fatalf("output %q, want %q", out.String(), tt.want)
			}
		})
	}
}
