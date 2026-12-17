// SPDX-License-Identifier: Elastic-2.0

package host_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/host"
)

// program answers calls by name and the first arguments.
type program map[string]checks.Output

func (p program) exec(_ context.Context, name string, args ...string) (checks.Output, error) {
	key := name + " " + strings.Join(args, " ")
	out, ok := p[key]
	if !ok {
		return checks.Output{}, errors.New("program " + name + " not found")
	}
	return out, nil
}

func ready() program {
	return program{
		"git --version":               {Stdout: "git version 2"},
		"git config --get user.name":  {Stdout: "Me\n"},
		"git config --get user.email": {Stdout: "me@example.com\n"},
		"gh auth status":              {},
		"gh pr checks --help":         {Stdout: "JSON FIELDS\n  bucket, name"},
	}
}

func TestProblems(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(program)
		want   []string
	}{
		{"ready", func(program) {}, nil},
		{"no git", func(p program) { delete(p, "git --version") }, []string{"git is not installed"}},
		{"no identity", func(p program) { p["git config --get user.email"] = checks.Output{ExitCode: 1} }, []string{"user.email is not set"}},
		{"no gh", func(p program) { delete(p, "gh auth status") }, []string{"gh is not installed"}},
		{"gh logged out", func(p program) { p["gh auth status"] = checks.Output{ExitCode: 1} }, []string{"not logged in"}},
		{"gh without bucket", func(p program) { p["gh pr checks --help"] = checks.Output{Stdout: "name, state"} }, []string{"bucket"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := ready()
			tt.mutate(p)
			got := host.Problems(context.Background(), p.exec)
			if len(got) < len(tt.want) || (len(tt.want) == 0 && len(got) != 0) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			for _, want := range tt.want {
				if !strings.Contains(strings.Join(got, "\n"), want) {
					t.Errorf("no problem mentions %q: %q", want, got)
				}
			}
		})
	}
}
