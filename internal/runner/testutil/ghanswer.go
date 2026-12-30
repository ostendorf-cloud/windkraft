// SPDX-License-Identifier: Elastic-2.0

package testutil

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// GHStep is one scripted answer of the fake gh.
type GHStep struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr,omitempty"`
	Exit   int    `json:"exit,omitempty"`
}

// GHScript holds the answers of the fake gh, one list for each kind of call. A
// call takes the first step of its list and drops it, except the last one. A
// call whose list is empty is an error: a test scripts every call it causes.
type GHScript struct {
	Auth        []GHStep `json:"auth,omitempty"`         // gh auth status and gh auth token
	View        []GHStep `json:"view,omitempty"`         // gh pr view
	MergeState  []GHStep `json:"merge_state,omitempty"`  // gh pr view that asks for autoMergeRequest
	Lines       []GHStep `json:"lines,omitempty"`        // gh pr view that asks for additions
	Checks      []GHStep `json:"checks,omitempty"`       // gh pr checks
	Merge       []GHStep `json:"merge,omitempty"`        // gh pr merge
	DisableAuto []GHStep `json:"disable_auto,omitempty"` // gh pr merge --disable-auto
	RunList     []GHStep `json:"run_list,omitempty"`     // gh run list
	RunJobs     []GHStep `json:"run_jobs,omitempty"`     // gh run view --json jobs
	RunLog      []GHStep `json:"run_log,omitempty"`      // gh run view --log-failed

	// The rest answers gh api. The paths follow repos/<owner>/<repository>.
	Pulls     []GHStep `json:"pulls,omitempty"`
	RateLimit []GHStep `json:"rate_limit,omitempty"` // rate_limit
	Graphql   []GHStep `json:"graphql,omitempty"`    // graphql
	UserRepos []GHStep `json:"user_repos,omitempty"` // user/repos
	Repo      []GHStep `json:"repo,omitempty"`       // the repository itself
	Edit      []GHStep `json:"edit,omitempty"`       // PATCH /pulls/<number>
	Rules     []GHStep `json:"rules,omitempty"`      // /rules/branches/<branch>
	Branch    []GHStep `json:"branch,omitempty"`     // /branches/<branch>
	Alerts    []GHStep `json:"alerts,omitempty"`     // /code-scanning/alerts
	Compare   []GHStep `json:"compare,omitempty"`    // /compare/<base>...<head>
	Commit    []GHStep `json:"commit,omitempty"`     // /commits/<ref>
	CheckRuns []GHStep `json:"check_runs,omitempty"` // /commits/<ref>/check-runs
	Statuses  []GHStep `json:"statuses,omitempty"`   // /commits/<ref>/status
	Runs      []GHStep `json:"runs,omitempty"`       // /actions/runs
	Run       []GHStep `json:"run,omitempty"`        // /actions/runs/<id>
	Jobs      []GHStep `json:"jobs,omitempty"`       // /actions/runs/<id>/jobs, also of one attempt
	Rerun     []GHStep `json:"rerun,omitempty"`      // POST /actions/runs/<id>/rerun-failed-jobs

	// NoBucket makes gh pr checks an old one that knows no bucket.
	NoBucket bool `json:"no_bucket,omitempty"`
	// HeadRepo and HeadRef name a bare repository and a ref in it. The commit of
	// the ref replaces @HEAD@ in an answer of the program.
	HeadRepo string `json:"head_repo,omitempty"`
	HeadRef  string `json:"head_ref,omitempty"`
}

