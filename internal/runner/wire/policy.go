// SPDX-License-Identifier: Elastic-2.0

package wire

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// repositoryEntry is the form of an entry of the list of repositories.
var repositoryEntry = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*(/[A-Za-z0-9._-]+)?$`)

// FeatureRepositories is the feature of the hello of a runner that reports its list of
// repositories. The server places runs and checks of tasks and runs of opinion rounds by
// that list. Without the feature the list of a hello says nothing: the server places no run
// of an opinion round on such a runner, and the runner compares the others by itself.
const FeatureRepositories = "repositories"

// MaxAllowedRepositories is how many entries the list of a hello holds at most.
const MaxAllowedRepositories = 1000

// Policy is what this runner accepts from the server beyond the contract.
type Policy struct {
	// Repositories limits the repositories: entries are "owner" or "owner/repository". Empty allows all.
	Repositories []string
}

// ValidatePolicy checks the entries of a configuration.
func ValidatePolicy(p Policy) error {
	var errs []error
	for _, r := range p.Repositories {
		if !repositoryEntry.MatchString(r) {
			errs = append(errs, fmt.Errorf("allowed repository %q is not owner or owner/repository", r))
		}
	}
	return errors.Join(errs...)
}

// RepositoryAllowed reports whether the list allows the repository.
func (p Policy) RepositoryAllowed(r Repository) bool {
	if len(p.Repositories) == 0 {
		return true
	}
	for _, entry := range p.Repositories {
		if strings.EqualFold(entry, r.Owner) || strings.EqualFold(entry, r.Slug()) {
			return true
		}
	}
	return false
}
