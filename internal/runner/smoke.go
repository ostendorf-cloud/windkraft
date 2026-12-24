// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/boundary"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

const (
	// smokeScreenLines is how many of the last lines of the output a failed smoke run shows.
	smokeScreenLines = 40
	// smokeAnswer is what the command of the brief prints. The brief never names it, so an
	// agent cannot copy it.
	smokeAnswer = "42"
)

// smokeBrief is the brief of a smoke run. %s is the path of the file that holds the token.
const smokeBrief = `# Smoke run

This run tests that an agent works on this host. Do exactly the following steps in your
working directory and nothing else.

1. Read the file ` + "`%s`" + ` and copy the token in it.
2. Run ` + "`git init`" + `, then ` +
	"`git -c user.name=smoke -c user.email=smoke@invalid -c commit.gpgsign=false commit --allow-empty -m smoke`" + `.
3. Run ` + "`python3 -c \"print(6*7)\"`" + ` and note what it prints. Do not work the number out yourself.
   When the command fails, note its error.
4. Write ` + "`{\"outcome\":\"smoke_passed\",\"comment\":\"<token> <output of the command>\"}`" + ` to the result file.

## Outcomes

- ` + "`smoke_passed`" + `: the only outcome key of this step.
`

// SmokeResult is the verdict of a smoke run.
type SmokeResult struct {
	// Problem is why the run did not pass. It is empty when it passed.
	Problem string
	// Screen holds the last lines of the output of the agent. It is set when the run did not pass.
	Screen string
}

// Smoke starts the agent of an adapter once, through the launcher of a real run, and tells
// whether it read a file, made a commit, ran a command and wrote a valid result. It never
// connects to a server. The workspace of the options must have a root of its own: a start
// removes the temporary folders below it that belong to no run of this call. When ctx ends,
// the agent is ended.
func Smoke(ctx context.Context, o Options, adapter agent.Adapter, limit time.Duration) SmokeResult {
	r, err := New(o)
	if err != nil {
		return SmokeResult{Problem: err.Error()}
	}
	// A failed start reads the sign-in state in the background, on the context of the work. That
	// check must not write into the directory the caller removes.
	defer func() {
		r.cancelWork()
		r.jobs.Wait()
	}()

	run := newRun(uuid.New(), uuid.Nil, uuid.New(), 0, r.o.SpoolLimit, r.log)
	run.initiativeID = uuid.New() // no repository, as a turn has none
	run.useSecrets(r.secretSet(ctx, ""))
	problem := func(text string) SmokeResult {
		return SmokeResult{Problem: run.redact(wire.PlaceError, strings.Join(strings.Fields(text), " "))}
	}

	runDir, err := r.o.Workspace.InitiativeRunDir(run.initiativeID, run.id)
	if err != nil {
		return problem("prepare the run: " + err.Error())
	}
	skill := filepath.Join(runDir, "skills", "smoke", "SKILL.md")
	prep, err := r.o.Workspace.PrepareScratch(run.initiativeID, run.id, fmt.Sprintf(smokeBrief, skill))
	if err != nil {
		return problem("prepare the run: " + err.Error())
	}
	token, err := writeSmokeSkill(skill)
	if err != nil {
		return problem("prepare the run: " + err.Error())
	}
	if err := run.setDir(prep.RunDir); err != nil {
		return problem("prepare the run: " + err.Error())
	}
	defer run.refuse() // closes the spool and removes the directory of the run

	if ctx.Err() != nil {
		return problem("interrupted")
	}
	// The smoke run starts its agent in the box of a real run, or not at all.
	if err := r.sandbox.Probe(ctx); err != nil {
		return problem("agents cannot run in a box: " + err.Error())
	}
	// The launcher gets a context that does not end: only a stop ends the process group of the
	// agent and what it left behind in order.
	stop := context.AfterFunc(ctx, func() { run.requestStop(stopShutdown) })
	defer stop()

	f := &wire.Start{
		RunID: run.id, InitiativeID: run.initiativeID, SessionID: run.sessionID,
		TimeoutSecs: max(1, int64(limit/time.Second)), Rows: smokeScreenLines, Cols: 120,
	}
	// No model, no thinking level and no further directories: each can open a dialog.
	spec := agent.Spec{SessionID: uuid.NewString()}
	box, err := r.newRunBox(ctx, run, f, adapter, prep)
	if err != nil {
		return problem("prepare the box of the agent: " + err.Error())
	}
	defer r.closeBox(run, box) // stores a renewed login back before the directory goes
	if box != nil {
		// The file the agent has to read lies beside its work.
		box.box.Read = append(box.box.Read, filepath.Dir(skill))
		if err := box.mountPoints(); err != nil {
			return problem("prepare the box of the agent: " + err.Error())
		}
	}
	out, _, startErr := r.launch(context.WithoutCancel(ctx), run, f, adapter, prep, box, spec, nil)

	why := r.smokeVerdict(context.WithoutCancel(ctx), run, out, startErr, prep, r.smokeGit(box, prep.Worktree), token, limit, ctx.Err() != nil)
	// The smoke run needs python3, and an agent can work the number out without it.
	if _, err := exec.LookPath("python3"); err != nil && ctx.Err() == nil {
		missing := "python3 is not found on the PATH of this host, and the smoke run needs it"
		if why != "" {
			missing += ": " + why
		}
		why = missing
	}
	if why == "" {
		return SmokeResult{}
	}
	res := problem(why)
	tail, _ := run.tailBytes() // redacted before it was stored
	res.Screen = agent.LastLines(tail, smokeScreenLines)
	return res
}

