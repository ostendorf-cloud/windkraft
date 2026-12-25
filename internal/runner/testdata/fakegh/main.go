// SPDX-License-Identifier: Elastic-2.0

// Command fakegh stands in for the gh CLI in tests. FAKE_GH_DIR names a
// directory with state.json. Every call logs its arguments to calls.log and
// answers with the first scripted step of its kind. A step is removed after
// it ran, except the last one of a list.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
)

type step struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Exit   int    `json:"exit"`
}

type state struct {
	View   []step `json:"view"`
	Checks []step `json:"checks"`
	Merge  []step `json:"merge"`
	Auth   []step `json:"auth"`
	// MergeState answers a gh pr view that asks for autoMergeRequest, and
	// DisableAuto a gh pr merge --disable-auto. Without MergeState, the pull
	// request is open, mergeable and clean, with auto-merge off.
	MergeState  []step `json:"merge_state"`
	DisableAuto []step `json:"disable_auto"`
	// Runs, CheckRuns, Commit, Statuses and Repo answer gh api calls: Runs for
	// a path that ends in /actions/runs, CheckRuns for a path with /check-runs, Commit
	// for a path that ends in /commits/<ref>, Statuses for a path that ends in
	// /status, Repo otherwise. Edit answers a gh api call with PATCH.
	Runs      []step `json:"runs"`
	CheckRuns []step `json:"check_runs"`
	Commit    []step `json:"commit"`
	Statuses  []step `json:"statuses"`
	Repo      []step `json:"repo"`
	Edit      []step `json:"edit"`
	// Graphql answers gh api graphql and Compare a gh api path with /compare/.
	Graphql []step `json:"graphql"`
	Compare []step `json:"compare"`
	// Rules answers a gh api path with /rules/branches/ and Branch one with
	// /branches/. Without them, a branch requires no check.
	Rules  []step `json:"rules"`
	Branch []step `json:"branch"`
	// Alerts answers a gh api path that ends in /code-scanning/alerts. Without
	// it, a pull request has no alert.
	Alerts []step `json:"alerts"`
	// Jobs answers a gh api path that ends in /jobs, Run one workflow run and
	// Rerun the request to run failed jobs again. Without Runs, a commit has no
	// workflow run.
	Jobs     []step `json:"jobs"`
	Run      []step `json:"run"`
	Rerun    []step `json:"rerun"`
	NoBucket bool   `json:"no_bucket"`
	// RateLimit answers gh api rate_limit.
	RateLimit []step `json:"rate_limit"`
	// RunList answers gh run list, RunJobs gh run view with --json jobs and
	// RunLog gh run view with --log-failed.
	RunList []step `json:"run_list"`
	RunJobs []step `json:"run_jobs"`
	RunLog  []step `json:"run_log"`
	// HeadRepo and HeadRef name a bare repository and a ref in it. The commit
	// of the ref replaces headPlaceholder in an answer.
	HeadRepo string `json:"head_repo"`
	HeadRef  string `json:"head_ref"`
}

