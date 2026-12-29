// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// Keep browser revisions other runs use even when their clones are invisible.
const (
	PlaywrightSkipBrowserGC = "PLAYWRIGHT_SKIP_BROWSER_GC"
	PlaywrightBrowserEnv    = PlaywrightSkipBrowserGC + "=1"
)

// callTimeout limits every single call of gh or git.
const callTimeout = 60 * time.Second

// Output is what a program wrote and how it ended.
type Output struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Exec runs a program with an argument list, never through a shell. It returns
// an error only when the program could not run or the context ended. A program
// that exits with a code is no error: gh uses codes to report pending checks.
type Exec func(ctx context.Context, name string, args ...string) (Output, error)

// OSExec runs programs found through PATH at the time of the call. A call ends
// after 60 seconds.
func OSExec(dir string) Exec { return OSExecTimeout(dir, callTimeout) }

// OSExecTimeout is OSExec with its own limit for a single call.
func OSExecTimeout(dir string, limit time.Duration) Exec {
	return withEnvironment(dir, limit, os.Environ)
}

// WithEnvironment runs a check with the selected account's environment.
func WithEnvironment(dir string, limit time.Duration, env []string) Exec {
	return withEnvironment(dir, limit, func() []string { return env })
}

func withEnvironment(dir string, limit time.Duration, env func() []string) Exec {
	return func(ctx context.Context, name string, args ...string) (Output, error) {
		path, err := exec.LookPath(name)
		if err != nil {
			return Output{}, fmt.Errorf("program %s not found: %w", name, err)
		}
		callCtx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		cmd := exec.CommandContext(callCtx, path, args...) //nolint:gosec // fixed program names, argument list, URLs validated by ParsePullRequest
		cmd.Dir = dir
		cmd.WaitDelay = 5 * time.Second
		cmd.Env = config.ChildEnv(env(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1", "GH_PAGER=cat", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		if name == "mise" {
			cmd.Env = append(cmd.Env, PlaywrightBrowserEnv)
		}
		return run(ctx, callCtx, cmd, name, limit, func() {}, func() {})
	}
}

// Run runs a prepared command like an Exec does: its output is capped, and a
// program that exits with a code is no error. started is called after the start
// and done after the end. It serves a command that runs in a box.
func Run(ctx context.Context, cmd *exec.Cmd, name string, limit time.Duration, started, done func()) (Output, error) {
	cmd.WaitDelay = 5 * time.Second
	return run(ctx, ctx, cmd, name, limit, started, done)
}

func run(ctx, callCtx context.Context, cmd *exec.Cmd, name string, limit time.Duration, started, done func()) (Output, error) {
	stdout := &capped{max: 4 << 20}
	stderr := &capped{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Start()
	started()
	if err == nil {
		err = cmd.Wait()
	}
	done()
	out := Output{Stdout: stdout.buf.String(), Stderr: stderr.buf.String()}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if callCtx.Err() != nil {
			return out, fmt.Errorf("%s timed out after %s", name, limit)
		}
		out.ExitCode = exit.ExitCode()
	default:
		if ctx.Err() == nil && callCtx.Err() != nil {
			return out, fmt.Errorf("%s timed out after %s", name, limit)
		}
		return out, fmt.Errorf("run %s: %w", name, err)
	}
	return out, nil
}

type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// Options tune the waiting of a checker.
type Options struct {
	// Poll is the first pause between two looks at GitHub.
	Poll time.Duration
	// PollMax is the longest pause while nothing changes. 0 keeps the pause at Poll.
	PollMax time.Duration
	// NoChecksGrace is how long a pull request without any check is waited for.
	NoChecksGrace time.Duration
	// AllowMergeWithoutChecks lets merge_pull_request merge a pull request that has no check.
	AllowMergeWithoutChecks bool
	// MaxErrors is the number of failed looks in a row that end a wait with the outcome error.
	MaxErrors int
	// LimitMinWait is the shortest wait for a time GitHub names for its API
	// limit, and LimitJitter the most that is added to it at random.
	LimitMinWait, LimitJitter time.Duration
	// LimitBackoff is the first wait when GitHub names no time. It doubles up
	// to LimitBackoffMax. 0 means 1 and 15 minutes.
	LimitBackoff, LimitBackoffMax time.Duration
	// LimitMaxWait is how much waiting for the limit does not count toward the
	// timeout of a check. 0 means 6 hours.
	LimitMaxWait time.Duration
}

// noChecksDetail is the detail of the answer for a pull request without any
// check. It is an error, not a failure: a failure sends the task back to the
// agent, and the agent cannot add a CI to the repository.
// conflictDetail is the detail of the answer for a pull request that conflicts
// with its base. GitHub starts no workflow for such a pull request, so it would
// look like a repository without CI. It is a failure: the agent can rebase.
const conflictDetail = wire.CheckDetailConflict + ", so GitHub runs no checks for it. Rebase the task branch onto the default branch, resolve the conflicts and push."

const alreadyMergedDetail = "pull request is already merged"

const foreignHeadDetail = "somebody else pushed to the branch of the pull request while the runner was merging it"

const pushedDuringChecksDetail = "somebody else pushed to the branch of the pull request while its checks ran"

const noChecksDetail = "no checks reported after the grace period. The repository has no CI for this pull request. Set allow_merge_without_checks on the runner (--allow-merge-without-checks) to accept a pull request without checks."

// linesTimeout limits the read of the changed lines of a merged pull request.
// The runner waits 30 seconds for its checks at shutdown.
const linesTimeout = 15 * time.Second

// disableTimeout limits the calls that turn auto-merge off after a merge that
// did not end ok. The runner waits 30 seconds for its checks at shutdown.
const disableTimeout = 15 * time.Second

// DefaultOptions are the values of production.
func DefaultOptions() Options {
	return Options{
		Poll: 15 * time.Second, PollMax: 2 * time.Minute, NoChecksGrace: 90 * time.Second, MaxErrors: 5,
		LimitMinWait: 10 * time.Second, LimitJitter: 30 * time.Second,
		LimitBackoff: time.Minute, LimitBackoffMax: 15 * time.Minute, LimitMaxWait: 6 * time.Hour,
	}
}

// Checker runs check actions.
type Checker struct {
	Exec Exec
	Opts Options
	// Logger takes the warnings of a check. nil discards them.
	Logger *slog.Logger

	// required is what one check knows about the required checks.
	required *requiredList
	// limit is set on the copy of the checker that runs one check.
	limit *limiter
	// confirm is Request.Confirm of the check.
	confirm func(context.Context) error
	// kept is what the running merge remembers across its passes.
	kept *mergeMemory
}

// Request is one check.
type Request struct {
	Action         gen.CheckAction
	RepositoryURL  string
	PullRequestURL string
	Timeout        time.Duration
	// Rebase rebases the branch of the pull request onto its base on the
	// runner, signs the commits and pushes them while the branch is at headSHA.
	// It returns the new head. MergePullRequest needs it for a branch that is
	// behind.
	Rebase Rebase
	// OnRepeat is called with the names of the failed checks when their repeat
	// starts, and with none when the head commit changes during the repeat. It
	// may be nil.
	OnRepeat func(names []string)
	// OnLimit is called when the check starts to wait for the API limit of
	// GitHub, with the time the wait ends, and with the zero time when the wait
	// is over. It may be nil.
	OnLimit func(until time.Time)
	// Confirm asks the server whether this runner is still responsible, right
	// before the merge. A merge without it does not happen.
	Confirm func(ctx context.Context) error
}

// Rebase is the rebase of a branch that is behind its base.
type Rebase func(ctx context.Context, branch, base, headSHA string) (newSHA string, err error)

// Result is the answer of a check.
type Result struct {
	Outcome string
	Detail  string
	// Conflict says that the check failed only because the pull request
	// conflicts with its base branch.
	Conflict bool
	// Lines are the changed lines of a pull request that is merged, nil when
	// the check is no merge, did not end ok or could not read them.
	Lines *wire.ChangedLines

	// red are the checks a failure names and base the branch the pull request
	// merges into. Run writes their notes from them.
	red  []redCheck
	base string
}

// Run runs one check. The pull request is refused before any program runs. It
// returns an error only when ctx ended before the check did: the check is canceled.
func (c *Checker) Run(ctx context.Context, req Request) (Result, error) {
	pr, err := ParsePullRequest(req.PullRequestURL, req.RepositoryURL)
	if err != nil {
		return Result{Outcome: wire.OutcomeError, Detail: err.Error()}, nil
	}
	if req.Timeout <= 0 {
		return Result{Outcome: wire.OutcomeError, Detail: "timeout is not positive"}, nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	limit := &limiter{opts: c.Opts, exec: c.Exec, onLimit: req.OnLimit}
	limit.startTimeout(req.Timeout, cancel)
	defer limit.stop()
	// Every call of gh of this check goes through the limiter.
	c = &Checker{Exec: limit.run, Opts: c.Opts, Logger: c.Logger, limit: limit, required: &requiredList{}, confirm: req.Confirm}

	var res Result
	switch req.Action {
	case gen.WaitForCi:
		res, _ = c.waitForChecks(runCtx, pr, req.OnRepeat)
	case gen.MergePullRequest:
		res = c.merge(runCtx, pr, req.Rebase, req.OnRepeat)
		if res.Outcome != wire.OutcomeOK {
			res = c.disableAutoMerge(ctx, pr, res)
		}
	case gen.WaitForMerge:
		res = c.waitForMerge(runCtx, pr)
	default:
		return Result{Outcome: wire.OutcomeError, Detail: fmt.Sprintf("unknown action %q", req.Action)}, nil
	}
	res = c.addRedNotes(runCtx, pr, res)
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if runCtx.Err() != nil && res.Outcome == "" {
		// A result without an outcome holds what happened until then.
		detail := fmt.Sprintf("no result after %s", req.Timeout)
		if limit.exhausted() {
			detail += fmt.Sprintf(", not counting %s of waiting for the API limit of GitHub", limit.maxWait())
		}
		missing := c.required.timeoutLine()
		if missing != "" {
			detail = missing + " " + detail
		}
		if res.Detail != "" {
			sep := "\n"
			// Markdown reads a line right below a list as part of its last item.
			// The names of missing checks must not share a line with red ones.
			if missing != "" || strings.HasPrefix(res.Detail[strings.LastIndex(res.Detail, "\n")+1:], "- ") {
				sep = "\n\n"
			}
			detail = res.Detail + sep + detail
		}
		return Result{Outcome: wire.OutcomeTimeout, Detail: c.required.addTo(detail)}, nil
	}
	res.Detail = c.required.addTo(res.Detail)
	if res.Outcome == wire.OutcomeOK && (req.Action == gen.MergePullRequest || req.Action == gen.WaitForMerge) {
		res.Lines = c.changedLines(ctx, pr)
	}
	return res, nil
}

type prState struct {
	URL     string `json:"url"`
	State   string `json:"state"`
	HeadSHA string `json:"headRefOid"`
	Body    string `json:"body"`
	// Mergeable is MERGEABLE, CONFLICTING or UNKNOWN.
	Mergeable string `json:"mergeable"`
	// BaseRef is the name of the branch the pull request merges into.
	BaseRef string `json:"baseRefName"`
	// HeadRef is the name of the branch of the pull request.
	HeadRef string `json:"headRefName"`
	Title   string `json:"title"`
	// IsDraft tells that the pull request is a draft, which GitHub does not merge.
	IsDraft bool `json:"isDraft"`
}

// current uses GitHub's name after a rename so Actions links and API
// requests refer to the same repository.
func (st prState) current(pr PullRequest) PullRequest {
	current, err := parsePullRequestURL(st.URL)
	if err != nil || current.Number != pr.Number || strings.Trim(current.Repo, ".") == "" {
		return pr
	}
	return current
}

// seen is what a look at the pull request compares with the look before.
func (st prState) seen() string { return st.State + " " + st.HeadSHA + " " + st.Mergeable }

func (c *Checker) view(ctx context.Context, pr PullRequest) (prState, error) {
	out, err := c.Exec(ctx, "gh", "pr", "view", pr.URL(), "--json", "state,headRefOid,body,mergeable,baseRefName,headRefName,title,isDraft,url")
	if err != nil {
		return prState{}, err
	}
	if out.ExitCode != 0 {
		return prState{}, ghError("gh pr view", out)
	}
	var st prState
	if err := json.Unmarshal([]byte(out.Stdout), &st); err != nil {
		return prState{}, fmt.Errorf("read gh pr view: %w", err)
	}
	return st, nil
}

// viewAgain is view that repeats a transient error.
func (c *Checker) viewAgain(ctx context.Context, pr PullRequest) (prState, error) {
	return repeatRead(ctx, c, func(ctx context.Context) (prState, error) { return c.view(ctx, pr) })
}

// mergeState is what GitHub says about whether a pull request can be merged.
type mergeState struct {
	State     string `json:"state"`
	Mergeable string `json:"mergeable"`
	// Status is the reason behind Mergeable, such as BLOCKED or BEHIND.
	Status string `json:"mergeStateStatus"`
	// AutoMerge is set while GitHub is to merge the pull request on its own.
	AutoMerge *struct{} `json:"autoMergeRequest"`
	// Review is the review decision, empty when no rule asks for a review.
	Review string `json:"reviewDecision"`
	// IsDraft tells that the pull request is a draft.
	IsDraft bool `json:"isDraft"`
}

// mergeBlocked is the merge state of a pull request that a rule of its base
// branch blocks.
const mergeBlocked = "BLOCKED"

// mergeState is its own read, so that view does not depend on its fields.
func (c *Checker) mergeState(ctx context.Context, pr PullRequest) (mergeState, error) {
	out, err := c.Exec(ctx, "gh", "pr", "view", pr.URL(), "--json", "state,mergeable,mergeStateStatus,autoMergeRequest,reviewDecision,isDraft")
	if err != nil {
		return mergeState{}, err
	}
	if out.ExitCode != 0 {
		return mergeState{}, ghError("gh pr view", out)
	}
	var st mergeState
	if err := json.Unmarshal([]byte(out.Stdout), &st); err != nil {
		return mergeState{}, fmt.Errorf("read gh pr view: %w", err)
	}
	if st.State == "" {
		return mergeState{}, errors.New("read gh pr view: the answer holds no state")
	}
	return st, nil
}

// disableAutoMerge turns auto-merge off after a merge that did not end ok, so
// GitHub does not merge the pull request later on its own. It adds what it did
// to the detail and keeps the outcome. ctx may have ended already, and a wait for
// the API limit of GitHub does not fit in the time it has: it waits for none.
func (c *Checker) disableAutoMerge(ctx context.Context, pr PullRequest, res Result) Result {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), disableTimeout)
	defer cancel()
	c.limit.ended = true
	const atLimit = "Auto-merge may still be on because of the API limit of GitHub."
	line := ""
	switch st, err := c.mergeState(ctx, pr); {
	case errors.Is(err, errAtLimit):
		line = atLimit
	case err != nil:
		line = "Auto-merge may still be on: " + err.Error()
	case st.State != "OPEN" || st.AutoMerge == nil:
		return res
	default:
		out, err := c.Exec(ctx, "gh", "pr", "merge", pr.URL(), "--disable-auto")
		if err == nil && out.ExitCode != 0 {
			err = ghError("gh pr merge --disable-auto", out)
		}
		line = "Auto-merge was on and is now off."
		switch {
		case errors.Is(err, errAtLimit):
			line = atLimit
		case err != nil:
			line = "Auto-merge is still on: " + err.Error()
		}
	}
	res.Detail = strings.TrimPrefix(res.Detail+"\n"+line, "\n")
	return res
}

