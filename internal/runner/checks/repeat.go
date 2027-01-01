// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/textcut"
)

// Failed checks run again once for a head commit. GitHub holds the state: a
// workflow run with an attempt above 1 has had its repeat, so a restart of the
// runner changes nothing.

// rightsHint follows a refusal of GitHub that names missing rights.
const rightsHint = "The token of gh on the runner needs Actions: read and write."

// passedOnRepeat begins the text of checks that pass on their repeat.
const passedOnRepeat = wire.CheckDetailPassedOnRepeat

// maxReason bounds the words of GitHub in a result.
const maxReason = 500

// runLink is the link of a check of GitHub Actions to its workflow run.
var runLink = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/actions/runs/([1-9][0-9]{0,17})(?:[/?#].*)?$`)

var httpStatus = regexp.MustCompile(`HTTP ([0-9]{3})`)

// runOfLink returns the ID of the workflow run a link of the repository names,
// or 0 for any other link.
func runOfLink(pr PullRequest, link string) int64 {
	m := runLink.FindStringSubmatch(link)
	if m == nil || !strings.EqualFold(m[1], pr.Owner) || !strings.EqualFold(m[2], pr.Repo) {
		return 0
	}
	id, err := strconv.ParseInt(m[3], 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// refusal is a call of GitHub that did not work, in the words of GitHub.
type refusal struct {
	text string
	// transient tells that the same call can work at the next look: a server
	// error, a rate limit or the network.
	transient bool
}

func (r *refusal) reason() string {
	text := strings.TrimRight(r.text, ". ") + "."
	for _, rights := range []string{"Resource not accessible", "Must have admin rights"} {
		if strings.Contains(r.text, rights) {
			return text + " " + rightsHint
		}
	}
	return text
}

// request calls gh api with args and returns what GitHub answered.
func (c *Checker) request(ctx context.Context, args ...string) (string, *refusal) {
	out, err := c.Exec(ctx, "gh", append([]string{"api"}, args...)...)
	if err != nil {
		return "", &refusal{text: err.Error(), transient: true}
	}
	if out.ExitCode == 0 {
		return out.Stdout, nil
	}
	text := strings.TrimSpace(out.Stderr)
	if text == "" {
		text = strings.TrimSpace(out.Stdout)
	}
	text = strings.TrimPrefix(text, "gh: ")
	if len(text) > maxReason {
		text = strings.ToValidUTF8(textcut.Prefix(text, maxReason), "")
	}
	return "", &refusal{text: text, transient: transient(out.Stderr + out.Stdout)}
}

// transient tells from the words of a failed call of gh that the same call can
// work at the next look: a server error, a rate limit or the network.
func transient(text string) bool {
	status := 0
	if m := httpStatus.FindStringSubmatch(text); m != nil {
		status, _ = strconv.Atoi(m[1])
	}
	// No status at all means that no answer of GitHub arrived.
	return status == 0 || status == 429 || status >= 500 || strings.Contains(strings.ToLower(text), "rate limit")
}

func (r *refusal) Error() string { return r.text }

func (c *Checker) read(ctx context.Context, into any, path string) *refusal {
	body, ref := c.request(ctx, path)
	if ref != nil {
		return ref
	}
	if err := json.Unmarshal([]byte(body), into); err != nil {
		return &refusal{text: "read gh api: " + err.Error(), transient: true}
	}
	return nil
}

func actionsPath(pr PullRequest) string {
	return "repos/" + pr.Owner + "/" + pr.Repo + "/actions/runs"
}

// repeatWait is what one wait knows about the repeat of the current head.
type repeatWait struct {
	onRepeat func([]string)
	// head is the commit all the fields below belong to.
	head string
	// asked holds, for every run whose repeat this wait requested and GitHub
	// took, the names of its red checks.
	asked map[int64][]string
	// todo holds the runs whose request has to be made, with their red checks.
	todo map[int64][]string
	// failure is the answer for the red checks the requests of todo are for.
	failure Result
	// names are the checks that run again now.
	names     []string
	announced bool
	// postErrors and readErrors count failed looks in a row.
	postErrors, readErrors int
}

// reset forgets what belongs to the last head commit. After a change of the
// head it always tells that no repeat runs: an earlier wait, before a restart of
// the runner, can have announced one.
func (w *repeatWait) reset(head string) {
	if w.head != "" && w.onRepeat != nil {
		w.onRepeat(nil)
	}
	*w = repeatWait{onRepeat: w.onRepeat, head: head}
}

// announce tells the names of the checks that run again, once.
func (w *repeatWait) announce() {
	if w.announced || w.onRepeat == nil {
		return
	}
	w.announced = true
	w.onRepeat(slices.Clone(w.names))
}

// settle answers for a list of checks without a pending one, and with a red one
// when a required check is missing. It looks at the
// workflow runs of the head commit before it believes the list.
func (c *Checker) settle(ctx context.Context, pr PullRequest, st prState, v verdict, w *repeatWait) (Result, bool) {
	failed := func(detail string) (Result, bool) {
		return Result{Outcome: wire.OutcomeFailed, Detail: detail}, true
	}
	red := func(suffix string) (Result, bool) {
		res := c.redFailed(ctx, pr, st, v)
		res.Detail += suffix
		return res, true
	}
	green := Result{Outcome: wire.OutcomeOK}
	if !wire.IsCommit(st.HeadSHA) {
		if len(v.red) == 0 {
			return green, true
		}
		return red("")
	}

	// All runs of the commit, not grouped by workflow: one workflow can have a
	// push run and a pull request run.
	pages := 0
	all, err := workflowRuns(pr, st.HeadSHA, func(into any, path string) error {
		pages++
		ref := c.read(ctx, into, path)
		if ref == nil {
			return nil
		}
		// Behind a first page even a refusal leaves a part of the list, which
		// must not end green.
		ref.transient = ref.transient || pages > 1
		return ref
	})
	if err != nil {
		var ref *refusal
		if !errors.As(err, &ref) {
			// The list is not complete.
			ref = &refusal{text: err.Error(), transient: true}
		}
		if ref.transient {
			w.readErrors++
			if w.readErrors < c.maxErrors() {
				return Result{}, false
			}
		}
		switch {
		case len(v.red) > 0 && len(w.asked) > 0:
			return red(wire.CheckDetailRepeatUnknown + ref.reason())
		case len(v.red) > 0:
			return red(wire.CheckDetailNotRepeated + ref.reason())
		case len(w.asked) > 0:
			return failed("The result of the repeat could not be read: " + ref.reason())
		case ref.transient:
			return Result{Outcome: wire.OutcomeError, Detail: ref.reason()}, true
		default:
			return green, true
		}
	}
	w.readErrors = 0

	runs := map[int64]workflowRun{}
	repeated, running := false, false
	for _, r := range all {
		runs[r.ID] = r
		_, asked := w.asked[r.ID]
		switch {
		case r.RunAttempt > 1:
			repeated = true
			running = running || r.Status != "completed"
		case asked:
			// GitHub still shows the result before the repeat.
			running = true
		}
	}
	if running {
		if len(w.asked) == 0 && !w.announced {
			// The repeat was requested before this wait, or by a person.
			w.names = c.failedFirst(ctx, pr, v.source, runs, nil)
		}
		if len(w.names) > 0 {
			w.announce()
		}
		return Result{}, false
	}
	// A required check can still report while a run of the commit goes on. Once
	// all ended it may never come, and the red checks get their answer.
	if len(v.missing) > 0 && slices.ContainsFunc(all, func(r workflowRun) bool { return r.Status != "completed" }) {
		return Result{}, false
	}

	if len(v.red) == 0 {
		if names := c.failedFirst(ctx, pr, v.source, runs, w.asked); repeated && len(names) > 0 {
			green.Detail = passedOnRepeat + strings.Join(names, ", ") + "."
		}
		return green, true
	}

	for _, ch := range v.red {
		if runs[ch.run].RunAttempt > 1 {
			suffix := wire.CheckDetailRepeatedOnce
			passed := slices.DeleteFunc(c.failedFirst(ctx, pr, v.source, runs, w.asked), func(name string) bool {
				return slices.ContainsFunc(v.red, func(ch redCheck) bool { return ch.name == name })
			})
			if len(passed) > 0 {
				suffix += wire.CheckDetailAlsoPassed + strings.Join(passed, ", ") + "."
			}
			return red(suffix)
		}
	}

	// All or nothing: the task goes back anyway when one red check stays red.
	var foreign []string
	open := false
	todo := map[int64][]string{}
	for _, ch := range v.red {
		r, ok := runs[ch.run]
		if !ok || ch.run == 0 {
			foreign = append(foreign, ch.name)
			continue
		}
		open = open || r.Status != "completed"
		todo[ch.run] = append(todo[ch.run], ch.name)
	}
	if len(foreign) > 0 {
		verb := " does not come from GitHub Actions."
		if len(foreign) > 1 {
			verb = " do not come from GitHub Actions."
		}
		return red(wire.CheckDetailNotRepeated + strings.Join(foreign, ", ") + verb)
	}
	if open {
		// GitHub has jobs of the run that the list does not show yet, and it
		// repeats only a completed run.
		return Result{}, false
	}
	w.todo = todo
	if w.asked == nil {
		w.asked = map[int64][]string{}
	}
	w.failure = c.redFailed(ctx, pr, st, v)
	// A repeat that was requested earlier for this commit has ended.
	w.names = nil
	for _, ch := range v.red {
		w.names = append(w.names, ch.name)
	}
	slices.Sort(w.names)
	w.names = slices.Compact(w.names)
	w.announced = false
	return c.requestRepeat(ctx, pr, w)
}

// requestRepeat asks GitHub to run the failed jobs of every run of w.todo
// again. GitHub also runs the jobs that depend on them. It returns done when
// GitHub refuses.
func (c *Checker) requestRepeat(ctx context.Context, pr PullRequest, w *repeatWait) (Result, bool) {
	ids := make([]int64, 0, len(w.todo))
	for id := range w.todo {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var last *refusal
	for _, id := range ids {
		path := actionsPath(pr) + "/" + strconv.FormatInt(id, 10)
		// An earlier request can have arrived although its answer did not.
		taken := w.postErrors > 0 && c.runTaken(ctx, path)
		if !taken {
			if _, ref := c.request(ctx, "-X", "POST", path+"/rerun-failed-jobs"); ref != nil && !c.runTaken(ctx, path) {
				if !ref.transient {
					res := w.failure
					res.Detail += wire.CheckDetailNotRepeated + ref.reason()
					return res, true
				}
				last = ref
				continue
			}
		}
		w.asked[id] = w.todo[id]
		delete(w.todo, id)
		w.announce()
	}
	if last == nil {
		w.postErrors = 0
		return Result{}, false
	}
	w.postErrors++
	if w.postErrors >= c.maxErrors() {
		res := w.failure
		res.Detail += wire.CheckDetailNotRepeated + last.reason()
		return res, true
	}
	return Result{}, false
}

// runTaken tells whether GitHub already repeats or repeated a run.
func (c *Checker) runTaken(ctx context.Context, path string) bool {
	var r workflowRun
	if c.read(ctx, &r, path) != nil {
		return false
	}
	return r.RunAttempt > 1 || (r.Status != "" && r.Status != "completed")
}

// failedFirst returns the sorted names of the checks that failed in the first
// attempt of the repeated runs. known holds the names this wait saw itself. The
// others come from GitHub, and are left out when GitHub does not answer.
func (c *Checker) failedFirst(ctx context.Context, pr PullRequest, source string, runs map[int64]workflowRun, known map[int64][]string) []string {
	var names []string
	for id, r := range runs {
		if own, ok := known[id]; ok {
			names = append(names, own...)
			continue
		}
		if r.RunAttempt <= 1 {
			continue
		}
		type attemptJob struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		}
		path := fmt.Sprintf("%s/%d/attempts/1/jobs", actionsPath(pr), id)
		jobs, err := allPages(path, "jobs", "jobs", func(j attemptJob) int64 { return j.ID },
			func(into any, path string) error {
				if ref := c.read(ctx, into, path); ref != nil {
					return ref
				}
				return nil
			})
		if err != nil {
			continue
		}
		for _, job := range jobs {
			if b := runBucket(workflowRun{Status: job.Status, Conclusion: job.Conclusion}); b != "fail" && b != "cancel" {
				continue
			}
			// The REST list names a check by its workflow, not by its job.
			if source == sourceREST {
				names = append(names, r.Name)
			} else {
				names = append(names, job.Name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
