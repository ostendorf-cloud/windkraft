// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// A failure with red checks gets notes below its detail: the failing test lines
// of a job and how the same job ended on the base branch. They state facts and
// never call a check a flake. Every lookup is best effort: one that does not
// work drops its lines and changes nothing else.

const (
	// historyRuns is the number of completed runs of a workflow looked at.
	historyRuns = 6
	// maxTestLines and maxTestLineRunes bound the test lines of one check.
	maxTestLines     = 10
	maxTestLineRunes = 200
	// maxRedDetailed is the number of red checks that get notes.
	maxRedDetailed = 3
	// maxDetail is the length the notes may fill a detail up to, in bytes.
	maxDetail = 4 << 10
)

// jobLink is the link of a check of GitHub Actions to its job.
var jobLink = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/actions/runs/[1-9][0-9]{0,17}/job/([1-9][0-9]{0,17})$`)

var (
	// logTime is the time gh puts in front of every line of a log. The first
	// line of a log starts with a byte order mark.
	logTime = regexp.MustCompile(`^\x{FEFF}?\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2}) ?`)
	// ansiCode colors the output of test tools such as vitest.
	ansiCode = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	// failLine is the summary line of a failure of go test and vitest.
	failLine = regexp.MustCompile(`^\s*FAIL\s`)
)

// jobOfLink returns the ID of the job a link of the repository names, or 0 for
// any other link.
func jobOfLink(pr PullRequest, link string) int64 {
	m := jobLink.FindStringSubmatch(link)
	if m == nil || !strings.EqualFold(m[1], pr.Owner) || !strings.EqualFold(m[2], pr.Repo) {
		return 0
	}
	id, err := strconv.ParseInt(m[3], 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// addRedNotes puts the notes of the red checks below the detail of a failure.
// It never waits for the API limit of GitHub: a refused call drops its lines.
func (c *Checker) addRedNotes(ctx context.Context, pr PullRequest, res Result) Result {
	if res.Outcome != wire.OutcomeFailed || len(res.red) == 0 {
		return res
	}
	notes := c.redNotes(ctx, pr, res.base, res.red)
	if ctx.Err() != nil {
		return res
	}
	// The notes take what the rest of the detail leaves, in whole lines.
	room := maxDetail - len(c.required.addTo(res.Detail))
	text := ""
	for _, line := range strings.SplitAfter(notes, "\n") {
		if len(text)+len(line) > room {
			break
		}
		text += line
	}
	if text = strings.TrimRight(text, "\n"); text != "" {
		res.Detail += "\n\n" + text
	}
	return res
}

// redNotes returns one paragraph for each of the first red checks that are jobs
// of GitHub Actions, followed by its test lines as a Markdown code block.
func (c *Checker) redNotes(ctx context.Context, pr PullRequest, base string, red []redCheck) string {
	var paragraphs []string
	histories := map[string][]map[string]bool{}
	seen := map[redCheck]bool{}
	detailed := 0
	for _, ch := range red {
		// A workflow that runs for two events lists a job twice.
		key := redCheck{name: ch.name, workflow: ch.workflow}
		if ch.job == 0 || seen[key] {
			continue
		}
		if detailed == maxRedDetailed {
			break
		}
		seen[key] = true
		detailed++

		history := ""
		if base != "" && ch.workflow != "" {
			runs, ok := histories[ch.workflow]
			if !ok {
				runs = c.baseRuns(ctx, pr, ch.workflow, base)
				histories[ch.workflow] = runs
			}
			history = historyLine(runs, ch.name, ch.workflow, base)
		}
		lines := c.testLines(ctx, pr, ch.job)
		if history == "" && len(lines) == 0 {
			continue
		}
		head := oneLine(ch.name)
		if ch.workflow != "" {
			head += " (workflow " + oneLine(ch.workflow) + ")"
		}
		head += ":"
		if history != "" {
			head += " " + history
		}
		paragraphs = append(paragraphs, wire.DefuseCheckDetail(head))
		if len(lines) > 0 {
			paragraphs = append(paragraphs, "    "+strings.Join(lines, "\n    "))
		}
	}
	return strings.Join(paragraphs, "\n\n")
}

// testLines returns the first lines of the log of a job that name a failed test.
func (c *Checker) testLines(ctx context.Context, pr PullRequest, job int64) []string {
	out, ok := c.lookup(ctx, "run", "view", "--job", strconv.FormatInt(job, 10), "--repo", pr.Owner+"/"+pr.Repo, "--log-failed")
	if !ok {
		return nil
	}
	var lines []string
	for line := range strings.Lines(out) {
		// Each line is the job, the step and the text, separated by tabs.
		fields := strings.SplitN(strings.TrimRight(line, "\r\n"), "\t", 3)
		if len(fields) < 3 {
			continue
		}
		text := logTime.ReplaceAllString(fields[2], "")
		text = strings.Map(func(r rune) rune {
			if r != '\t' && (unicode.IsControl(r) || r == '\u2028' || r == '\u2029') {
				return -1
			}
			return r
		}, ansiCode.ReplaceAllString(text, ""))
		if !strings.Contains(text, "--- FAIL:") && !failLine.MatchString(text) {
			continue
		}
		text = wire.DefuseCheckDetail(text)
		if runes := []rune(text); len(runes) > maxTestLineRunes {
			text = string(runes[:maxTestLineRunes])
		}
		lines = append(lines, text)
		if len(lines) == maxTestLines {
			break
		}
	}
	return lines
}

// baseRuns returns, for each of the last completed runs of a workflow on the
// base branch, whether each of its jobs passed. Skipped jobs are left out. It
// returns nil when a lookup does not work, so that no count rests on a part of
// the runs, and an empty list when there is no run.
func (c *Checker) baseRuns(ctx context.Context, pr PullRequest, workflow, base string) []map[string]bool {
	repo := pr.Owner + "/" + pr.Repo
	out, ok := c.lookup(ctx, "run", "list", "--repo", repo, "--workflow", workflow, "--branch", base,
		"--status", "completed", "--limit", strconv.Itoa(historyRuns), "--json", "databaseId")
	var list []struct {
		ID int64 `json:"databaseId"`
	}
	if !ok || json.Unmarshal([]byte(out), &list) != nil {
		return nil
	}
	runs := []map[string]bool{}
	for _, r := range list {
		out, ok := c.lookup(ctx, "run", "view", strconv.FormatInt(r.ID, 10), "--repo", repo, "--json", "jobs")
		var body struct {
			Jobs []struct {
				Name       string `json:"name"`
				Conclusion string `json:"conclusion"`
			} `json:"jobs"`
		}
		if !ok || json.Unmarshal([]byte(out), &body) != nil {
			return nil
		}
		passed := map[string]bool{}
		for _, j := range body.Jobs {
			if j.Conclusion == "skipped" {
				continue
			}
			before, found := passed[j.Name]
			passed[j.Name] = j.Conclusion == "success" && (before || !found)
		}
		runs = append(runs, passed)
	}
	return runs
}

// historyLine says in how many of the runs that have the job it passed, or that
// none of them ran it. It is empty when the runs are not known.
func historyLine(runs []map[string]bool, name, workflow, base string) string {
	if runs == nil {
		return ""
	}
	total, passed := 0, 0
	for _, run := range runs {
		if ok, found := run[name]; found {
			total++
			if ok {
				passed++
			}
		}
	}
	workflow = oneLine(workflow)
	switch {
	case len(runs) == 0:
		return fmt.Sprintf("no completed run of %s on %s.", workflow, base)
	case total == 0:
		return fmt.Sprintf("this job did not run in the last %s of %s on %s.", completedRuns(len(runs)), workflow, base)
	}
	return fmt.Sprintf("this job passed in %d of the last %s of %s on %s.", passed, completedRuns(total), workflow, base)
}

// completedRuns names a number of completed runs.
func completedRuns(n int) string {
	if n == 1 {
		return "1 completed run"
	}
	return fmt.Sprintf("%d completed runs", n)
}

// lookup runs gh for a note and returns its output when it ended well. It goes
// past the limiter of the check, so it never waits.
func (c *Checker) lookup(ctx context.Context, args ...string) (string, bool) {
	if ctx.Err() != nil {
		return "", false
	}
	out, err := c.limit.exec(ctx, "gh", args...)
	return out.Stdout, err == nil && out.ExitCode == 0
}
