// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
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

// OSExec runs programs found through PATH at the time of the call.
func OSExec(dir string) Exec {
	return func(ctx context.Context, name string, args ...string) (Output, error) {
		path, err := exec.LookPath(name)
		if err != nil {
			return Output{}, fmt.Errorf("program %s not found: %w", name, err)
		}
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()
		cmd := exec.CommandContext(callCtx, path, args...) //nolint:gosec // fixed program names, argument list, URLs validated by ParsePullRequest
		cmd.Dir = dir
		cmd.WaitDelay = 5 * time.Second
		cmd.Env = config.ChildEnv(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1", "NO_COLOR=1", "GH_PAGER=cat", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		stdout := &capped{max: 4 << 20}
		stderr := &capped{max: 64 << 10}
		cmd.Stdout, cmd.Stderr = stdout, stderr
		err = cmd.Run()
		out := Output{Stdout: stdout.buf.String(), Stderr: stderr.buf.String()}
		var exit *exec.ExitError
		switch {
		case err == nil:
		case errors.As(err, &exit):
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if callCtx.Err() != nil {
				return out, fmt.Errorf("%s timed out after %s", name, callTimeout)
			}
			out.ExitCode = exit.ExitCode()
		default:
			if ctx.Err() == nil && callCtx.Err() != nil {
				return out, fmt.Errorf("%s timed out after %s", name, callTimeout)
			}
			return out, fmt.Errorf("run %s: %w", name, err)
		}
		return out, nil
	}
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
	// Poll is the pause between two looks at GitHub.
	Poll time.Duration
	// NoChecksGrace is how long a pull request without any check is waited for.
	NoChecksGrace time.Duration
	// MaxErrors is the number of failed looks in a row that end a wait with the outcome error.
	MaxErrors int
}

// DefaultOptions are the values of production.
func DefaultOptions() Options {
	return Options{Poll: 15 * time.Second, NoChecksGrace: 90 * time.Second, MaxErrors: 5}
}

// Checker runs check actions.
type Checker struct {
	Exec Exec
	Opts Options
}

// Request is one check.
type Request struct {
	Action         gen.CheckAction
	RepositoryURL  string
	PullRequestURL string
	Timeout        time.Duration
}

// Result is the answer of a check.
type Result struct {
	Outcome string
	Detail  string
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
	runCtx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	var res Result
	switch req.Action {
	case gen.WaitForCi:
		res = c.waitForCI(runCtx, pr)
	case gen.MergePullRequest:
		res = c.merge(runCtx, pr)
	case gen.WaitForMerge:
		res = c.waitForMerge(runCtx, pr)
	default:
		return Result{Outcome: wire.OutcomeError, Detail: fmt.Sprintf("unknown action %q", req.Action)}, nil
	}
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if runCtx.Err() != nil && res.Outcome == "" {
		return Result{Outcome: wire.OutcomeTimeout, Detail: fmt.Sprintf("no result after %s", req.Timeout)}, nil
	}
	return res, nil
}

type prState struct {
	State   string `json:"state"`
	HeadSHA string `json:"headRefOid"`
	Body    string `json:"body"`
}

func (c *Checker) view(ctx context.Context, pr PullRequest) (prState, error) {
	out, err := c.Exec(ctx, "gh", "pr", "view", pr.URL(), "--json", "state,headRefOid,body")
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

type check struct {
	Name   string `json:"name"`
	Bucket string `json:"bucket"`
}

type verdict struct {
	pending bool
	red     []string
	total   int
}

func (v verdict) ok() bool { return !v.pending && len(v.red) == 0 }

func (c *Checker) verdict(ctx context.Context, pr PullRequest) (verdict, error) {
	list, err := c.listChecks(ctx, pr, true)
	if err != nil {
		return verdict{}, err
	}
	if len(list) == 0 {
		if list, err = c.listChecks(ctx, pr, false); err != nil {
			return verdict{}, err
		}
	}
	v := verdict{total: len(list)}
	for _, ch := range list {
		switch ch.Bucket {
		case "pass", "skipping":
		case "fail", "cancel":
			v.red = append(v.red, ch.Name)
		default:
			v.pending = true
		}
	}
	sort.Strings(v.red)
	return v, nil
}

func (c *Checker) listChecks(ctx context.Context, pr PullRequest, requiredOnly bool) ([]check, error) {
	args := []string{"pr", "checks", pr.URL(), "--json", "name,bucket"}
	if requiredOnly {
		args = append(args, "--required")
	}
	out, err := c.Exec(ctx, "gh", args...)
	if err != nil {
		return nil, err
	}
	var list []check
	// gh exits with 1 for a red and 8 for a pending check but still prints the list.
	if jsonErr := json.Unmarshal([]byte(out.Stdout), &list); jsonErr != nil {
		stderr := strings.ToLower(out.Stderr)
		if strings.Contains(stderr, "no checks reported") || strings.Contains(stderr, "no required checks reported") {
			return nil, nil
		}
		return nil, ghError("gh pr checks", out)
	}
	return list, nil
}

func (c *Checker) waitForCI(ctx context.Context, pr PullRequest) Result {
	started := time.Now()
	failures := 0
	for {
		res, done, err := c.ciStep(ctx, pr, time.Since(started))
		switch {
		case ctx.Err() != nil:
			return Result{}
		case err != nil:
			failures++
			if failures >= c.maxErrors() {
				return Result{Outcome: wire.OutcomeError, Detail: err.Error()}
			}
		case done:
			return res
		default:
			failures = 0
		}
		if !sleep(ctx, c.Opts.Poll) {
			return Result{}
		}
	}
}

func (c *Checker) ciStep(ctx context.Context, pr PullRequest, waited time.Duration) (res Result, done bool, err error) {
	st, err := c.view(ctx, pr)
	if err != nil {
		return Result{}, false, err
	}
	switch st.State {
	case "MERGED":
		return Result{Outcome: wire.OutcomeOK, Detail: "pull request is already merged"}, true, nil
	case "CLOSED":
		return Result{Outcome: wire.OutcomeFailed, Detail: "pull request is closed"}, true, nil
	}
	v, err := c.verdict(ctx, pr)
	if err != nil {
		return Result{}, false, err
	}
	switch {
	case v.total == 0:
		if waited >= c.Opts.NoChecksGrace {
			return Result{Outcome: wire.OutcomeOK, Detail: "the pull request has no checks"}, true, nil
		}
		return Result{}, false, nil
	case v.pending:
		return Result{}, false, nil
	case len(v.red) > 0:
		return Result{Outcome: wire.OutcomeFailed, Detail: "Checks failed: " + strings.Join(v.red, ", ")}, true, nil
	default:
		return Result{Outcome: wire.OutcomeOK}, true, nil
	}
}

func (c *Checker) waitForMerge(ctx context.Context, pr PullRequest) Result {
	failures := 0
	for {
		st, err := c.view(ctx, pr)
		switch {
		case ctx.Err() != nil:
			return Result{}
		case err != nil:
			failures++
			if failures >= c.maxErrors() {
				return Result{Outcome: wire.OutcomeError, Detail: err.Error()}
			}
		case st.State == "MERGED":
			return Result{Outcome: wire.OutcomeOK}
		case st.State == "CLOSED":
			return Result{Outcome: wire.OutcomeFailed, Detail: "pull request was closed without a merge"}
		default:
			failures = 0
		}
		if !sleep(ctx, c.Opts.Poll) {
			return Result{}
		}
	}
}

func (c *Checker) merge(ctx context.Context, pr PullRequest) Result {
	st, err := c.view(ctx, pr)
	if err != nil {
		return failure(ctx, err)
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
	v, err := c.verdict(ctx, pr)
	if err != nil {
		return failure(ctx, err)
	}
	if v.pending {
		return Result{Outcome: wire.OutcomeFailed, Detail: "checks of the head commit have not finished"}
	}
	if len(v.red) > 0 {
		return Result{Outcome: wire.OutcomeFailed, Detail: "Checks failed: " + strings.Join(v.red, ", ")}
	}
	signoff, err := c.signoff(ctx)
	if err != nil {
		return failure(ctx, err)
	}
	body := mergeBody(st.Body, signoff)
	out, err := c.Exec(ctx, "gh", "pr", "merge", pr.URL(), "--squash", "--match-head-commit", st.HeadSHA, "--body="+body)
	if err != nil {
		return failure(ctx, err)
	}
	if out.ExitCode != 0 {
		// Somebody may have merged in the meantime: that is the wanted state.
		if again, viewErr := c.view(ctx, pr); viewErr == nil && again.State == "MERGED" {
			return Result{Outcome: wire.OutcomeOK, Detail: "pull request is already merged"}
		}
		return Result{Outcome: wire.OutcomeError, Detail: ghError("gh pr merge", out).Error()}
	}
	return Result{Outcome: wire.OutcomeOK}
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

var attribution = regexp.MustCompile(`(?i)^\s*(co-authored-by:.*(claude|anthropic|copilot|chatgpt|openai|gemini|\bai\b|\bllm\b).*|.*generated (with|by) .*(claude|anthropic|copilot|chatgpt|openai|gemini).*|🤖.*)$`)

// mergeBody keeps the description of the pull request, drops lines that name
// an AI as author and ends with the sign-off.
func mergeBody(prBody, signoff string) string {
	var kept []string
	for _, line := range strings.Split(strings.ReplaceAll(prBody, "\r\n", "\n"), "\n") {
		if attribution.MatchString(line) || strings.HasPrefix(strings.TrimSpace(line), "Signed-off-by:") {
			continue
		}
		kept = append(kept, line)
	}
	text := strings.TrimSpace(strings.Join(kept, "\n"))
	if text == "" {
		return signoff
	}
	return text + "\n\n" + signoff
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