// changedLines reads the lines of a merged pull request. The merge is done, so
// the read has a time of its own, also when ctx ended meanwhile, and waits for
// no API limit of GitHub. A failed read gives nil and changes nothing else.
func (c *Checker) changedLines(ctx context.Context, pr PullRequest) *wire.ChangedLines {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), linesTimeout)
	defer cancel()
	c.limit.ended = true
	lines, err := c.readLines(ctx, pr)
	if err != nil {
		if c.Logger != nil {
			c.Logger.WarnContext(ctx, "could not read the changed lines", "pull_request", pr.URL(), "error", err.Error())
		}
		return nil
	}
	return &lines
}

func (c *Checker) readLines(ctx context.Context, pr PullRequest) (wire.ChangedLines, error) {
	out, err := c.Exec(ctx, "gh", "pr", "view", pr.URL(), "--json", "additions,deletions")
	if err != nil {
		return wire.ChangedLines{}, err
	}
	if out.ExitCode != 0 {
		return wire.ChangedLines{}, ghError("gh pr view", out)
	}
	// Pointers, so a missing field is not 0.
	var st struct {
		Additions *int64 `json:"additions"`
		Deletions *int64 `json:"deletions"`
	}
	if err := json.Unmarshal([]byte(out.Stdout), &st); err != nil {
		return wire.ChangedLines{}, fmt.Errorf("read gh pr view: %w", err)
	}
	if st.Additions == nil || st.Deletions == nil {
		return wire.ChangedLines{}, errors.New("read gh pr view: the answer holds no line counts")
	}
	return wire.ChangedLines{Added: *st.Additions, Removed: *st.Deletions}, nil
}

