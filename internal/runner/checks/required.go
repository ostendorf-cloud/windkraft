// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The required status checks of the base branch. A required check that has not
// reported on the head commit counts as pending: without this, a look before
// its workflow started would end ok.

// actionsAppID is the ID of the app GitHub Actions.
const actionsAppID = 15368

// maxNamedChecks is the number of checks a detail names before it only counts
// them.
const maxNamedChecks = 10

// requiredCheck is one required status check. app is the app it is pinned to,
// 0 or below for none.
type requiredCheck struct {
	name string
	app  int64
}

// otherApp tells that only an app other than GitHub Actions can report it.
func (r requiredCheck) otherApp() bool { return r.app > 0 && r.app != actionsAppID }

// requiredList is what one check knows about the required checks.
type requiredList struct {
	// base is the branch the list was read for.
	base string
	read bool
	// checks is sorted by name and holds every name once.
	checks []requiredCheck
	// notes are one paragraph per source that could not be read.
	notes []string
	// missing are the required names the newest look did not find, and unseen
	// those it cannot see and does not wait for.
	missing, unseen []string
}

// requiredOf returns the required checks of base. It reads them once per check,
// and again only when the base branch changes. A source that cannot be read
// is left out: it never ends the check.
func (c *Checker) requiredOf(ctx context.Context, pr PullRequest, base string) []requiredCheck {
	l := c.required
	if l == nil {
		return nil
	}
	if l.read && l.base == base {
		return l.checks
	}
	*l = requiredList{base: base}
	sources := []struct {
		name string
		load func(context.Context, PullRequest, string) ([]requiredCheck, *refusal)
	}{
		{"the rulesets", c.rulesetChecks},
		{"the branch protection", c.protectionChecks},
	}
	var all []requiredCheck
	for _, s := range sources {
		var found []requiredCheck
		var ref *refusal
		if !branchName.MatchString(base) {
			ref = &refusal{text: "GitHub did not name a usable base branch"}
		} else {
			found, ref = s.load(ctx, pr, base)
		}
		if ctx.Err() != nil {
			// Nothing is known: the next look reads again.
			return nil
		}
		if ref == nil {
			all = append(all, found...)
			continue
		}
		branch := base
		if !branchName.MatchString(branch) {
			branch = "the base branch"
		}
		// A paragraph holds no line break, so no words of GitHub start a line.
		reason := strings.Join(strings.Fields(ref.reason()), " ")
		l.notes = append(l.notes, fmt.Sprintf("The required checks of %s could not be read from %s: %s A required check that is missing may not have been waited for.", branch, s.name, reason))
		if c.Logger != nil {
			c.Logger.Warn("required checks could not be read", "repository", pr.Owner+"/"+pr.Repo, "branch", base, "source", s.name, "reason", reason)
		}
	}
	l.checks, l.read = mergeRequired(all), true
	return l.checks
}

// mergeRequired sorts the checks by name and keeps every name once. A name
// stays pinned to another app only when every source pins it so.
func mergeRequired(all []requiredCheck) []requiredCheck {
	slices.SortStableFunc(all, func(a, b requiredCheck) int { return strings.Compare(a.name, b.name) })
	var out []requiredCheck
	for _, r := range all {
		switch n := len(out); {
		case n == 0 || out[n-1].name != r.name:
			out = append(out, r)
		case !r.otherApp():
			out[n-1].app = r.app
		}
	}
	return out
}

// readRequired is read that repeats a transient error.
func (c *Checker) readRequired(ctx context.Context, into any, path string) *refusal {
	for try := 1; ; try++ {
		ref := c.read(ctx, into, path)
		if ref == nil || !ref.transient || try >= c.maxErrors() || !sleep(ctx, c.Opts.Poll) {
			return ref
		}
	}
}