func main() {
	dir := os.Getenv("FAKE_GH_DIR")
	if dir == "" {
		fmt.Fprintln(os.Stderr, "FAKE_GH_DIR is not set")
		os.Exit(99)
	}
	log, err := os.OpenFile(filepath.Join(dir, "calls.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	line, _ := json.Marshal(os.Args[1:])
	fmt.Fprintf(log, "%s\n", line)
	_ = log.Close()

	script, err := testutil.OpenGHScript(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	data, err := io.ReadAll(script)
	_ = script.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}
	var st state
	if err := json.Unmarshal(data, &st); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(99)
	}

	args := os.Args[1:]
	if len(args) < 2 || (args[0] != "pr" && args[0] != "auth" && args[0] != "api" && args[0] != "run") {
		fmt.Fprintln(os.Stderr, "unexpected call")
		os.Exit(98)
	}
	if strings.Contains(strings.Join(args, " "), "--help") {
		fmt.Println("JSON FIELDS")
		if st.NoBucket {
			fmt.Println("  name, state")
		} else {
			fmt.Println("  bucket, name, state")
		}
		return
	}
	var list *[]step
	if args[0] == "auth" {
		args = []string{"auth", "auth"}
	}
	if args[0] == "run" {
		switch {
		case args[1] == "list":
			args = []string{"run", "run_list"}
		case slices.Contains(args, "--log-failed"):
			args = []string{"run", "run_log"}
		default:
			args = []string{"run", "run_jobs"}
		}
	}
	if args[0] == "api" {
		target := args[1]
		if target == "-X" && len(args) > 3 {
			target = args[3]
		}
		path, _, _ := strings.Cut(target, "?")
		switch {
		case slices.Contains(args, "PATCH"):
			args = []string{"api", "edit"}
		case path == "rate_limit":
			args = []string{"api", "rate_limit"}
		case path == "graphql":
			args = []string{"api", "graphql"}
		case strings.Contains(path, "/rules/branches/"):
			args = []string{"api", "rules"}
		case strings.HasSuffix(path, "/code-scanning/alerts"):
			args = []string{"api", "alerts"}
		case strings.Contains(path, "/branches/"):
			args = []string{"api", "branch"}
		case strings.Contains(path, "/compare/"):
			args = []string{"api", "compare"}
		case strings.HasSuffix(path, "/rerun-failed-jobs"):
			args = []string{"api", "rerun"}
		case strings.HasSuffix(path, "/jobs"):
			args = []string{"api", "jobs"}
		case strings.Contains(path, "/actions/runs/"):
			args = []string{"api", "run"}
		case strings.HasSuffix(path, "/actions/runs"):
			args = []string{"api", "runs"}
		case strings.Contains(path, "/check-runs"):
			args = []string{"api", "check_runs"}
		case isCommitPath(path):
			args = []string{"api", "commit"}
		case strings.HasSuffix(path, "/status"):
			args = []string{"api", "statuses"}
		default:
			args = []string{"api", "repo"}
		}
	}
	switch {
	case args[0] == "pr" && args[1] == "view" && strings.Contains(strings.Join(args, " "), "autoMergeRequest"):
		args = []string{"pr", "merge_state"}
	case args[0] == "pr" && args[1] == "merge" && slices.Contains(args, "--disable-auto"):
		args = []string{"pr", "disable_auto"}
	}
	switch args[1] {
	case "merge_state":
		if len(st.MergeState) == 0 {
			fmt.Print(`{"state":"OPEN","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","autoMergeRequest":null}`)
			return
		}
		list = &st.MergeState
	case "disable_auto":
		list = &st.DisableAuto
	case "auth":
		list = &st.Auth
	case "rules":
		if len(st.Rules) == 0 {
			fmt.Print(`[]`)
			return
		}
		list = &st.Rules
	case "branch":
		if len(st.Branch) == 0 {
			fmt.Print(`{}`)
			return
		}
		list = &st.Branch
	case "alerts":
		if len(st.Alerts) == 0 {
			fmt.Print(`[]`)
			return
		}
		list = &st.Alerts
	case "jobs":
		list = &st.Jobs
	case "run":
		list = &st.Run
	case "rerun":
		list = &st.Rerun
	case "runs":
		if len(st.Runs) == 0 {
			fmt.Print(`{"workflow_runs":[]}`)
			return
		}
		list = &st.Runs
	case "check_runs":
		list = &st.CheckRuns
	case "commit":
		list = &st.Commit
	case "statuses":
		list = &st.Statuses
	case "repo":
		list = &st.Repo
	case "edit":
		list = &st.Edit
	case "graphql":
		list = &st.Graphql
	case "rate_limit":
		list = &st.RateLimit
	case "compare":
		list = &st.Compare
	case "run_list":
		list = &st.RunList
	case "run_jobs":
		list = &st.RunJobs
	case "run_log":
		list = &st.RunLog
	case "view":
		list = &st.View
	case "merge":
		list = &st.Merge
	case "checks":
		list = &st.Checks
	default:
		fmt.Fprintln(os.Stderr, "unexpected call")
		os.Exit(98)
	}
	var s step
	if len(*list) > 0 {
		s = (*list)[0]
	}
	if len(*list) > 1 {
		// A step was consumed: write the state through a rename, so no reader sees
		// half a file. A script that a test replaced since the read is lost.
		*list = (*list)[1:]
		out, _ := json.Marshal(st)
		if err := testutil.ReplaceGHScript(dir, fmt.Sprintf("state.%d.tmp", os.Getpid()), out); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(99)
		}
	}
	if st.HeadRepo != "" && strings.Contains(s.Stdout, headPlaceholder) {
		out, err := exec.Command("git", "--git-dir="+st.HeadRepo, "rev-parse", "--verify", st.HeadRef).Output() //nolint:gosec,noctx // a test program with a repository of the test
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(99)
		}
		s.Stdout = strings.ReplaceAll(s.Stdout, headPlaceholder, strings.TrimSpace(string(out)))
	}
	fmt.Fprint(os.Stdout, s.Stdout)
	fmt.Fprint(os.Stderr, s.Stderr)
	os.Exit(s.Exit)
}

// headPlaceholder stands for the head commit of HeadRef in an answer.
const headPlaceholder = "@HEAD@"

// isCommitPath tells a path that ends in /commits/<ref> with no further segment.
func isCommitPath(path string) bool {
	_, ref, ok := strings.Cut(path, "/commits/")
	return ok && ref != "" && !strings.Contains(ref, "/")
}
