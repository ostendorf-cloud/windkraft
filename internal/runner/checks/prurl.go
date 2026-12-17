// SPDX-License-Identifier: Elastic-2.0

// Package checks runs the built-in check actions with the gh CLI of the host.
package checks

import (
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

var prPath = regexp.MustCompile(`^/([A-Za-z0-9][A-Za-z0-9._-]*)/([A-Za-z0-9._-]+)/pull/([1-9][0-9]{0,8})$`)

// ParsePullRequest parses a pull request URL strictly and checks that it
// belongs to the repository. Only https://github.com/<owner>/<repo>/pull/<n>
// is accepted: no user info, port, query, fragment, escape or trailing text.
// Owner and repository are compared without regard to case.
func ParsePullRequest(rawURL, repositoryURL string) (PullRequest, error) {
	repo, err := wire.ParseRepository(repositoryURL)
	if err != nil {
		return PullRequest{}, fmt.Errorf("repository URL: %w", err)
	}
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
	pr := PullRequest{Owner: m[1], Repo: m[2], Number: number}
	if !strings.EqualFold(pr.Owner, repo.Owner) || !strings.EqualFold(pr.Repo, repo.Name) {
		return PullRequest{}, errors.New("pull request is not in the repository of the project")
	}
	return pr, nil
}
