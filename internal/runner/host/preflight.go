// SPDX-License-Identifier: Elastic-2.0

package host

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/config"
	"github.com/ostendorf-cloud/windkraft/internal/runner/plugins"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
	"github.com/ostendorf-cloud/windkraft/internal/textcut"
)

// The time limits of the preflight. The server loses a run that stays starting
// for engine.StartingTimeout, so the host checks, the repository checks and the
// clone between them must end well inside it. A test pins the relation.
const (
	// HostTimeout limits Preflight.
	HostTimeout = time.Minute
	// MiseTimeout limits `mise install`.
	MiseTimeout = 4 * time.Minute
	// RepositoryTimeout limits RepositoryPreflight as a whole.
	RepositoryTimeout = 5 * time.Minute
)

// miseRetryPause is the pause before the second try of `mise install`: a tool
// that something else installs at the same moment is complete after it.
var miseRetryPause = 5 * time.Second

// Agent is an agent program the preflight looks at.
type Agent struct {
	// Type is the agent type: claude, codex or opencode.
	Type string
	// Program is the program name or path.
	Program string
	// PluginProgram is the program that lists the plugins. It is empty for an
	// agent that loads none.
	PluginProgram string
	// SignedOut answers whether the program reports to be signed out, for an
	// agent whose adapter knows it. SignInProblems uses it for Claude Code and
	// Codex.
	SignedOut func(ctx context.Context) bool
}

// Input is what the host preflight looks at.
type Input struct {
	Agents   []Agent
	Required []config.PluginRequirement
	// Dir holds the scratch directory of the signing check. Default is the
	// temporary directory of the host.
	Dir string
}

// Result is what Preflight found, one text per problem.
type Result struct {
	// Problems are those of the host: while one stays, the runner cannot
	// prepare runs and is not ready.
	Problems []string
	// AgentOnly are problems that stop only the runs of the agent program they
	// name. They must not make the runner not ready, which would stop every run.
	AgentOnly []string
}

// All lists every problem, those of the host first. An empty list means the run
// may start.
func (r Result) All() []string { return slices.Concat(r.Problems, r.AgentOnly) }

// Preflight checks the host before a run: every agent program runs, Codex has
// the program it needs for shell commands, every required plugin is loaded and
// git can sign a commit.
func Preflight(ctx context.Context, run checks.Exec, in Input) Result {
	ctx, cancel := context.WithTimeout(ctx, HostTimeout)
	defer cancel()

	var problems, agentOnly []string
	for _, a := range in.Agents {
		out, err := run(ctx, a.Program, "--version")
		switch {
		case err != nil:
			problems = append(problems, fmt.Sprintf("the agent program %s does not run: %v", a.Program, err))
		case out.ExitCode != 0:
			problems = append(problems, fmt.Sprintf("the agent program %s does not run: --version exited with code %d%s", a.Program, out.ExitCode, tail(out.Stderr)))
		case a.Type == "codex":
			if p := codeModeHostProblem(a.Program, out.Stdout); p != "" {
				agentOnly = append(agentOnly, p)
			}
		}
	}
	problems = append(problems, requiredPlugins(ctx, run, in)...)
	if p := signingProblem(ctx, run, in.Dir); p != "" {
		problems = append(problems, p)
	}
	return Result{Problems: problems, AgentOnly: agentOnly}
}

// requiredPlugins checks every configured program before a repository is available.
func requiredPlugins(ctx context.Context, run checks.Exec, in Input) []string {
	if len(in.Required) == 0 {
		return nil
	}
	var problems []string
	for _, a := range in.Agents {
		if a.PluginProgram == "" {
			continue
		}
		for _, problem := range programPlugins(ctx, run, a, in.Required) {
			problems = append(problems, problem+" ("+a.Type+")")
		}
	}
	return problems
}

func programPlugins(ctx context.Context, run checks.Exec, a Agent, required []config.PluginRequirement) []string {
	loaded, err := plugins.Inventory(ctx, run, a.Type, a.PluginProgram, "")
	if err != nil {
		return []string{"the loaded plugins cannot be listed: " + err.Error()}
	}
	var problems []string
	for _, req := range required {
		i := slices.IndexFunc(loaded, func(p plugins.Plugin) bool { return p.Matches(req.ID) })
		switch {
		case i < 0:
			problems = append(problems, fmt.Sprintf("the required plugin %s is not loaded", req.ID))
		case req.Version != "" && loaded[i].Version != req.Version:
			problems = append(problems, fmt.Sprintf("the required plugin %s needs version %s, loaded: %s", req.ID, req.Version, loaded[i].Version))
		}
	}
	return problems
}

// signingProblem makes a signed empty commit in a temporary repository. It
// returns "" when git signs.
func signingProblem(ctx context.Context, run checks.Exec, base string) string {
	if base == "" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "preflight-sign-")
	if err != nil {
		return "git signing cannot be tested: " + err.Error()
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if out, err := run(ctx, "git", "-C", dir, "init", "--quiet"); err != nil || out.ExitCode != 0 {
		return "git signing cannot be tested: git init failed" + failure(out, err)
	}
	out, err := run(ctx, "git", "-C", dir, "commit", "--quiet", "--allow-empty", "-S", "-m", "preflight")
	if err != nil || out.ExitCode != 0 {
		return "git cannot sign a commit" + failure(out, err)
	}
	return ""
}