// WithGHDefaults fills the lists that s leaves empty and that only read the state
// around a test: gh is signed in, and the pull request is open and mergeable, up to
// date with a base branch without rules, runs or a merge queue. A call that
// changes something, and the pull request, its checks, jobs and logs, have no
// default.
func WithGHDefaults(s GHScript) GHScript {
	for _, d := range []struct {
		list   *[]GHStep
		answer GHStep
	}{
		{&s.Auth, GHStep{}},
		{&s.UserRepos, GHStep{}},
		{&s.MergeState, GHStep{Stdout: `{"state":"OPEN","mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","autoMergeRequest":null}`}},
		{&s.Lines, GHStep{Stdout: `{"additions":12,"deletions":3}`}},
		{&s.Graphql, GHStep{Stdout: `{"data":{"repository":{"mergeQueue":null,"pullRequest":{"state":"OPEN","mergeQueueEntry":null,"timelineItems":{"filteredCount":0,"nodes":[]}}}}}`}},
		{&s.Compare, GHStep{Stdout: "0\n"}},
		{&s.Rules, GHStep{Stdout: "[]"}},
		{&s.Branch, GHStep{Stdout: "{}"}},
		{&s.Alerts, GHStep{Stdout: "[]"}},
		{&s.Runs, GHStep{Stdout: `{"workflow_runs":[]}`}},
		{&s.Commit, GHStep{Stderr: "gh: Not Found (HTTP 404)", Exit: 1}},
		{&s.Repo, GHStep{Stdout: "COMMIT_MESSAGES\n"}},
	} {
		if len(*d.list) == 0 {
			*d.list = []GHStep{d.answer}
		}
	}
	return s
}

// jsonFields are the fields that gh 2.107 knows for --json. A call that names
// another one fails, as it does with gh.
var jsonFields = map[string]string{
	"pr view": "additions assignees author autoMergeRequest baseRefName baseRefOid body changedFiles closed closedAt closingIssuesReferences comments commits " +
		"createdAt deletions files fullDatabaseId headRefName headRefOid headRepository headRepositoryOwner id isCrossRepository isDraft labels latestReviews " +
		"maintainerCanModify mergeCommit mergeStateStatus mergeable mergedAt mergedBy milestone number potentialMergeCommit projectCards projectItems " +
		"reactionGroups reviewDecision reviewRequests reviews state statusCheckRollup title updatedAt url",
	"pr checks": "bucket completedAt description event link name startedAt state workflow",
	"run list":  "attempt conclusion createdAt databaseId displayTitle event headBranch headSha name number startedAt status updatedAt url workflowDatabaseId workflowName",
	"run view":  "attempt conclusion createdAt databaseId displayTitle event headBranch headSha jobs name number startedAt status updatedAt url workflowDatabaseId workflowName",
}

// Answer takes the next step for the arguments of a call. Like gh, it prints only
// the fields that --json names.
func (s *GHScript) Answer(args []string) (GHStep, error) {
	if slices.Equal(args, []string{"pr", "checks", "--help"}) {
		if s.NoBucket {
			return GHStep{Stdout: "JSON FIELDS\n  name, state\n"}, nil
		}
		return GHStep{Stdout: "JSON FIELDS\n  bucket, name, state\n"}, nil
	}
	var fields []string
	if i := slices.Index(args, "--json"); i >= 0 && i+1 < len(args) {
		fields = strings.Split(args[i+1], ",")
		known := strings.Fields(jsonFields[strings.Join(args[:2], " ")])
		for _, f := range fields {
			if !slices.Contains(known, f) {
				return GHStep{}, fmt.Errorf("unknown JSON field %q in the call %q", f, args)
			}
		}
	}
	list := s.list(args)
	if list == nil {
		return GHStep{}, fmt.Errorf("the fake gh does not know the call %q", args)
	}
	if len(*list) == 0 {
		return GHStep{}, fmt.Errorf("the script has no answer for the call %q", args)
	}
	next := (*list)[0]
	if len(*list) > 1 {
		*list = (*list)[1:]
	}
	if fields != nil {
		next.Stdout = onlyFields(next.Stdout, fields)
	}
	return next, nil
}

