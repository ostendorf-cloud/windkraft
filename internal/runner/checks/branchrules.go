// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// Why GitHub blocks a merge although every check passed. The rules are read only
// after GitHub refused the merge: GitHub decides, and this names the reason. An
// open alert of code scanning is a failure like a red check, because an agent can
// fix the code. Nothing here dismisses an alert.

const (
	// maxNamedAlerts is the number of alerts a detail names before it only counts
	// them.
	maxNamedAlerts = 10
	// maxPathRunes bounds the path of a file in a detail.
	maxPathRunes = 300
)

// scanningRights follows a refusal of GitHub that names missing rights.
const scanningRights = "The token of gh on the runner needs Code scanning alerts: read."

// branchRule is one rule the rulesets hold for a branch.
type branchRule struct {
	Type       string `json:"type"`
	Parameters struct {
		Checks []struct {
			Context       string `json:"context"`
			IntegrationID int64  `json:"integration_id"`
		} `json:"required_status_checks"`
		Tools []scanningTool `json:"code_scanning_tools"`
	} `json:"parameters"`
}

// scanningTool is a tool of a code scanning rule with its two thresholds.
type scanningTool struct {
	Name     string `json:"tool"`
	Alerts   string `json:"alerts_threshold"`
	Security string `json:"security_alerts_threshold"`
}

type scanningAlert struct {
	Number int64 `json:"number"`
	Rule   struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Security string `json:"security_severity_level"`
	} `json:"rule"`
	Tool struct {
		Name string `json:"name"`
	} `json:"tool"`
	Instance struct {
		Location struct {
			Path string `json:"path"`
			Line int    `json:"start_line"`
		} `json:"location"`
	} `json:"most_recent_instance"`
}

// The severities each threshold of a rule takes in. A threshold that is missing
// here, such as none, takes in nothing.
var (
	alertThresholds = map[string][]string{
		"errors":              {"error"},
		"errors_and_warnings": {"error", "warning"},
		"all":                 {"error", "warning", "note"},
	}
	securityThresholds = map[string][]string{
		"critical":         {"critical"},
		"high_or_higher":   {"critical", "high"},
		"medium_or_higher": {"critical", "high", "medium"},
		"all":              {"critical", "high", "medium", "low"},
	}
)

// blocks tells whether the rule of the tool blocks a merge for the alert. A
// security alert has both severities, and one of them is enough.
func (t scanningTool) blocks(a scanningAlert) bool {
	return t.Name == a.Tool.Name &&
		(slices.Contains(alertThresholds[t.Alerts], a.Rule.Severity) ||
			slices.Contains(securityThresholds[t.Security], a.Rule.Security))
}

// harmlessRules are the kinds of rules that never block a squash merge.
var harmlessRules = []string{"creation", "deletion", "non_fast_forward", "required_linear_history"}

// branchRules reads the rules the rulesets hold for a branch, all pages.
func (c *Checker) branchRules(ctx context.Context, pr PullRequest, base string) ([]branchRule, *refusal) {
	return readList[branchRule](ctx, c, "repos/"+pr.Owner+"/"+pr.Repo+"/rules/branches/"+base+"?")
}

// openAlerts reads the open alerts of a pull request, all pages. GitHub leaves
// out those that the base branch has too.
func (c *Checker) openAlerts(ctx context.Context, pr PullRequest) ([]scanningAlert, *refusal) {
	return readList[scanningAlert](ctx, c, "repos/"+pr.Owner+"/"+pr.Repo+"/code-scanning/alerts?state=open&pr="+strconv.Itoa(pr.Number)+"&")
}

// readList reads every page of a plain list of GitHub. path ends where the
// parameters of the page follow.
func readList[T any](ctx context.Context, c *Checker, path string) ([]T, *refusal) {
	var all []T
	for page := 1; ; page++ {
		var items []T
		if ref := c.readRequired(ctx, &items, path+"per_page=100&page="+strconv.Itoa(page)); ref != nil {
			return nil, ref
		}
		all = append(all, items...)
		if len(items) < 100 {
			return all, nil
		}
	}
}

