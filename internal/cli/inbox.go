// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// SecretText says which login a caught secret asks a person to replace. No
// token can close the item, so it names the web app.
func SecretText(s gen.CaughtSecret) string {
	var text string
	switch s.Source {
	case gen.SecretSourceGithubLogin:
		text = fmt.Sprintf("Replace the GitHub login of %s.", s.Runner)
	case gen.SecretSourceRunnerToken:
		text = fmt.Sprintf("Replace the token of the runner %s.", s.Runner)
	case gen.SecretSourceVariable:
		text = fmt.Sprintf("Replace the value of the variable %s of %s.", s.Name, s.Runner)
	case gen.SecretSourcePattern:
		fallthrough
	default:
		text = fmt.Sprintf("Something like a %s was caught on %s. Replace it if it is real.", s.Name, s.Runner)
	}
	return text + " Close it in the web app."
}

// InProject tells whether an inbox item belongs to the project. A caught secret
// without a task belongs to none.
func InProject(i gen.InboxItem, projectID uuid.UUID) bool {
	return i.Task != nil && i.Task.ProjectId == projectID
}