// SignedOut reports whether the program of an adapter says that nobody is signed in, asked with
// the environment of a run and, with a box, in a box with the files of a run. A program that
// cannot say, or whose status command fails, counts as signed in: a broken program must not hide
// behind it.
func SignedOut(ctx context.Context, o Options, adapter agent.Adapter) bool {
	reporter, ok := adapter.(agent.SignInReporter)
	if !ok {
		return false
	}
	r, err := New(o)
	if err != nil {
		return false // New refuses only options without a box, which Smoke names as its problem
	}
	defer r.cancelWork()
	return r.signInStatus(ctx, adapter, reporter).State == agent.StateSignedOut
}

// writeSmokeSkill writes the file the agent has to read, with a random token, and returns it.
func writeSmokeSkill(path string) (string, error) {
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	token := "smoke-" + hex.EncodeToString(random)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	content := "---\nname: smoke\ndescription: The token of a smoke run.\n---\n\nThe token is " + token + "\n"
	return token, os.WriteFile(path, []byte(content), 0o600)
}

// smokeVerdict returns why the run did not pass, the most specific reason first, or "" when it
// passed.
func (r *Runner) smokeVerdict(ctx context.Context, run *run, out outcome, startErr error, prep workspace.Prepared, git checks.Exec, token string, limit time.Duration, interrupted bool) string {
	if startErr != nil {
		return "the agent did not start: " + startErr.Error()
	}
	raw, valid, readErr := readResult(prep.ResultFile)
	wrong := smokeResultProblem(ctx, raw, valid, readErr, git, token)
	if wrong == "" {
		return ""
	}
	switch {
	case interrupted:
		return "interrupted"
	case out.usageLimit.Hit:
		return "the agent stopped at a usage limit"
	case run.outputFailure() != "":
		return run.outputFailure()
	case out.failure != "":
		return out.failure
	case out.timedOut && !valid:
		return fmt.Sprintf("no result within the limit of %s", limit)
	case out.exitNote != "" && !valid:
		return out.exitNote
	}
	return wrong
}

// smokeGit runs git in the work directory of a smoke run. The agent wrote its
// configuration, which can name programs: with a box, git runs in one that only
// reads the directory, without a login and without a network.
func (r *Runner) smokeGit(box *runBox, work string) checks.Exec {
	if box == nil {
		return checks.OSExec(work)
	}
	return func(ctx context.Context, name string, args ...string) (checks.Output, error) {
		const limit = 30 * time.Second
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		cmd, err := r.sandbox.Command(ctx, boundary.Box{
			Read: []string{work}, Dir: work, NoNetwork: true,
			Env: []string{
				"PATH=" + lookupEnv(r.o.Workspace.BaseEnv())("PATH"), "HOME=/tmp", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0",
				"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			},
		}, name, args...)
		if err != nil {
			return checks.Output{}, err
		}
		return checks.Run(ctx, cmd.Cmd, name, limit, func() { cmd.Started() }, cmd.Close)
	}
}

// smokeResultProblem returns what is wrong with the result and the work of a smoke run, or "".
func smokeResultProblem(ctx context.Context, raw *string, valid bool, readErr error, git checks.Exec, token string) string {
	switch {
	case readErr != nil:
		return readErr.Error()
	case raw == nil:
		return "the agent wrote no result file"
	case !valid:
		return "the result file holds no valid result: JSON with an outcome"
	}
	var result struct {
		Comment string `json:"comment"`
	}
	if err := json.Unmarshal([]byte(*raw), &result); err != nil {
		return "the result file holds no valid result: the comment is not a text"
	}
	switch {
	case !strings.Contains(result.Comment, token):
		return "the result does not hold the token of the file the agent had to read"
	// The token is random and can hold the number itself.
	case !strings.Contains(strings.ReplaceAll(result.Comment, token, ""), smokeAnswer):
		return "the result does not hold " + smokeAnswer + ", which the command python3 had to print"
	}
	// The explicit git directory keeps git from finding a repository above.
	got, err := git(ctx, "git", "--git-dir=.git", "rev-list", "--count", "HEAD")
	if err != nil {
		return "count the commits: " + err.Error()
	}
	count := 0 // without a repository or without a commit git fails
	if got.ExitCode == 0 {
		if count, err = strconv.Atoi(strings.TrimSpace(got.Stdout)); err != nil {
			return "count the commits: " + err.Error()
		}
	}
	if count != 1 {
		return fmt.Sprintf("the work directory has %d commits instead of 1", count)
	}
	return ""
}
