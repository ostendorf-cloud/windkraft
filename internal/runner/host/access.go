// SPDX-License-Identifier: Elastic-2.0

package host

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/textcut"
)

// accessTimeout limits the search of a repository and both reads together.
const accessTimeout = 2 * time.Minute

// maxGitError is how much of the error of git goes into a problem.
const maxGitError = 400

// Access is what the read of a repository showed.
type Access struct {
	// Read says which repository was read over both of its addresses. It is empty otherwise.
	Read     string
	Problems []string
	Warnings []string
}

// CheckRepositoryAccess reads the branches of one repository over its HTTPS and
// its SSH address: a project may name its repository with either. read reaches a
// repository as a run does. A private repository is preferred, because a public
// one is read without any login.
func CheckRepositoryAccess(ctx context.Context, run checks.Exec, read func(context.Context, string) error, allowed []string) Access {
	ctx, cancel := context.WithTimeout(ctx, accessTimeout)
	defer cancel()

	repository, private, ok := chooseRepository(ctx, run, allowed)
	if !ok {
		return Access{Warnings: []string{"no repository could be read through gh, so the access of git to the repositories is not proven"}}
	}
	slug := repository.Slug()
	var out Access
	for _, address := range []struct{ form, url, todo string }{
		{
			"HTTPS", "https://github.com/" + slug + ".git",
			"run gh auth setup-git and give the token of gh access to the repository",
		},
		{
			"SSH", "git@github.com:" + slug + ".git",
			"run gh auth setup-git, then git config --global --add url.https://github.com/.insteadOf git@github.com: and git config --global --add url.https://github.com/.insteadOf ssh://git@github.com/, or set up an SSH key and a known host key",
		},
	} {
		if err := read(ctx, address.url); err != nil {
			// A problem is one line, and git prints several.
			text := strings.Join(strings.Fields(err.Error()), " ")
			if len(text) > maxGitError {
				text = textcut.Prefix(text, maxGitError) + "..."
			}
			out.Problems = append(out.Problems, fmt.Sprintf("git cannot read %s over its %s address %s: %s. What to do: %s", slug, address.form, address.url, text, address.todo))
		}
	}
	if len(out.Problems) > 0 {
		return out
	}
	out.Read = "read the branches of " + slug + " over its HTTPS and its SSH address"
	if !private {
		out.Warnings = append(out.Warnings, slug+" is public, so reading it does not prove the login of git")
	}
	return out
}

// chooseRepository returns the repository to read: a private one of the allow
// list, a private one that gh lists, a public one of the allow list, any one
// that gh lists. A call of gh that fails counts as no hit.
func chooseRepository(ctx context.Context, run checks.Exec, allowed []string) (repository wire.Repository, private, ok bool) {
	policy := wire.Policy{Repositories: allowed}
	var public *wire.Repository
	for _, entry := range allowed {
		r, valid := repositoryOf(entry)
		if !valid {
			continue
		}
		out, err := run(ctx, "gh", "api", "repos/"+r.Slug(), "--jq", "[.private, .default_branch] | @tsv")
		if err != nil || out.ExitCode != 0 {
			continue
		}
		switch visibility, _, _ := strings.Cut(strings.TrimSpace(out.Stdout), "\t"); visibility {
		case "true":
			return r, true, true
		case "false":
			if public == nil {
				public = &r
			}
		}
	}
	if r, _, found := listed(ctx, run, policy, "visibility=private&"); found {
		return r, true, true
	}
	if public != nil {
		return *public, false, true
	}
	return listed(ctx, run, policy, "")
}

// listed returns the first repository the allow list permits among those the
// user of gh reaches, the last pushed first.
func listed(ctx context.Context, run checks.Exec, policy wire.Policy, filter string) (repository wire.Repository, private, ok bool) {
	out, err := run(ctx, "gh", "api", "user/repos?"+filter+"per_page=100&sort=pushed", "--jq", ".[] | [.full_name, .private] | @tsv")
	if err != nil || out.ExitCode != 0 {
		return wire.Repository{}, false, false
	}
	for line := range strings.SplitSeq(out.Stdout, "\n") {
		name, visibility, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if r, valid := repositoryOf(name); valid && policy.RepositoryAllowed(r) {
			return r, visibility == "true", true
		}
	}
	return wire.Repository{}, false, false
}

// repositoryOf reads owner/repository. An entry that names only an owner is none.
func repositoryOf(slug string) (wire.Repository, bool) {
	r, err := wire.ParseRepository("https://github.com/" + slug)
	return r, err == nil && strings.EqualFold(r.Slug(), slug)
}