type check struct {
	Name   string `json:"name"`
	Bucket string `json:"bucket"`
	Link   string `json:"link"`
	// Workflow is the name of the workflow of a check of GitHub Actions.
	Workflow string `json:"workflow"`
	// run is the ID of the workflow run of the check, 0 when it has none, and
	// job that of its job.
	run, job int64
}

type redCheck struct {
	name     string
	run, job int64
	workflow string
}

type verdict struct {
	pending bool
	// missing are the required checks that have not reported, sorted.
	missing []string
	// red is sorted by name.
	red   []redCheck
	total int
	// source is where the list came from: sourceGH or sourceREST.
	source string
	// seen holds the sorted names and buckets of the checks.
	seen string
}

const (
	sourceGH   = "gh"
	sourceREST = "rest"
)

// tokenCannotReadChecksText is what GitHub answers when a fine-grained personal
// access token reads check runs through GraphQL.
const tokenCannotReadChecksText = "Resource not accessible by personal access token"

// errTokenCannotReadChecks tells that gh pr checks cannot work with the token of gh.
var errTokenCannotReadChecks = errors.New("the token of gh cannot read check runs through GraphQL")

// restHint ends every error of the REST fallback that GitHub refused.
const restHint = "The token of gh on the runner cannot read the checks of this private repository: give it Actions: read and Commit statuses: read, then run windkraft-runner check."

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

// verdict reads every check of the head commit, required or not, and names the
// required checks of the base branch that are not among them. gh pr checks comes
// first. When GitHub refuses its token, the checks come through REST instead.
func (c *Checker) verdict(ctx context.Context, pr PullRequest, st prState) (verdict, error) {
	required := c.requiredOf(ctx, pr, st.BaseRef)
	source := sourceGH
	list, err := c.listChecks(ctx, pr)
	if errors.Is(err, errTokenCannotReadChecks) {
		source = sourceREST
		list, err = c.restChecks(ctx, pr, st.HeadSHA)
	}
	if err != nil {
		return verdict{}, err
	}
	v := verdict{total: len(list), source: source}
	for _, ch := range list {
		switch ch.Bucket {
		case "pass", "skipping":
		case "fail", "cancel":
			v.red = append(v.red, redCheck{name: ch.Name, run: ch.run, job: ch.job, workflow: ch.Workflow})
		default:
			v.pending = true
		}
	}
	slices.SortStableFunc(v.red, func(a, b redCheck) int { return strings.Compare(a.name, b.name) })
	seen := make([]string, len(list))
	for i, ch := range list {
		seen[i] = ch.Name + "\x00" + ch.Bucket
	}
	sort.Strings(seen)
	v.seen = strings.Join(seen, "\x00")

	reported := map[string]bool{}
	for _, ch := range list {
		reported[ch.Name] = true
	}
	// Through REST a check has the name of its workflow and a required check
	// that of its job. The jobs matter only when nothing else is pending.
	if source == sourceREST && len(required) > 0 {
		if v.pending {
			c.required.missing, c.required.unseen = nil, nil
			return v, nil
		}
		var runs []workflowRun
		for _, ch := range list {
			if ch.run != 0 {
				runs = append(runs, workflowRun{ID: ch.run})
			}
		}
		names, err := c.jobNames(ctx, pr, runs)
		if err != nil {
			return verdict{}, err
		}
		for _, name := range names {
			reported[name] = true
		}
	}
	v.missing = c.required.compare(reported, source == sourceREST)
	return v, nil
}

func (c *Checker) listChecks(ctx context.Context, pr PullRequest) ([]check, error) {
	out, err := c.Exec(ctx, "gh", "pr", "checks", pr.URL(), "--json", "name,bucket,link,workflow")
	if err != nil {
		return nil, err
	}
	if strings.Contains(out.Stdout+out.Stderr, tokenCannotReadChecksText) {
		return nil, errTokenCannotReadChecks
	}
	var list []check
	// gh exits with 1 for a red and 8 for a pending check but still prints the list.
	if jsonErr := json.Unmarshal([]byte(out.Stdout), &list); jsonErr != nil {
		stderr := strings.ToLower(out.Stderr)
		if strings.Contains(stderr, "no checks reported") {
			return nil, nil
		}
		return nil, ghError("gh pr checks", out)
	}
	for i := range list {
		list[i].run = runOfLink(pr, list[i].Link)
		list[i].job = jobOfLink(pr, list[i].Link)
	}
	return list, nil
}

