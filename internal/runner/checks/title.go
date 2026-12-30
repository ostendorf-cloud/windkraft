// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// TitleProblem returns "" for a pull request title that follows the rule, and
// a sentence that names the rule otherwise.
func TitleProblem(title string) string {
	if !wire.HasTaskNumber(title) {
		return ""
	}
	return fmt.Sprintf("the title %q holds a task number: a pull request title never holds \"#<digits>\" or ends with a number in brackets; the merge adds the number of the pull request", strings.TrimSpace(title))
}

// PullRequestTitle reads the title of a pull request with gh.
func (c *Checker) PullRequestTitle(ctx context.Context, pr PullRequest) (string, error) {
	out, err := c.Exec(ctx, "gh", "pr", "view", pr.URL(), "--json", "title")
	if err != nil {
		return "", err
	}
	if out.ExitCode != 0 {
		return "", ghError("gh pr view", out)
	}
	var st struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(out.Stdout), &st); err != nil {
		return "", fmt.Errorf("read gh pr view: %w", err)
	}
	return st.Title, nil
}