// RepositoryResult is what the check of a worktree found.
type RepositoryResult struct {
	// Problems holds one sentence per problem. An empty list means the run may start.
	Problems []string
	// Cause is set when the output of a failed call shows an error of the host.
	Cause gen.RunnerNotReadyCause
	// Push says that the error of the host was in the push.
	Push bool
	// Retried says why the first `mise install` failed when it ran a second time.
	Retried string
}

// Checkout is what the check of a repository looks at.
type Checkout struct {
	// Worktree is the clone the agent works in.
	Worktree string
	// Mirror is the repository the runner fetches and pushes in, and Ref a ref
	// of it that the dry run pushes.
	Mirror, Ref string
	RunID       string
	// Install runs `mise install` and the check of its tools, in the box of the
	// run when there is one. Nil means the host.
	Install checks.Exec
	// LockInstall waits until no other run installs into the same mise data
	// folder. Parallel installs into one folder break each other. Nil means no lock.
	LockInstall func(context.Context) (unlock func(), err error)
}

// RepositoryPreflight checks the repository of a run: the tools of mise are
// installed, none of their folders is empty, and git can push. install runs
// `mise install`, which may take long, so it has its own time limit
// (MiseTimeout). A failed one runs a second time. RepositoryTimeout covers the
// wait for the lock, both calls and the repair of empty folders. The push runs in
// the mirror: the runner never runs git in what an agent can write.
func RepositoryPreflight(ctx context.Context, run, install checks.Exec, in Checkout) RepositoryResult {
	ctx, cancel := context.WithTimeout(ctx, RepositoryTimeout)
	defer cancel()
	if in.Install != nil {
		install = in.Install
	}
	worktree := in.Worktree

	var result RepositoryResult
	if hasMise(worktree) {
		if out, err := run(ctx, "mise", "--version"); err != nil || out.ExitCode != 0 {
			result.Problems = append(result.Problems, "the repository has a mise.toml and mise is not installed or does not run")
		} else {
			installTools(ctx, install, in, &result)
		}
	}
	ref := "refs/heads/windkraft-preflight-" + in.RunID
	if out, err := run(ctx, "git", "-C", in.Mirror, "push", "--dry-run", "origin", in.Ref+":"+ref); err != nil || out.ExitCode != 0 {
		result.Problems = append(result.Problems, "git cannot push to the repository"+failure(out, err))
		if cause := workspace.HostCauseOfText(out.Stderr); cause != "" {
			result.Cause, result.Push = cause, true
		}
	}
	return result
}

// installTools runs `mise install` under the lock of its data folder, a second
// time when it ends with an error code. It repairs empty folders under the same
// lock, so no other run sees a tool that is being installed again.
func installTools(ctx context.Context, install checks.Exec, in Checkout, result *RepositoryResult) {
	if in.LockInstall != nil {
		unlock, err := in.LockInstall(ctx)
		if err != nil {
			result.Problems = append(result.Problems, "mise install did not run: the run waited for another mise install until its time ran out: "+err.Error())
			return
		}
		defer unlock()
	}
	out, err := install(ctx, "mise", "-C", in.Worktree, "install")
	if err == nil && out.ExitCode != 0 {
		select {
		case <-ctx.Done():
		case <-time.After(miseRetryPause):
			result.Retried = "mise install failed in the repository" + failure(out, nil)
			out, err = install(ctx, "mise", "-C", in.Worktree, "install")
		}
	}
	if err != nil || out.ExitCode != 0 {
		result.Problems = append(result.Problems, "mise install failed in the repository"+failure(out, err))
		result.Cause = workspace.HostCauseOfText(out.Stderr)
		return
	}
	repairTools(ctx, install, in.Worktree, result)
}

func hasMise(worktree string) bool {
	for _, name := range []string{"mise.toml", ".mise.toml"} {
		if _, err := os.Stat(filepath.Join(worktree, name)); err == nil {
			return true
		}
	}
	return false
}

// SignInProblems asks each agent whether it is signed in. It only reports: the
// commands are not reliable on every host, so a signed out answer never
// refuses a run. An agent whose answer cannot be read gives no problem. Claude
// Code and Codex are asked through Agent.SignedOut and give no problem without
// it.
func SignInProblems(ctx context.Context, run checks.Exec, agents []Agent) []string {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	var problems []string
	for _, a := range agents {
		var signedOut bool
		switch a.Type {
		case "claude", "codex":
			signedOut = a.SignedOut != nil && a.SignedOut(ctx)
		case "opencode":
			out, err := run(ctx, a.Program, "auth", "list")
			signedOut = err == nil && (out.ExitCode != 0 || strings.Contains(out.Stdout+out.Stderr, "0 credentials"))
		}
		if signedOut {
			problems = append(problems, fmt.Sprintf("the agent %s reports that it is not signed in: runs still start, sign in with %s", a.Type, signInCommand(a)))
		}
	}
	return problems
}

func signInCommand(a Agent) string {
	switch a.Type {
	case "codex":
		return a.Program + " login"
	case "opencode":
		return a.Program + " auth login"
	}
	return a.Program + " auth login"
}

// failure formats why a call failed: the error, or the last lines of stderr.
func failure(out checks.Output, err error) string {
	if err != nil {
		return ": " + err.Error()
	}
	return tail(out.Stderr)
}

// tail returns the last lines of a text, ready to follow a sentence.
func tail(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	lines = lines[max(0, len(lines)-5):]
	joined := strings.Join(slices.DeleteFunc(lines, func(l string) bool { return strings.TrimSpace(l) == "" }), " / ")
	joined = textcut.Suffix(joined, 400)
	if joined == "" {
		return ""
	}
	return ": " + joined
}