type workflowRun struct {
	ID         int64  `json:"id"`
	Event      string `json:"event"`
	WorkflowID int64  `json:"workflow_id"`
	Name       string `json:"name"`
	RunNumber  int64  `json:"run_number"`
	RunAttempt int64  `json:"run_attempt"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

type commitStatus struct {
	ID      int64  `json:"id"`
	Context string `json:"context"`
	State   string `json:"state"`
}

// workflowRuns reads every workflow run of a commit. get reads one page.
func workflowRuns(pr PullRequest, sha string, get func(into any, path string) error) ([]workflowRun, error) {
	return allPages(actionsPath(pr)+"?head_sha="+sha, "workflow_runs", "workflow runs",
		func(r workflowRun) int64 { return r.ID }, get)
}

// commitStatuses reads the newest status of every context of a commit.
func commitStatuses(pr PullRequest, sha string, get func(into any, path string) error) ([]commitStatus, error) {
	return allPages("repos/"+pr.Owner+"/"+pr.Repo+"/commits/"+sha+"/status", "statuses", "commit statuses",
		func(s commitStatus) int64 { return s.ID }, get)
}

// getter reads a page through api.
func (c *Checker) getter(ctx context.Context) func(any, string) error {
	return func(into any, path string) error { return c.api(ctx, into, path) }
}

// restChecks reads the checks of a commit through the REST API: the newest
// run of every workflow and event, and the commit statuses, all pages of both. It needs Actions: read and
// Commit statuses: read, which a fine-grained token can have. It cannot see
// check runs of GitHub Apps other than GitHub Actions.
func (c *Checker) restChecks(ctx context.Context, pr PullRequest, headSHA string) ([]check, error) {
	if headSHA == "" {
		return nil, errors.New("GitHub did not name the head commit")
	}
	if !fullSHA.MatchString(headSHA) {
		return nil, errors.New("GitHub named a head commit that is not a SHA")
	}
	runs, err := workflowRuns(pr, headSHA, c.getter(ctx))
	if err != nil {
		return nil, err
	}
	statuses, err := commitStatuses(pr, headSHA, c.getter(ctx))
	if err != nil {
		return nil, err
	}

	var list []check
	for _, r := range newestRuns(runs) {
		list = append(list, check{Name: r.Name, Bucket: runBucket(r), run: r.ID})
	}
	for _, s := range statuses {
		list = append(list, check{Name: s.Context, Bucket: statusBucket(s.State)})
	}
	return list, nil
}

// newestRuns returns the newest run of every workflow and event.
func newestRuns(runs []workflowRun) []workflowRun {
	type key struct {
		workflow int64
		event    string
	}
	newest := map[key]workflowRun{}
	for _, r := range runs {
		k := key{r.WorkflowID, r.Event}
		if old, ok := newest[k]; !ok || r.RunNumber > old.RunNumber || (r.RunNumber == old.RunNumber && r.RunAttempt > old.RunAttempt) {
			newest[k] = r
		}
	}
	return slices.Collect(maps.Values(newest))
}

// branchName is a plain branch name: safe to put into a gh api path.
var branchName = regexp.MustCompile(`^[A-Za-z0-9._/][A-Za-z0-9._/-]*$`)

// redOnBase returns the names of the checks that are red on the head of the
// base branch. Any error, including a refusal by GitHub, gives an empty set:
// the failure is then reported without the note.
func (c *Checker) redOnBase(ctx context.Context, pr PullRequest, baseRef, source string) map[string]bool {
	red := map[string]bool{}
	if baseRef == "" || !branchName.MatchString(baseRef) {
		return red
	}
	repo := "repos/" + pr.Owner + "/" + pr.Repo
	var commit struct {
		SHA string `json:"sha"`
	}
	if err := c.api(ctx, &commit, repo+"/commits/"+baseRef); err != nil || !fullSHA.MatchString(commit.SHA) {
		return red
	}
	var list []check
	if source == sourceREST {
		l, err := c.restChecks(ctx, pr, commit.SHA)
		if err != nil {
			return red
		}
		list = l
	} else {
		type checkRun struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		}
		runs, err := allPages(repo+"/commits/"+commit.SHA+"/check-runs", "check_runs", "check runs",
			func(r checkRun) int64 { return r.ID }, c.getter(ctx))
		if err != nil {
			return red
		}
		statuses, err := commitStatuses(pr, commit.SHA, c.getter(ctx))
		if err != nil {
			return red
		}
		for _, r := range runs {
			list = append(list, check{Name: r.Name, Bucket: runBucket(workflowRun{Status: r.Status, Conclusion: r.Conclusion})})
		}
		for _, s := range statuses {
			list = append(list, check{Name: s.Context, Bucket: statusBucket(s.State)})
		}
	}
	for _, ch := range list {
		if ch.Bucket == "fail" || ch.Bucket == "cancel" {
			red[ch.Name] = true
		}
	}
	return red
}

// redDetail names the red checks, each name once. A check that is also red on the base branch
// gets a note after its name.
func redDetail(red []redCheck, onBase map[string]bool, baseRef string) string {
	names := make([]string, len(red))
	for i, ch := range red {
		names[i] = ch.name
		if onBase[ch.name] {
			names[i] += wire.CheckDetailAlsoRed + baseRef + ")"
		}
	}
	// red is sorted by name, so two checks of one name are neighbors.
	return wire.CheckDetailFailed + strings.Join(slices.Compact(names), ", ")
}

// redFailed is the failure for red checks. Run adds their notes to it.
func (c *Checker) redFailed(ctx context.Context, pr PullRequest, st prState, v verdict) Result {
	detail := redDetail(v.red, c.redOnBase(ctx, pr, st.BaseRef, v.source), st.BaseRef)
	return Result{Outcome: wire.OutcomeFailed, Detail: detail, red: v.red, base: st.BaseRef}
}

func runBucket(r workflowRun) string {
	if r.Status != "completed" {
		return "pending"
	}
	switch r.Conclusion {
	case "success":
		return "pass"
	case "skipped", "neutral":
		return "skipping"
	case "cancelled": // spelling-ok: the value GitHub sends
		return "cancel"
	default:
		return "fail"
	}
}

func statusBucket(state string) string {
	switch state {
	case "success":
		return "pass"
	case "failure", "error":
		return "fail"
	default:
		return "pending"
	}
}

// api calls gh api and reads the JSON answer. A refusal of GitHub ends with restHint.
func (c *Checker) api(ctx context.Context, into any, path string) error {
	out, err := c.Exec(ctx, "gh", "api", path)
	if err != nil {
		return err
	}
	if out.ExitCode != 0 {
		err := ghError("gh api", out)
		msg := out.Stderr + out.Stdout
		if strings.Contains(msg, "HTTP 403") || strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "Resource not accessible") {
			return errors.New(err.Error() + " " + restHint)
		}
		return err
	}
	if err := json.Unmarshal([]byte(out.Stdout), into); err != nil {
		return fmt.Errorf("read gh api: %w", err)
	}
	return nil
}

// waitForChecks waits for the checks of the current head of the pull request,
// like wait_for_ci: pending checks are waited for, failed checks run again once
// and red checks fail. With the outcome ok it also returns the head commit whose
// checks passed.
func (c *Checker) waitForChecks(ctx context.Context, pr PullRequest, onRepeat func([]string)) (Result, string) {
	w := &repeatWait{onRepeat: onRepeat}
	grace := c.startGrace()
	pause := c.pauses()
	failures := 0
	for {
		var wait time.Duration
		res, done, look, err := c.ciStep(ctx, pr, &grace, w)
		switch {
		case ctx.Err() != nil:
			return Result{}, ""
		case err != nil:
			failures++
			if failures >= c.maxErrors() {
				return Result{Outcome: wire.OutcomeError, Detail: err.Error()}, ""
			}
			wait = pause.failed()
		case done:
			return res, w.head
		default:
			failures = 0
			wait = pause.next(look.seen)
			// A request of the repeat that did not work is a failed look.
			if w.postErrors > 0 || w.readErrors > 0 {
				wait = pause.failed()
			}
			if look.graceLeft > 0 {
				wait = min(wait, look.graceLeft)
			}
		}
		if !sleep(ctx, wait) {
			return Result{}, ""
		}
	}
}

// grace measures the grace period of a pull request without checks. A wait for
// the API limit of GitHub does not count.
type grace struct {
	limit   *limiter
	started time.Time
	waited  time.Duration
}

func (c *Checker) startGrace() grace {
	g := grace{limit: c.limit, started: time.Now()}
	if c.limit != nil {
		g.waited = c.limit.waited
	}
	return g
}

func (g grace) elapsed() time.Duration {
	d := time.Since(g.started)
	if g.limit != nil {
		d -= g.limit.waited - g.waited
	}
	return d
}

// ciLook is what one look of waitForChecks saw.
type ciLook struct {
	seen string
	// graceLeft is set while a pull request has no check: the next look is not
	// later than the end of the grace period.
	graceLeft time.Duration
}

// ciStep is one look of waitForChecks. period is the grace period of a head
// commit without checks.
func (c *Checker) ciStep(ctx context.Context, pr PullRequest, period *grace, w *repeatWait) (res Result, done bool, look ciLook, err error) {
	st, err := c.view(ctx, pr)
	if err != nil {
		return Result{}, false, look, err
	}
	pr = st.current(pr)
	switch st.State {
	case "MERGED":
		return Result{Outcome: wire.OutcomeOK, Detail: alreadyMergedDetail}, true, look, nil
	case "CLOSED":
		return Result{Outcome: wire.OutcomeFailed, Detail: "pull request is closed"}, true, look, nil
	}
	if st.Mergeable == "CONFLICTING" {
		return Result{Outcome: wire.OutcomeFailed, Detail: conflictDetail, Conflict: true}, true, look, nil
	}
	if st.HeadSHA != w.head {
		if w.head != "" {
			*period = c.startGrace()
		}
		w.reset(st.HeadSHA)
	}
	// A request that did not arrive is repeated even while other runs go on.
	if len(w.todo) > 0 {
		res, done = c.requestRepeat(ctx, pr, w)
		return res, done, look, nil
	}
	v, err := c.verdict(ctx, pr, st)
	if err != nil {
		return Result{}, false, look, err
	}
	look.seen = st.seen() + " " + v.seen + " " + strings.Join(v.missing, "\x00")
	switch {
	case v.total == 0 && len(v.missing) == 0:
		waited := period.elapsed()
		if waited >= c.Opts.NoChecksGrace {
			if c.Opts.AllowMergeWithoutChecks {
				return Result{Outcome: wire.OutcomeOK, Detail: "the pull request has no checks"}, true, look, nil
			}
			return Result{Outcome: wire.OutcomeError, Detail: noChecksDetail}, true, look, nil
		}
		look.graceLeft = c.Opts.NoChecksGrace - waited
		return Result{}, false, look, nil
	case v.pending, len(v.missing) > 0 && len(v.red) == 0:
		return Result{}, false, look, nil
	default:
		res, done = c.settle(ctx, pr, st, v, w)
		return res, done, look, nil
	}
}

func (c *Checker) waitForMerge(ctx context.Context, pr PullRequest) Result {
	pause := c.pauses()
	failures := 0
	for {
		var wait time.Duration
		st, err := c.view(ctx, pr)
		switch {
		case ctx.Err() != nil:
			return Result{}
		case err != nil:
			failures++
			if failures >= c.maxErrors() {
				return Result{Outcome: wire.OutcomeError, Detail: err.Error()}
			}
			wait = pause.failed()
		case st.State == "MERGED":
			return Result{Outcome: wire.OutcomeOK}
		case st.State == "CLOSED":
			return Result{Outcome: wire.OutcomeFailed, Detail: "pull request was closed without a merge"}
		default:
			failures = 0
			wait = pause.next(st.seen())
		}
		if !sleep(ctx, wait) {
			return Result{}
		}
	}
}

// merge merges the pull request. When the API limit of GitHub delayed the
// merge, it starts again from the top.
func (c *Checker) merge(ctx context.Context, pr PullRequest, rebase Rebase, onRepeat func([]string)) Result {
	before := ""
	c.kept = &mergeMemory{}
	for {
		c.limit.startPass()
		c.kept.reported, c.kept.draft = false, false
		res := c.mergePass(ctx, pr, rebase, onRepeat, before)
		// The next pass compares it with its own head. startPass clears limit.head.
		c.kept.head = c.limit.head
		if ctx.Err() == nil && c.kept.draft {
			// Somebody made it a draft again: the next pass waits for it.
			before = ""
			continue
		}
		if ctx.Err() != nil || !c.limit.restart {
			// A pass that ended before the queue still tells about the removals.
			if !c.kept.reported {
				res = c.kept.report(res)
			}
			return res
		}
		before = c.limit.head
	}
}

// mergeMemory is what a merge knows that outlives a pass, so that a merge that
// starts again forgets neither a repeat nor a removal from the merge queue, and
// does not queue the same head a third time.
type mergeMemory struct {
	// repeated is the text of the newest repeat.
	repeated string
	// history holds one paragraph per event of the merge queue.
	history []string
	// second tells that the second try in the queue started.
	second bool
	// head is the head commit of the pass before, which repeated and second
	// belong to. It is empty in the first pass.
	head string
	// reported tells that the result of the pass holds the history.
	reported bool
	// draft tells that GitHub refused the merge of the pass because the pull
	// request is a draft.
	draft bool
}

// report puts the events of the merge queue in front of the result.
func (m *mergeMemory) report(res Result) Result {
	m.reported = true
	if len(m.history) == 0 {
		return res
	}
	lines := slices.Clone(m.history)
	if res.Detail != "" {
		lines = append(lines, res.Detail)
	}
	if res.Outcome == wire.OutcomeOK && res.Detail != alreadyMergedDetail {
		lines = append(lines, "The merge queue merged it.")
	}
	res.Detail = strings.Join(lines, "\n\n")
	return res
}

// waitUntilReady waits while the pull request is a draft. Once it is ready, it
// waits for the grace period, because a CI that skips drafts starts its checks
// only then. It returns the pull request as it is after the wait, also when it
// was merged or closed, and done with a result when the wait ended without that.
func (c *Checker) waitUntilReady(ctx context.Context, pr PullRequest, st prState) (ready prState, res Result, done bool) {
	const draftDetail = "the pull request is still a draft"
	pause := c.pauses()
	failures := 0
	wait := pause.next(st.seen())
	var period *grace
	for {
		if !sleep(ctx, wait) {
			if period == nil {
				return prState{}, Result{Detail: draftDetail}, true
			}
			return prState{}, Result{}, true
		}
		st, err := c.view(ctx, pr)
		switch {
		case ctx.Err() != nil:
			continue
		case err != nil:
			failures++
			if failures >= c.maxErrors() {
				return prState{}, Result{Outcome: wire.OutcomeError, Detail: err.Error()}, true
			}
			wait = pause.failed()
			continue
		case st.State != "OPEN":
			return st, Result{}, false
		}
		failures = 0
		wait = pause.next(st.seen())
		if st.IsDraft {
			period = nil
			continue
		}
		if period == nil {
			started := c.startGrace()
			period = &started
		}
		left := c.Opts.NoChecksGrace - period.elapsed()
		if left <= 0 {
			return st, Result{}, false
		}
		wait = min(wait, left)
	}
}

// mergePass is one pass of a merge. before is the head commit of the pass
// before, and empty in the first pass. A later pass waits for pending checks and
// takes no other head.
func (c *Checker) mergePass(ctx context.Context, pr PullRequest, rebase Rebase, onRepeat func([]string), before string) Result {
	st, err := c.viewAgain(ctx, pr)
	if err != nil {
		return failure(ctx, err)
	}
	if st.State == "OPEN" && st.IsDraft {
		ready, res, done := c.waitUntilReady(ctx, pr, st)
		if done {
			return res
		}
		// Commits pushed to the draft belong to it: no earlier head counts.
		st, before = ready, ""
	}
	pr = st.current(pr)
	if c.kept.head != "" && st.HeadSHA != c.kept.head {
		// Nothing was repeated or queued for this head yet.
		c.kept.repeated, c.kept.second = "", false
	}
	switch st.State {
	case "MERGED":
		return Result{Outcome: wire.OutcomeOK, Detail: "pull request is already merged"}
	case "CLOSED":
		return Result{Outcome: wire.OutcomeFailed, Detail: "pull request is closed"}
	}
	if st.HeadSHA == "" {
		return Result{Outcome: wire.OutcomeError, Detail: "GitHub did not name the head commit"}
	}
	if before == "" {
		v, err := c.verdictAfterGrace(ctx, pr, st)
		if err != nil {
			return failure(ctx, err)
		}
		if v.total == 0 && len(v.missing) == 0 && !c.Opts.AllowMergeWithoutChecks {
			return Result{Outcome: wire.OutcomeError, Detail: noChecksDetail}
		}
		if v.pending || len(v.missing) > 0 {
			// What follows must hold for the pull request as it is after the wait.
			// The wait ends ok only when no check is red, also because a failed one
			// passed on its repeat. A check that is red here, with none pending or
			// missing, is not repeated.
			fresh, _, res, done := c.waitForChecksOf(ctx, pr, st.HeadSHA, pushedDuringChecksDetail, onRepeat)
			if done {
				return res
			}
			st = fresh
		} else if len(v.red) > 0 {
			return c.redFailed(ctx, pr, st, v)
		}
	} else {
		if st.HeadSHA != before {
			return Result{Outcome: wire.OutcomeFailed, Detail: foreignHeadDetail}
		}
		fresh, _, res, done := c.waitForChecksOf(ctx, pr, before, foreignHeadDetail, onRepeat)
		if done {
			return res
		}
		st = fresh
	}
	// repeated is the text of a repeat before the merge, also of an earlier pass.
	repeated := c.kept.repeated
	if problem := TitleProblem(st.Title); problem != "" {
		return Result{Outcome: wire.OutcomeError, Detail: problem}
	}
	q, err := repeatRead(ctx, c, func(ctx context.Context) (queue, error) { return c.queueState(ctx, pr, st.BaseRef) })
	if err != nil {
		// Never merge without knowing whether a queue governs the base branch.
		return failure(ctx, err)
	}
	if q.Exists {
		res := c.mergeByQueue(ctx, pr, st, q, onRepeat)
		// The wait after an edit of the text looks at the same head commit, so
		// its text can name the repeat already.
		if strings.Contains(res.Detail, passedOnRepeat) {
			return res
		}
		return withRepeat(res, repeated)
	}
	return withRepeat(c.mergeDirect(ctx, pr, st, rebase, onRepeat), repeated)
}

// queue is what GitHub says about the merge queue of a base branch and about
// the place of a pull request in it.
type queue struct {
	// Exists tells that the base branch has a merge queue.
	Exists bool
	// State is the state of the pull request: OPEN, CLOSED or MERGED.
	State string
	// InQueue tells that the pull request has an entry in the queue.
	InQueue bool
	// EntryState and Position are the state and the place of the entry.
	EntryState string
	Position   int
	// Removals is the number of times a queue removed the pull request.
	// It is filteredCount: totalCount also counts every other event.
	Removals int
	// Reason is the reason of the last removal, empty when GitHub names none.
	Reason string
	// BeforeCommit is the commit the queue tested before the last removal,
	// empty when GitHub names none.
	BeforeCommit string
}

const queueQuery = `query($owner:String!,$name:String!,$number:Int!,$branch:String!){
  repository(owner:$owner,name:$name){
    mergeQueue(branch:$branch){ id }
    pullRequest(number:$number){
      state
      mergeQueueEntry{ state position }
      timelineItems(itemTypes:[REMOVED_FROM_MERGE_QUEUE_EVENT], last:1){
        filteredCount
        nodes{ ... on RemovedFromMergeQueueEvent{ reason beforeCommit{ oid } } }
      }
    }
  }
}`

// queueState reads the merge queue of the base branch and the entry of the
// pull request with one GraphQL call.
func (c *Checker) queueState(ctx context.Context, pr PullRequest, base string) (queue, error) {
	out, err := c.Exec(ctx, "gh", "api", "graphql", "-f", "query="+queueQuery,
		"-f", "owner="+pr.Owner, "-f", "name="+pr.Repo, "-F", fmt.Sprintf("number=%d", pr.Number), "-f", "branch="+base)
	if err != nil {
		return queue{}, err
	}
	if out.ExitCode != 0 {
		return queue{}, ghError("gh api graphql", out)
	}
	var body struct {
		Data struct {
			Repository *struct {
				MergeQueue  *struct{} `json:"mergeQueue"`
				PullRequest *struct {
					State           string `json:"state"`
					MergeQueueEntry *struct {
						State    string `json:"state"`
						Position int    `json:"position"`
					} `json:"mergeQueueEntry"`
					TimelineItems struct {
						FilteredCount int `json:"filteredCount"`
						Nodes         []struct {
							Reason       string `json:"reason"`
							BeforeCommit *struct {
								OID string `json:"oid"`
							} `json:"beforeCommit"`
						} `json:"nodes"`
					} `json:"timelineItems"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out.Stdout), &body); err != nil {
		return queue{}, fmt.Errorf("read gh api graphql: %w", err)
	}
	repo := body.Data.Repository
	if repo == nil || repo.PullRequest == nil {
		return queue{}, errors.New("read gh api graphql: the answer holds no pull request")
	}
	q := queue{
		Exists:   repo.MergeQueue != nil,
		State:    repo.PullRequest.State,
		InQueue:  repo.PullRequest.MergeQueueEntry != nil,
		Removals: repo.PullRequest.TimelineItems.FilteredCount,
	}
	if nodes := repo.PullRequest.TimelineItems.Nodes; len(nodes) > 0 {
		last := nodes[len(nodes)-1]
		q.Reason = last.Reason
		if last.BeforeCommit != nil {
			q.BeforeCommit = last.BeforeCommit.OID
		}
	}
	if entry := repo.PullRequest.MergeQueueEntry; entry != nil {
		q.EntryState, q.Position = entry.State, entry.Position
	}
	return q, nil
}

