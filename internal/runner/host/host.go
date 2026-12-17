// SPDX-License-Identifier: Elastic-2.0

// Package host verifies what the runner needs from its host: git, a logged-in
// gh and a git identity.
package host

import (
	"context"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
)

// Problems returns one sentence per problem of the host. An empty list means
// the host is ready. The agent programs are probed by their adapters.
func Problems(ctx context.Context, run checks.Exec) []string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var problems []string
	if out, err := run(ctx, "git", "--version"); err != nil || out.ExitCode != 0 {
		problems = append(problems, "git is not installed or does not run")
	} else {
		for _, key := range []string{"user.name", "user.email"} {
			out, err := run(ctx, "git", "config", "--get", key)
			if err != nil || out.ExitCode != 0 || strings.TrimSpace(out.Stdout) == "" {
				problems = append(problems, "git "+key+" is not set: the merge check signs off with it")
			}
		}
	}
	if out, err := run(ctx, "gh", "auth", "status"); err != nil {
		problems = append(problems, "gh is not installed: checks cannot run")
	} else {
		if out.ExitCode != 0 {
			problems = append(problems, "gh is not logged in: run gh auth login")
		}
		// wait_for_ci reads the bucket of every check: an old gh lacks it.
		if help, err := run(ctx, "gh", "pr", "checks", "--help"); err != nil || !strings.Contains(help.Stdout+help.Stderr, "bucket") {
			problems = append(problems, "this gh cannot print the bucket of a check (gh pr checks --json bucket): update gh")
		}
	}
	return problems
}
