// SPDX-License-Identifier: Elastic-2.0

// Package host verifies what the runner needs from its host: git, a logged-in
// gh and a git identity.
package host

import (
	"context"
	"fmt"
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

// RepositoryWarnings probes each allowed repository of the form owner/repository
// and returns one sentence per repository whose checks the token of gh cannot
// read. Only a private repository needs the permissions Actions: read and Commit
// statuses: read, so a public one gets no further call. An entry that names only
// an owner is skipped: the runner cannot list the repositories of an owner cheaply.
func RepositoryWarnings(ctx context.Context, run checks.Exec, repositories []string) []string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	var warnings []string
	for _, entry := range repositories {
		owner, repo, ok := strings.Cut(entry, "/")
		if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") {
			continue
		}
		base := "repos/" + owner + "/" + repo
		out, err := run(ctx, "gh", "api", base, "--jq", "[.private, .default_branch] | @tsv")
		if err != nil || out.ExitCode != 0 {
			warnings = append(warnings, fmt.Sprintf("gh cannot read the repository %s", entry))
			continue
		}
		private, branch, _ := strings.Cut(strings.TrimSpace(out.Stdout), "\t")
		if private != "true" {
			continue
		}
		runs, runsErr := run(ctx, "gh", "api", base+"/actions/runs?per_page=1")
		status, statusErr := run(ctx, "gh", "api", base+"/commits/"+branch+"/status")
		if runsErr != nil || runs.ExitCode != 0 || statusErr != nil || status.ExitCode != 0 {
			warnings = append(warnings, fmt.Sprintf("the token of gh cannot read the checks of the private repository %s: give it Actions: read and Commit statuses: read, or wait_for_ci and merge_pull_request will stop", entry))
		}
	}
	return warnings
}