// outsideQueue answers for a pull request that the merge command left or that a
// queue removed, with no reason to show for it. It puts line in front of what
// GitHub says about the merge state. GitHub computes mergeable again after the
// base branch moved, so an UNKNOWN is looked at again. A result without an
// outcome means that ctx ended.
func (c *Checker) outsideQueue(ctx context.Context, pr PullRequest, base, line string) Result {
	var st mergeState
	var err error
	for look := 1; ; look++ {
		var next mergeState
		next, err = c.mergeState(ctx, pr)
		if ctx.Err() != nil {
			return Result{Detail: line}
		}
		if err == nil {
			st = next
			if st.State != "OPEN" || st.Mergeable != "UNKNOWN" {
				break
			}
		}
		if look >= c.maxErrors() {
			break
		}
		if !sleep(ctx, c.Opts.Poll) {
			return Result{Detail: line}
		}
	}
	switch {
	case st.State == "MERGED":
		return Result{Outcome: wire.OutcomeOK, Detail: alreadyMergedDetail}
	case st.State == "CLOSED":
		return Result{Outcome: wire.OutcomeFailed, Detail: "pull request was closed without a merge"}
	case st.State == "":
		line += " The merge state could not be read: " + err.Error()
	case st.Mergeable == "CONFLICTING":
		return Result{Outcome: wire.OutcomeFailed, Detail: line + " " + conflictDetail, Conflict: true}
	default:
		line += " GitHub reports it as " + st.Mergeable + ", merge state " + st.Status + "."
		if st.Status == mergeBlocked {
			if text, _ := c.whyBlocked(ctx, pr, base, st.Review); text != "" {
				line += "\n\n" + text
			}
		}
	}
	return Result{Outcome: wire.OutcomeFailed, Detail: line}
}

