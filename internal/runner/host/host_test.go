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

func TestRepositoryWarnings(t *testing.T) {
	t.Parallel()
	const jq = "[.private, .default_branch] | @tsv"
	p := program{
		"gh api repos/o/priv --jq " + jq:              {Stdout: "true\tmain\n"},
		"gh api repos/o/priv/actions/runs?per_page=1": {ExitCode: 1, Stderr: "HTTP 403"},
		"gh api repos/o/priv/commits/main/status":     {Stdout: "{}"},
		"gh api repos/o/ok --jq " + jq:                {Stdout: "true\ttrunk\n"},
		"gh api repos/o/ok/actions/runs?per_page=1":   {Stdout: "{}"},
		"gh api repos/o/ok/commits/trunk/status":      {Stdout: "{}"},
		"gh api repos/o/pub --jq " + jq:               {Stdout: "false\tmain\n"},
		"gh api repos/o/gone --jq " + jq:              {ExitCode: 1, Stderr: "HTTP 404"},
	}
	got := host.RepositoryWarnings(context.Background(), p.exec, []string{"o", "o/pub", "o/ok", "o/priv", "o/gone", ""})
	if len(got) != 2 {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(got[0], "o/priv") || !strings.Contains(got[0], "Actions: read") || !strings.Contains(got[0], "Commit statuses: read") {
		t.Errorf("got %q", got[0])
	}
	if !strings.Contains(got[1], "cannot read the repository o/gone") {
		t.Errorf("got %q", got[1])
	}
	if none := host.RepositoryWarnings(context.Background(), p.exec, nil); len(none) != 0 {
		t.Errorf("got %q", none)
	}
}
