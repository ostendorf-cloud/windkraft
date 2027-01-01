// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// removalClass tells why the merge queue removed a pull request, as far as the
// jobs of GitHub Actions show it. A higher class outweighs a lower one.
type removalClass int

const (
	// removalUnknown is a removal the jobs do not explain.
	removalUnknown removalClass = iota
	// removalInterrupted: a job ended without a failed step, so no test failed.
	removalInterrupted
	// removalTestFailed: a step of a job failed.
	removalTestFailed
)

const maxJobNameRunes = 100

// maxNamedJobs is the number of jobs a removal names before it only counts them.
const maxNamedJobs = 10

type workflowJob struct {
	ID         int64  `json:"id"`
	RunID      int64  `json:"run_id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Steps      []struct {
		Conclusion string `json:"conclusion"`
	} `json:"steps"`
}

func classifyJob(j workflowJob) removalClass {
	if j.Status != "completed" {
		return removalUnknown
	}
	switch j.Conclusion {
	case "failure", "timed_out", "cancelled": // spelling-ok: the value GitHub sends
	default:
		return removalUnknown
	}
	for _, s := range j.Steps {
		if s.Conclusion == "failure" {
			return removalTestFailed
		}
	}
	// A job that failed without a failed step lost its machine.
	return removalInterrupted
}

// classifyJobs returns the class of a removal and all jobs with a class, the
// highest class first and otherwise in the given order. The class of the
// removal is that of the first job.
func classifyJobs(jobs []workflowJob) (removalClass, []workflowJob) {
	var classed []workflowJob
	for _, j := range jobs {
		if classifyJob(j) != removalUnknown {
			classed = append(classed, j)
		}
	}
	if len(classed) == 0 {
		return removalUnknown, nil
	}
	slices.SortStableFunc(classed, func(a, b workflowJob) int { return cmp.Compare(classifyJob(b), classifyJob(a)) })
	return classifyJob(classed[0]), classed
}

// errTooManyJobs tells that a run has more jobs than one page holds. Looking
// again does not change that.
var errTooManyJobs = errors.New("a run has more than 100 jobs")

// queueJobs reads the jobs of the newest merge queue run of every workflow of a
// commit. Runs that succeeded are left out.
func (c *Checker) queueJobs(ctx context.Context, pr PullRequest, sha string) ([]workflowJob, error) {
	base := actionsPath(pr)
	runs, err := workflowRuns(pr, sha, c.getter(ctx))
	if err != nil {
		return nil, err
	}
	queued := slices.DeleteFunc(runs, func(r workflowRun) bool { return r.Event != "merge_group" })
	newest := newestRuns(queued)
	slices.SortFunc(newest, func(a, b workflowRun) int { return cmp.Compare(a.WorkflowID, b.WorkflowID) })

	var jobs []workflowJob
	for _, r := range newest {
		if r.Status == "completed" && r.Conclusion == "success" {
			continue
		}
		var page struct {
			TotalCount int           `json:"total_count"`
			Jobs       []workflowJob `json:"jobs"`
		}
		if err := c.api(ctx, &page, base+"/"+strconv.FormatInt(r.ID, 10)+"/jobs?per_page=100"); err != nil {
			return nil, err
		}
		if page.TotalCount > 100 || len(page.Jobs) > 100 {
			return nil, errTooManyJobs
		}
		for _, j := range page.Jobs {
			j.RunID = r.ID
			jobs = append(jobs, j)
		}
	}
	return jobs, nil
}

// classifyRemoval reads why the merge queue removed the pull request and
// returns the class with the list that names the jobs and links to them and to
// their runs. The jobs can lag behind the removal, so it looks again when they explain nothing yet.
// Every doubt ends as removalUnknown.
func (c *Checker) classifyRemoval(ctx context.Context, pr PullRequest, q queue) (removalClass, string) {
	// The commit goes into a path, so only a SHA is accepted.
	if !strings.EqualFold(q.Reason, "failed_checks") || !wire.IsCommit(q.BeforeCommit) {
		return removalUnknown, ""
	}
	for look := 1; ; look++ {
		jobs, err := c.queueJobs(ctx, pr, q.BeforeCommit)
		if errors.Is(err, errTooManyJobs) {
			break
		}
		if err == nil {
			if class, classed := classifyJobs(jobs); class != removalUnknown {
				return class, jobList(pr, classed)
			}
		}
		if look >= c.maxErrors() || !sleep(ctx, c.Opts.Poll) {
			break
		}
	}
	return removalUnknown, ""
}

// jobList is a Markdown list of at most maxNamedJobs of the jobs, the number of
// the others, and a link to every run that has one of the jobs.
func jobList(pr PullRequest, jobs []workflowJob) string {
	var items []string
	for _, j := range jobs[:min(len(jobs), maxNamedJobs)] {
		items = append(items, jobLine(pr, classifyJob(j), j))
	}
	switch more := len(jobs) - maxNamedJobs; {
	case more == 1:
		items = append(items, "1 more job failed or was interrupted.")
	case more > 1:
		items = append(items, fmt.Sprintf("%d more jobs failed or were interrupted.", more))
	}
	var runs []int64
	for _, j := range jobs {
		if !slices.Contains(runs, j.RunID) {
			runs = append(runs, j.RunID)
			items = append(items, fmt.Sprintf("Merge queue run: https://github.com/%s/%s/actions/runs/%d", pr.Owner, pr.Repo, j.RunID))
		}
	}
	return "- " + strings.Join(items, "\n- ")
}

// jobLine builds the link from the checked pull request and the numeric ids,
// never from an address in the answer.
func jobLine(pr PullRequest, class removalClass, j workflowJob) string {
	what := "was interrupted before a test failed"
	if class == removalTestFailed {
		what = "has a failed step"
	}
	return fmt.Sprintf("The job %s %s: https://github.com/%s/%s/actions/runs/%d/job/%d",
		oneLine(j.Name), what, pr.Owner, pr.Repo, j.RunID, j.ID)
}

// oneLine keeps a name from GitHub on its line and short.
func oneLine(s string) string { return cutLine(s, maxJobNameRunes) }

// cutLine keeps a text from GitHub on its line and cuts it after limit runes.
func cutLine(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
	if runes := []rune(s); len(runes) > limit {
		return string(runes[:limit]) + "..."
	}
	return s
}