// mergeByQueue merges through the merge queue of the base branch. When the
// queue removes the pull request although no step failed, the same head goes
// into the queue once more. The detail then tells what happened, one paragraph
// per event, with the jobs of a removal in a list below it.
func (c *Checker) mergeByQueue(ctx context.Context, pr PullRequest, st prState, before queue, onRepeat func([]string)) Result {
	for {
		res, removed := c.queueOnce(ctx, pr, st, before, onRepeat, func() {
			if c.kept.second {
				c.kept.history = append(c.kept.history, "The same head went into the queue a second time.")
			}
		})
		if removed == nil {
			return c.kept.report(res)
		}

		if removed.Removals <= before.Removals {
			return c.kept.report(c.outsideQueue(ctx, pr, st.BaseRef, "The pull request is not in the merge queue, and GitHub shows no removal."))
		}
		if removed.Reason == "" {
			return c.kept.report(c.outsideQueue(ctx, pr, st.BaseRef, "The merge queue removed the pull request; GitHub named no reason."))
		}
		line := wire.CheckDetailRemoved + removed.Reason + "."
		class, jobs := c.classifyRemoval(ctx, pr, *removed)
		if jobs != "" {
			line += "\n\n" + jobs
		}
		c.kept.history = append(c.kept.history, line)
		switch {
		case ctx.Err() != nil:
			return c.kept.report(Result{})
		case class != removalInterrupted:
			return c.kept.report(Result{Outcome: wire.OutcomeFailed, Conflict: strings.EqualFold(removed.Reason, "merge_conflict")})
		case c.kept.second:
			// No test failed twice: an agent has nothing to fix.
			return c.kept.report(Result{Outcome: wire.OutcomeError})
		}
		c.kept.second = true
		// The first removal must not count for the second try.
		before = *removed
	}
}

// queueOnce adds the pull request to the merge queue, calls queued, and waits
// until the queue merged or removed it. The queue picks the method and the
// message, and the repository setting deletes the branch. The host cannot pass
// a message, so it edits the text of the pull request before it queues it.
// After a removal it returns what GitHub says about it and no result. A result
// without an outcome means that ctx ended.
//
// One look without a merge and without a queue entry does not show a failure:
// the merge itself removes the entry, and GitHub can say so before the pull
// request reads as merged. A new removal with the reason "merged" is therefore
// waited out, and any other one is reported only when a second look agrees.
// Only removals after those of before are new.
func (c *Checker) queueOnce(ctx context.Context, pr PullRequest, st prState, before queue, onRepeat func([]string), queued func()) (Result, *queue) {
	// repeated is the text of a repeat during the wait after an edit.
	repeated := ""
	c.limit.head = st.HeadSHA
	if !before.InQueue {
		res, done := c.signOffText(ctx, pr, onRepeat)
		if done {
			return res, nil
		}
		repeated = res.Detail
	}
	inQueue := func(ctx context.Context) bool {
		q, err := repeatRead(ctx, c, func(ctx context.Context) (queue, error) { return c.queueState(ctx, pr, st.BaseRef) })
		return err == nil && q.InQueue
	}
	if res, done := c.mergeCall(ctx, pr, st.BaseRef, inQueue, "--match-head-commit", st.HeadSHA); done {
		return res, nil
	}
	queued()
	pause := c.pauses()
	failures := 0
	// outside tells that the last look found the open pull request without an entry.
	outside := false
	for {
		var wait time.Duration
		q, err := c.queueState(ctx, pr, st.BaseRef)
		if err == nil {
			wait = pause.next(fmt.Sprintf("%s %t %s %d %d %s", q.State, q.InQueue, q.EntryState, q.Position, q.Removals, q.Reason))
		} else {
			wait = pause.failed()
		}
		switch {
		case ctx.Err() != nil:
			return Result{}, nil
		case err != nil:
			failures++
			if failures >= c.maxErrors() {
				return Result{Outcome: wire.OutcomeError, Detail: err.Error()}, nil
			}
		case q.State == "MERGED":
			return Result{Outcome: wire.OutcomeOK, Detail: repeated}, nil
		case q.State == "CLOSED":
			return Result{Outcome: wire.OutcomeFailed, Detail: "pull request was closed without a merge"}, nil
		case q.InQueue:
			failures, outside = 0, false
		case q.Removals > before.Removals && strings.EqualFold(q.Reason, "merged"):
			failures = 0
		case !outside:
			failures, outside = 0, true
		default:
			return Result{}, &q
		}
		if !sleep(ctx, wait) {
			return Result{}, nil
		}
	}
}

