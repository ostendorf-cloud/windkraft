// SPDX-License-Identifier: Elastic-2.0

// Package checks runs the built-in check actions with the gh CLI of the host.
package checks

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// PullRequest names one pull request on GitHub.
type PullRequest struct {
	Owner  string
	Repo   string
	Number int
}

// URL returns the canonical URL of the pull request.
func (p PullRequest) URL() string {
	return "https://github.com/" + p.Owner + "/" + p.Repo + "/pull/" + strconv.Itoa(p.Number)
}

var prPath = regexp.MustCompile(`^/([A-Za-z0-9][A-Za-z0-9-]*)/([A-Za-z0-9._-]+)/pull/([1-9][0-9]{0,8})$`)

// ParsePullRequest parses a pull request URL strictly and checks that it
// belongs to the repository. Only https://github.com/<owner>/<repo>/pull/<n>
// is accepted: no user info, port, query, fragment, escape or trailing text.
// Owner and repository are compared without regard to case.
func ParsePullRequest(rawURL, repositoryURL string) (PullRequest, error) {
	pr, repo, err := parseAddresses(rawURL, repositoryURL)
	if err != nil {
		return PullRequest{}, err
	}
	if !pr.belongsTo(repo) {
		return PullRequest{}, ErrOtherRepository
	}
	return pr, nil
}

// ErrOtherRepository means the pull request belongs to another repository.
var ErrOtherRepository = errors.New("pull request is not in the repository of the project")

func (p PullRequest) belongsTo(repo wire.Repository) bool {
	return strings.EqualFold(p.Owner, repo.Owner) && strings.EqualFold(p.Repo, repo.Name)
}

func parseAddresses(rawURL, repositoryURL string) (PullRequest, wire.Repository, error) {
	repo, err := wire.ParseRepository(repositoryURL)
	if err != nil {
		return PullRequest{}, repo, fmt.Errorf("repository URL: %w", err)
	}
	pr, err := parsePullRequestURL(rawURL)
	return pr, repo, err
}

func parsePullRequestURL(rawURL string) (PullRequest, error) {
	if len(rawURL) > 300 || strings.ContainsAny(rawURL, "%\\ \t\r\n\x00") {
		return PullRequest{}, errors.New("pull request URL is not valid")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return PullRequest{}, errors.New("pull request URL is not valid")
	}
	if u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.Opaque != "" {
		return PullRequest{}, errors.New("pull request URL must be https://github.com/<owner>/<repository>/pull/<number>")
	}
	m := prPath.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		return PullRequest{}, errors.New("pull request URL must be https://github.com/<owner>/<repository>/pull/<number>")
	}
	number, err := strconv.Atoi(m[3])
	if err != nil {
		return PullRequest{}, errors.New("pull request number is not valid")
	}
	return PullRequest{Owner: m[1], Repo: m[2], Number: number}, nil
}

// ResolvePullRequest accepts a rename or transfer only when GitHub confirms
// both names still identify the same repository. The server uses the project name.
func (c *Checker) ResolvePullRequest(ctx context.Context, rawURL, repositoryURL string) (PullRequest, error) {
	pr, repo, err := parseAddresses(rawURL, repositoryURL)
	if err != nil {
		return PullRequest{}, err
	}
	if pr.belongsTo(repo) {
		return pr, nil
	}
	// Validate the path components before using them in a REST request.
	if _, err := wire.ParseRepository("https://github.com/" + pr.Owner + "/" + pr.Repo); err != nil {
		return PullRequest{}, err
	}
	projectID, err := c.repositoryID(ctx, repo.Owner, repo.Name)
	if err != nil {
		return PullRequest{}, err
	}
	id, err := c.repositoryID(ctx, pr.Owner, pr.Repo)
	if err != nil {
		return PullRequest{}, err
	}
	if id != projectID {
		return PullRequest{}, ErrOtherRepository
	}
	pr.Owner, pr.Repo = repo.Owner, repo.Name
	return pr, nil
}

// A failed lookup refuses the result. A retry must check both names again
// because another repository can take the old name.
func (c *Checker) repositoryID(ctx context.Context, owner, name string) (uint64, error) {
	const problem = "could not check whether the pull request is in the repository of the project: "
	out, failure := c.request(ctx, "repos/"+owner+"/"+name, "--jq", ".id")
	if failure != nil {
		return 0, fmt.Errorf(problem+"%w", failure)
	}
	id, err := strconv.ParseUint(strings.TrimSpace(out), 10, 64)
	if err != nil || id == 0 {
		return 0, errors.New(problem + "GitHub returned an invalid repository ID")
	}
	return id, nil
}