// rulesetChecks reads the required checks the rulesets hold for a branch.
func (c *Checker) rulesetChecks(ctx context.Context, pr PullRequest, base string) ([]requiredCheck, *refusal) {
	var out []requiredCheck
	for page := 1; ; page++ {
		var rules []struct {
			Type       string `json:"type"`
			Parameters struct {
				Checks []struct {
					Context       string `json:"context"`
					IntegrationID int64  `json:"integration_id"`
				} `json:"required_status_checks"`
			} `json:"parameters"`
		}
		path := "repos/" + pr.Owner + "/" + pr.Repo + "/rules/branches/" + base + "?per_page=100&page=" + strconv.Itoa(page)
		if ref := c.readRequired(ctx, &rules, path); ref != nil {
			return nil, ref
		}
		for _, rule := range rules {
			if rule.Type != "required_status_checks" {
				continue
			}
			for _, ch := range rule.Parameters.Checks {
				out = append(out, requiredCheck{name: ch.Context, app: ch.IntegrationID})
			}
		}
		if len(rules) < 100 {
			return out, nil
		}
	}
}

// protectionChecks reads the required checks of the classic branch protection.
func (c *Checker) protectionChecks(ctx context.Context, pr PullRequest, base string) ([]requiredCheck, *refusal) {
	var body struct {
		Protection struct {
			Required struct {
				Level    string   `json:"enforcement_level"`
				Contexts []string `json:"contexts"`
				Checks   []struct {
					Context string `json:"context"`
					AppID   int64  `json:"app_id"`
				} `json:"checks"`
			} `json:"required_status_checks"`
		} `json:"protection"`
	}
	if ref := c.readRequired(ctx, &body, "repos/"+pr.Owner+"/"+pr.Repo+"/branches/"+base); ref != nil {
		return nil, ref
	}
	required := body.Protection.Required
	if required.Level == "off" {
		return nil, nil
	}
	var out []requiredCheck
	pinned := map[string]bool{}
	for _, ch := range required.Checks {
		out = append(out, requiredCheck{name: ch.Context, app: ch.AppID})
		pinned[ch.Context] = true
	}
	// contexts repeats the names of checks without their app.
	for _, name := range required.Contexts {
		if !pinned[name] {
			out = append(out, requiredCheck{name: name})
		}
	}
	return out, nil
}

// compare returns the required names that are not among reported and keeps them
// for the detail. With rest, the list cannot show checks of other apps: those
// are not waited for.
func (l *requiredList) compare(reported map[string]bool, rest bool) []string {
	if l == nil {
		return nil
	}
	l.missing, l.unseen = nil, nil
	for _, r := range l.checks {
		switch {
		case reported[r.name]:
		case rest && r.otherApp():
			l.unseen = append(l.unseen, r.name)
		default:
			l.missing = append(l.missing, r.name)
		}
	}
	return l.missing
}

// jobNames reads the names of the jobs of the runs, of every attempt: a repeat
// must make no check look missing.
func (c *Checker) jobNames(ctx context.Context, pr PullRequest, runs []workflowRun) ([]string, error) {
	var names []string
	for _, r := range runs {
		for page := 1; ; page++ {
			var body struct {
				Jobs []struct {
					Name string `json:"name"`
				} `json:"jobs"`
			}
			path := actionsPath(pr) + "/" + strconv.FormatInt(r.ID, 10) + "/jobs?filter=all&per_page=100&page=" + strconv.Itoa(page)
			if err := c.api(ctx, &body, path); err != nil {
				return nil, err
			}
			for _, j := range body.Jobs {
				names = append(names, j.Name)
			}
			if len(body.Jobs) < 100 {
				break
			}
		}
	}
	return names, nil
}

// nameList names at most maxNamedChecks of the checks and counts the others.
func nameList(names []string) string {
	shown := make([]string, min(len(names), maxNamedChecks))
	for i := range shown {
		shown[i] = oneLine(names[i])
	}
	text := strings.Join(shown, ", ")
	if more := len(names) - len(shown); more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	return text
}

// timeoutLine names the required checks a timeout still waited for.
func (l *requiredList) timeoutLine() string {
	if len(l.missing) == 0 {
		return ""
	}
	return "Required checks that have not reported: " + nameList(l.missing) + "."
}

// addTo puts the notes about the required checks below the detail, each in a
// paragraph of its own: ParseCheckDetail reads names up to the end of a line.
func (l *requiredList) addTo(detail string) string {
	paragraphs := slices.Clone(l.notes)
	if len(l.unseen) > 0 {
		paragraphs = append(paragraphs, "Not waited for, because the token of gh cannot see it: "+nameList(l.unseen)+".")
	}
	if detail != "" {
		paragraphs = append([]string{detail}, paragraphs...)
	}
	return strings.Join(paragraphs, "\n\n")
}