// signOffText gives the text of a pull request the form of mergeBody when the
// repository takes the squash message from that text. An edit can start new
// checks, so they are waited for again. It returns done with a result when the
// pull request must not be queued. Otherwise the detail of the result holds the
// text of a repeat during that wait, or nothing.
func (c *Checker) signOffText(ctx context.Context, pr PullRequest, onRepeat func([]string)) (Result, bool) {
	repo := "repos/" + pr.Owner + "/" + pr.Repo
	message, err := repeatRead(ctx, c, func(ctx context.Context) (string, error) {
		out, err := c.Exec(ctx, "gh", "api", repo, "--jq", ".squash_merge_commit_message")
		if err != nil {
			return "", err
		}
		if out.ExitCode != 0 {
			return "", ghError("gh api repository", out)
		}
		return strings.TrimSpace(out.Stdout), nil
	})
	if err != nil {
		return failure(ctx, err), true
	}
	switch message {
	case "PR_BODY":
	case "", "null":
		// GitHub leaves the field out for a token without write access.
		return Result{Outcome: wire.OutcomeError, Detail: "the token of gh cannot read the merge settings of the repository: give it Contents: read and write"}, true
	default:
		return Result{}, false
	}
	signoff, err := c.signoff(ctx)
	if err != nil {
		return failure(ctx, err), true
	}
	// Read the text now: it may have changed while the checks were read.
	st, err := c.viewAgain(ctx, pr)
	if err != nil {
		return failure(ctx, err), true
	}
	body := mergeBody(st.Body, signoff)
	// Line ends and white space alone are no reason to edit.
	if body == strings.TrimSpace(strings.Join(bodyLines(st.Body), "\n")) {
		return Result{}, false
	}
	// -f sends the value as it is. -F would interpret it.
	out, err := c.Exec(ctx, "gh", "api", "-X", "PATCH", repo+"/pulls/"+strconv.Itoa(pr.Number), "-f", "body="+body)
	if err != nil {
		return failure(ctx, err), true
	}
	if out.ExitCode != 0 {
		return failure(ctx, ghError("gh api edit pull request", out)), true
	}
	// A workflow that starts on an edit needs a moment to show its check.
	if !sleep(ctx, c.Opts.Poll) {
		return Result{}, true
	}
	res, _ := c.waitForChecks(ctx, pr, onRepeat)
	if res.Outcome != wire.OutcomeOK || res.Detail == alreadyMergedDetail {
		return res, true
	}
	// Only the text of a repeat belongs to the result of the merge.
	if !strings.HasPrefix(res.Detail, passedOnRepeat) {
		res.Detail = ""
	} else {
		c.kept.repeated = res.Detail
	}
	return res, false
}

// mergeDirect squash merges a pull request whose base branch has no merge
// queue. A branch that is behind its base is rebased on the runner first, and
// the checks of the new head are waited for. GitHub would not sign the commits
// of a rebase it makes. The merge is pinned to the pushed commit, and only when
// it is the commit whose checks passed.
func (c *Checker) mergeDirect(ctx context.Context, pr PullRequest, st prState, rebase Rebase, onRepeat func([]string)) Result {
	// repeated is the text of a repeat during the wait after the rebase.
	repeated := ""
	behind, err := repeatRead(ctx, c, func(ctx context.Context) (int, error) { return c.behindBy(ctx, pr, st.BaseRef, st.HeadSHA) })
	if err != nil {
		return failure(ctx, err)
	}
	if behind > 0 {
		if st.Mergeable == "CONFLICTING" {
			return Result{Outcome: wire.OutcomeFailed, Detail: conflictDetail, Conflict: true}
		}
		if rebase == nil {
			return Result{Outcome: wire.OutcomeError, Detail: "the branch is behind its base and this runner cannot rebase it"}
		}
		if st.HeadRef == "" {
			return Result{Outcome: wire.OutcomeError, Detail: "GitHub did not name the head branch"}
		}
		pushed, err := rebase(ctx, st.HeadRef, st.BaseRef, st.HeadSHA)
		if err != nil {
			return c.rebaseFailed(ctx, pr, err)
		}
		if res, done := c.waitForNewHead(ctx, pr, st.HeadSHA, pushed); done {
			return res
		}
		fresh, text, res, done := c.waitForChecksOf(ctx, pr, pushed, foreignHeadDetail, onRepeat)
		if done {
			return res
		}
		st, repeated = fresh, text
	}
	return withRepeat(c.squashMerge(ctx, pr, st), repeated)
}

// rebaseFailed is the result of a rebase or its push that failed with err. The
// pull request may have been merged or closed in the meantime, and GitHub may
// have deleted the branch, so its state counts before the error.
func (c *Checker) rebaseFailed(ctx context.Context, pr PullRequest, err error) Result {
	// Without an answer of GitHub the error of the rebase counts.
	state, _ := c.stateNow(ctx, pr)
	switch state {
	case "MERGED":
		return Result{Outcome: wire.OutcomeOK, Detail: alreadyMergedDetail}
	case "CLOSED":
		return Result{Outcome: wire.OutcomeFailed, Detail: "pull request is closed"}
	}
	if errors.Is(err, workspace.ErrConflict) {
		return Result{Outcome: wire.OutcomeFailed, Detail: conflictDetail, Conflict: true}
	}
	return failure(ctx, fmt.Errorf("rebase the branch: %w", err))
}

// withRepeat puts the text of a repeat in front of the detail of a merge that
// ended ok.
func withRepeat(res Result, repeated string) Result {
	if res.Outcome == wire.OutcomeOK && repeated != "" {
		res.Detail = strings.TrimSpace(repeated + " " + res.Detail)
	}
	return res
}

// waitForChecksOf waits for the checks of headSHA and looks at the pull request
// again. It returns done with a result when the pull request must not be merged:
// the checks did not end ok, it is merged or closed, or the checked or the
// current head is no longer headSHA, which is answered with foreignDetail.
// repeated is the text of checks that passed on their repeat.
func (c *Checker) waitForChecksOf(ctx context.Context, pr PullRequest, headSHA, foreignDetail string, onRepeat func([]string)) (st prState, repeated string, res Result, done bool) {
	res, tested := c.waitForChecks(ctx, pr, onRepeat)
	if res.Outcome != wire.OutcomeOK || res.Detail == alreadyMergedDetail {
		return prState{}, "", res, true
	}
	// Only the text of a repeat belongs to the result of the merge.
	if strings.HasPrefix(res.Detail, passedOnRepeat) {
		repeated = res.Detail
		c.kept.repeated = repeated
	}
	st, err := c.viewAgain(ctx, pr)
	if err != nil {
		return prState{}, "", failure(ctx, err), true
	}
	switch {
	case st.State == "MERGED":
		return prState{}, "", Result{Outcome: wire.OutcomeOK, Detail: alreadyMergedDetail}, true
	case st.State == "CLOSED":
		return prState{}, "", Result{Outcome: wire.OutcomeFailed, Detail: "pull request is closed"}, true
	case tested == "":
		return prState{}, "", Result{Outcome: wire.OutcomeError, Detail: "GitHub did not name the head commit"}, true
	case tested != headSHA || st.HeadSHA != headSHA:
		return prState{}, "", Result{Outcome: wire.OutcomeFailed, Detail: foreignDetail}, true
	}
	return st, repeated, Result{}, false
}

// behindBy tells by how many commits the head is behind the base branch.
func (c *Checker) behindBy(ctx context.Context, pr PullRequest, base, headSHA string) (int, error) {
	path := "repos/" + pr.Owner + "/" + pr.Repo + "/compare/" + base + "..." + headSHA
	out, err := c.Exec(ctx, "gh", "api", path, "--jq", ".behind_by")
	if err != nil {
		return 0, err
	}
	if out.ExitCode != 0 {
		return 0, ghError("gh api compare", out)
	}
	n, err := strconv.Atoi(strings.TrimSpace(out.Stdout))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("read gh api compare: %q is not a number of commits", strings.TrimSpace(out.Stdout))
	}
	return n, nil
}