// refusedMerge adds to res, the answer for a refused merge, why GitHub blocks the
// pull request. With an open alert the answer becomes the one for a red check.
func (c *Checker) refusedMerge(ctx context.Context, pr PullRequest, base string, res Result) Result {
	st, err := repeatRead(ctx, c, func(ctx context.Context) (mergeState, error) { return c.mergeState(ctx, pr) })
	if err == nil && st.State == "OPEN" && st.IsDraft {
		c.kept.draft = true
		return res
	}
	if err != nil || st.State != "OPEN" || st.Status != mergeBlocked {
		return res
	}
	text, alerts := c.whyBlocked(ctx, pr, base, st.Review)
	switch {
	case alerts:
		return Result{Outcome: wire.OutcomeFailed, Detail: text}
	case text != "":
		res.Detail += "\n\n" + text
	}
	return res
}

// whyBlocked says which rules of the base branch can block the pull request.
// alerts tells that open alerts of code scanning do: the text then begins like
// that of a red check and names them. The text is empty when nothing is known.
func (c *Checker) whyBlocked(ctx context.Context, pr PullRequest, base, review string) (text string, alerts bool) {
	if !branchName.MatchString(base) {
		return "", false
	}
	rules, ref := c.branchRules(ctx, pr, base)
	if ref != nil {
		return "The rules of " + base + " could not be read: " + quoted(ref), false
	}
	var kinds []string
	var tools []scanningTool
	for _, rule := range rules {
		tools = append(tools, rule.Parameters.Tools...)
		if !slices.Contains(harmlessRules, rule.Type) && !slices.Contains(kinds, rule.Type) {
			kinds = append(kinds, rule.Type)
		}
	}
	if len(kinds) == 0 {
		return "", false
	}
	var paragraphs []string
	if len(tools) > 0 {
		open, ref := c.openAlerts(ctx, pr)
		blocking := slices.DeleteFunc(open, func(a scanningAlert) bool {
			return !slices.ContainsFunc(tools, func(t scanningTool) bool { return t.blocks(a) })
		})
		if len(blocking) > 0 {
			return alertsDetail(pr, base, blocking), true
		}
		likely := "The likely reason is the code scanning rule of " + base + " for " + toolNames(tools) + "."
		if ref != nil {
			likely += " The alerts of the pull request could not be read: " + quoted(ref)
			if strings.Contains(ref.text, "Resource not accessible") || strings.Contains(ref.text, "not authorized") {
				likely += " " + scanningRights
			}
		} else {
			likely += " No open alert reaches its threshold, so an analysis may be missing or still running."
		}
		paragraphs = append(paragraphs, likely)
	}
	for i, kind := range kinds {
		if kind == "pull_request" && review != "" && review != "APPROVED" {
			kinds[i] += " (review decision " + review + ")"
		}
	}
	paragraphs = append(paragraphs, "Rules of "+base+" that can block a merge: "+wire.DefuseCheckDetail(nameList(kinds))+". GitHub does not say which of them is not met.")
	return strings.Join(paragraphs, "\n\n"), false
}

// alertsDetail names the alerts, each with its rule, file, line and link. The
// link is built from the checked pull request and the number of the alert.
func alertsDetail(pr PullRequest, base string, alerts []scanningAlert) string {
	var names, items []string
	for _, a := range alerts {
		if name := "code scanning (" + oneLine(a.Tool.Name) + ")"; !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, a := range alerts[:min(len(alerts), maxNamedAlerts)] {
		item := oneLine(a.Rule.ID)
		if at := a.Instance.Location; at.Path != "" {
			item += fmt.Sprintf(" in %s, line %d", cutLine(at.Path, maxPathRunes), at.Line)
		}
		items = append(items, wire.DefuseCheckDetail(item)+fmt.Sprintf(": https://github.com/%s/%s/security/code-scanning/%d", pr.Owner, pr.Repo, a.Number))
	}
	if more := len(alerts) - len(items); more > 0 {
		items = append(items, fmt.Sprintf("and %d more", more))
	}
	return wire.CheckDetailFailed + wire.DefuseCheckDetail(strings.Join(names, ", ")) +
		"\n\nGitHub blocks the merge into " + base + " because of open code scanning alerts:\n\n- " + strings.Join(items, "\n- ") +
		"\n\nFix the code of each alert. An agent never dismisses an alert."
}

func toolNames(tools []scanningTool) string {
	var names []string
	for _, t := range tools {
		if !slices.Contains(names, t.Name) {
			names = append(names, t.Name)
		}
	}
	return wire.DefuseCheckDetail(nameList(names))
}

// quoted returns the words of GitHub as one sentence on one line.
func quoted(ref *refusal) string {
	return wire.DefuseCheckDetail(strings.TrimRight(strings.Join(strings.Fields(ref.text), " "), ". ") + ".")
}