func (s *GHScript) list(args []string) *[]GHStep {
	if len(args) < 2 {
		return nil
	}
	switch args[0] + " " + args[1] {
	case "auth status", "auth token":
		return &s.Auth
	case "pr view":
		if i := slices.Index(args, "--json"); i >= 0 && i+1 < len(args) && strings.Contains(args[i+1], "autoMergeRequest") {
			return &s.MergeState
		}
		if i := slices.Index(args, "--json"); i >= 0 && i+1 < len(args) && strings.Contains(args[i+1], "additions") {
			return &s.Lines
		}
		return &s.View
	case "pr checks":
		return &s.Checks
	case "pr merge":
		if slices.Contains(args, "--disable-auto") {
			return &s.DisableAuto
		}
		return &s.Merge
	case "run list":
		return &s.RunList
	case "run view":
		if slices.Contains(args, "--log-failed") {
			return &s.RunLog
		}
		return &s.RunJobs
	}
	if args[0] != "api" {
		return nil
	}
	method, target := "GET", args[1]
	if target == "-X" && len(args) > 3 {
		method, target = args[2], args[3]
	}
	path, _, _ := strings.Cut(target, "?")
	return s.apiList(method, path)
}

func (s *GHScript) apiList(method, path string) *[]GHStep {
	switch method + " " + path {
	case "GET rate_limit":
		return &s.RateLimit
	case "GET user/repos":
		return &s.UserRepos
	case "GET graphql":
		return &s.Graphql
	}
	// repos, the owner and the repository, then the path inside of it.
	p := strings.Split(path, "/")
	if len(p) < 3 || p[0] != "repos" || slices.Contains(p, "") {
		return nil
	}
	p = p[3:]
	if method == "GET" && slices.Equal(p, []string{"pulls"}) {
		return &s.Pulls
	}
	is := func(want ...string) bool {
		return slices.EqualFunc(p, want, func(got, want string) bool { return want == "*" || got == want })
	}
	// The name of a branch can hold slashes.
	under := func(want ...string) bool { return len(p) > len(want) && slices.Equal(p[:len(want)], want) }
	switch method {
	case "PATCH":
		if is("pulls", "*") {
			return &s.Edit
		}
	case "POST":
		if is("actions", "runs", "*", "rerun-failed-jobs") {
			return &s.Rerun
		}
	case "GET":
		switch {
		case is():
			return &s.Repo
		case under("rules", "branches"):
			return &s.Rules
		case under("branches"):
			return &s.Branch
		case under("compare") && strings.Contains(path, "..."):
			return &s.Compare
		case is("code-scanning", "alerts"):
			return &s.Alerts
		case is("actions", "runs"):
			return &s.Runs
		case is("actions", "runs", "*"):
			return &s.Run
		case is("actions", "runs", "*", "jobs"), is("actions", "runs", "*", "attempts", "*", "jobs"):
			return &s.Jobs
		case len(p) > 2 && p[0] == "commits" && p[len(p)-1] == "check-runs":
			return &s.CheckRuns
		case len(p) > 2 && p[0] == "commits" && p[len(p)-1] == "status":
			return &s.Statuses
		case under("commits"):
			return &s.Commit
		}
	}
	return nil
}

// onlyFields drops the fields of an object, or of each object of a list, that a
// call did not ask for. Text that is no JSON stays as it is.
func onlyFields(text string, fields []string) string {
	drop := func(o map[string]json.RawMessage) {
		for name := range o {
			if !slices.Contains(fields, name) {
				delete(o, name)
			}
		}
	}
	var one map[string]json.RawMessage
	var many []map[string]json.RawMessage
	var kept any
	switch {
	case json.Unmarshal([]byte(text), &one) == nil && one != nil:
		drop(one)
		kept = one
	case json.Unmarshal([]byte(text), &many) == nil && many != nil:
		for _, o := range many {
			drop(o)
		}
		kept = many
	default:
		return text
	}
	out, err := json.Marshal(kept)
	if err != nil {
		return text
	}
	return string(out)
}