// waitForNewHead waits until GitHub shows newSHA as the head of the pull
// request in place of oldSHA. It returns done with a result when the wait ended
// without it, also when somebody else pushed a third commit.
func (c *Checker) waitForNewHead(ctx context.Context, pr PullRequest, oldSHA, newSHA string) (Result, bool) {
	pause := c.pauses()
	failures := 0
	for {
		var wait time.Duration
		st, err := c.view(ctx, pr)
		switch {
		case ctx.Err() != nil:
			return Result{}, true
		case err != nil:
			failures++
			if failures >= c.maxErrors() {
				return Result{Outcome: wire.OutcomeError, Detail: err.Error()}, true
			}
			wait = pause.failed()
		case st.State == "MERGED":
			return Result{Outcome: wire.OutcomeOK, Detail: alreadyMergedDetail}, true
		case st.State == "CLOSED":
			return Result{Outcome: wire.OutcomeFailed, Detail: "pull request is closed"}, true
		case st.HeadSHA == newSHA:
			return Result{}, false
		case st.HeadSHA != "" && st.HeadSHA != oldSHA:
			return Result{Outcome: wire.OutcomeFailed, Detail: foreignHeadDetail}, true
		default:
			failures = 0
			wait = pause.next(st.seen())
		}
		if !sleep(ctx, wait) {
			return Result{}, true
		}
	}
}

// squashMerge squash merges the pull request at its head with the sign-off of the host.
func (c *Checker) squashMerge(ctx context.Context, pr PullRequest, st prState) Result {
	c.limit.head = st.HeadSHA
	signoff, err := c.signoff(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	body := mergeBody(st.Body, signoff)
	if res, done := c.mergeCall(ctx, pr, st.BaseRef, nil, "--squash", "--match-head-commit", st.HeadSHA, "--delete-branch", "--subject="+strings.TrimSpace(st.Title)+" (#"+strconv.Itoa(pr.Number)+")", "--body="+body); done {
		return res
	}
	state, err := c.stateNow(ctx, pr)
	if err != nil {
		return failure(ctx, err)
	}
	if state != "MERGED" {
		return Result{Outcome: wire.OutcomeFailed, Detail: "the merge command succeeded but the pull request is " + strings.ToLower(state) + ", not merged (branch rules)"}
	}
	return Result{Outcome: wire.OutcomeOK}
}

// mergeCall runs gh pr merge with args, and once more when GitHub shows that
// the first call did nothing. Every call is confirmed by the server first. After
// an error or a timeout the call may have gone through, so the pull request is
// looked at before anything else: merged counts as done, and so does arrived,
// which may be nil. done is false when the caller goes on to read the state.
// A refusal by a rule of the base branch is answered by refusedMerge.
func (c *Checker) mergeCall(ctx context.Context, pr PullRequest, base string, arrived func(context.Context) bool, args ...string) (res Result, done bool) {
	var last error
	for attempt := range 2 {
		if c.confirm == nil {
			return Result{Outcome: wire.OutcomeError, Detail: "the runner has no way to confirm that it is still responsible; the pull request was not merged"}, true
		}
		if err := c.confirm(ctx); err != nil {
			if ctx.Err() != nil {
				return failure(ctx, err), true
			}
			return Result{Outcome: wire.OutcomeError, Detail: err.Error() + "; the pull request was not merged"}, true
		}
		out, err := c.Exec(ctx, "gh", append([]string{"pr", "merge", pr.URL()}, args...)...)
		if err == nil && out.ExitCode == 0 {
			return Result{}, false
		}
		// A call GitHub limited is not repeated here: after the wait the merge
		// starts again from the top.
		if errors.Is(err, errStalePass) || errors.Is(err, errAtLimit) {
			return failure(ctx, err), true
		}
		if err != nil {
			last = err
		} else {
			last = ghError("gh pr merge", out)
		}
		if state, err := c.stateNow(ctx, pr); err == nil && state == "MERGED" {
			return Result{Outcome: wire.OutcomeOK, Detail: alreadyMergedDetail}, true
		}
		if arrived != nil && arrived(ctx) {
			return Result{}, false
		}
		if ctx.Err() != nil || attempt == 1 {
			break
		}
	}
	if ctx.Err() != nil {
		return Result{}, true
	}
	return c.refusedMerge(ctx, pr, base, failure(ctx, last)), true
}

// stateNow asks GitHub for the state of a pull request. When the time of the
// check ends before GitHub answered, it asks for one more minute: the pull
// request may be merged.
func (c *Checker) stateNow(ctx context.Context, pr PullRequest) (string, error) {
	st, err := c.viewAgain(ctx, pr)
	if err != nil && ctx.Err() != nil {
		own, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		st, err = c.viewAgain(own, pr)
	}
	return st.State, err
}

// verdictAfterGrace reads the checks. A pull request without any check is
// looked at again until the grace period ended, like in wait_for_ci, unless a
// required check is missing: that one is waited for in any case.
func (c *Checker) verdictAfterGrace(ctx context.Context, pr PullRequest, st prState) (verdict, error) {
	grace := c.startGrace()
	pause := c.pauses()
	for {
		v, err := repeatRead(ctx, c, func(ctx context.Context) (verdict, error) { return c.verdict(ctx, pr, st) })
		left := c.Opts.NoChecksGrace - grace.elapsed()
		if err != nil || v.total > 0 || len(v.missing) > 0 || left <= 0 {
			return v, err
		}
		if !sleep(ctx, min(pause.next(v.seen), left)) {
			return v, ctx.Err()
		}
	}
}

// signoff returns the Signed-off-by line of the git identity of the host.
func (c *Checker) signoff(ctx context.Context) (string, error) {
	get := func(key string) (string, error) {
		out, err := c.Exec(ctx, "git", "config", "--get", key)
		if err != nil {
			return "", err
		}
		value := strings.TrimSpace(out.Stdout)
		if out.ExitCode != 0 || value == "" || strings.ContainsAny(value, "\r\n<>") {
			return "", fmt.Errorf("git config %s is not set on the host", key)
		}
		return value, nil
	}
	name, err := get("user.name")
	if err != nil {
		return "", err
	}
	email, err := get("user.email")
	if err != nil {
		return "", err
	}
	return "Signed-off-by: " + name + " <" + email + ">", nil
}

const aiTools = `claude|anthropic|copilot|chatgpt|openai|gemini|cursor|codex`

// attribution matches two kinds of line: a Co-Authored-By trailer that names a known
// AI tool, and a line that starts with "Generated with" or the robot emoji. A
// Signed-off-by line of a person is never one.
var attribution = regexp.MustCompile(`(?i)^\s*(co-authored-by:.*(` + aiTools + `).*|generated with\b.*|🤖.*)$`)

// mergeBody keeps the description of the pull request, drops the lines that
// name an AI tool as author and ends with the sign-off of the host, once.
func mergeBody(prBody, signoff string) string {
	kept := slices.DeleteFunc(bodyLines(prBody), attribution.MatchString)
	text := strings.TrimSpace(strings.Join(kept, "\n"))
	switch {
	case text == "":
		return signoff
	case slices.Contains(kept, signoff):
		return text
	case strings.HasPrefix(text[strings.LastIndex(text, "\n")+1:], "Signed-off-by:"):
		return text + "\n" + signoff
	default:
		return text + "\n\n" + signoff
	}
}

// bodyLines splits a description into lines without their line ends and
// without white space at their end.
func bodyLines(text string) []string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return lines
}

func failure(ctx context.Context, err error) Result {
	if ctx.Err() != nil {
		return Result{}
	}
	return Result{Outcome: wire.OutcomeError, Detail: err.Error()}
}

func ghError(what string, out Output) error {
	msg := strings.TrimSpace(out.Stderr)
	if msg == "" {
		msg = strings.TrimSpace(out.Stdout)
	}
	if len(msg) > 1000 {
		msg = msg[:1000] + "..."
	}
	return fmt.Errorf("%s failed with exit code %d: %s", what, out.ExitCode, msg)
}

// repeatRead calls read again after a transient error, until maxErrors calls in
// a row failed. It is for a single look. A loop that counts its failed looks
// itself calls GitHub directly, and a call that changes something never comes
// here.
func repeatRead[T any](ctx context.Context, c *Checker, read func(context.Context) (T, error)) (T, error) {
	for try := 1; ; try++ {
		v, err := read(ctx)
		if err == nil || !transient(err.Error()) || try >= c.maxErrors() || !sleep(ctx, c.Opts.Poll) {
			return v, err
		}
	}
}

func (c *Checker) maxErrors() int {
	if c.Opts.MaxErrors < 1 {
		return 5
	}
	return c.Opts.MaxErrors
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// MergeBody builds the body of the squash commit from the description of the pull request.
func MergeBody(prBody, signoff string) string { return mergeBody(prBody, signoff) }
