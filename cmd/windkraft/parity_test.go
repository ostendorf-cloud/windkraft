// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/api/apitest"
	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
)

// The parity test keeps the API and the command line tool in step: every
// operation of api/openapi.yaml has a command, a task that plans one, or a
// reason why it has none. A new operation fails the test until it is entered
// in commands, planned or apitest.NoClient, and an entry of commands fails when
// its line does not call the operation.

// commands maps an operation to a command line that calls it, without the name
// of the program. {dir} is the temporary folder of the test. A command may call
// more than one operation.
var commands = map[string]string{
	"listProjects":              "projects list",
	"listTaskOpinions":          "tasks opinions " + apitest.ID,
	"listUsageReviews":          "usage-reviews list",
	"getUsageReview":            "usage-reviews show " + apitest.ID,
	"requestUsageReview":        "usage-reviews run",
	"createUsageReviewTask":     "usage-reviews create-task " + apitest.ID + " 1 --project " + apitest.ID,
	"requestTaskOpinions":       "tasks ask-models " + apitest.ID,
	"getProject":                "projects show " + apitest.ID,
	"createProject":             "projects create x --repository-url git@github.com:example/x.git --workflow x",
	"updateProject":             "projects update " + apitest.ID + " --name x",
	"liftMergeHold":             "projects lift-merge-hold " + apitest.ID,
	"listPriorityGroups":        "priority-groups list",
	"listDecisions":             "decisions list",
	"getDecision":               "decisions show " + apitest.ID,
	"getProjectConcept":         "projects concept " + apitest.ID,
	"createPriorityGroup":       "priority-groups create x",
	"updatePriorityGroup":       "priority-groups update " + apitest.ID + " --name x",
	"deletePriorityGroup":       "priority-groups delete " + apitest.ID,
	"setProjectPriorityGroup":   "projects update " + apitest.ID + " --no-priority-group",
	"listTasks":                 "tasks list",
	"createTask":                "tasks create --project " + apitest.ID + " --title x",
	"listSimilarTasks":          "tasks similar x",
	"getTask":                   "tasks show " + apitest.ID,
	"updateTask":                "tasks update " + apitest.ID + " --title x",
	"respondToTask":             "tasks respond " + apitest.ID + " --outcome x",
	"deferTask":                 "tasks park " + apitest.ID,
	"activateTask":              "tasks start " + apitest.ID,
	"passOnTask":                "tasks pass-on " + apitest.ID + " --reason x",
	"holdTask":                  "tasks hold " + apitest.ID + " --reason x",
	"endTaskHold":               "tasks end-hold " + apitest.ID,
	"setTaskLevel":              "tasks level " + apitest.ID + " urgent --log-reason x",
	"retryTask":                 "tasks retry " + apitest.ID,
	"moveTask":                  "tasks move " + apitest.ID + " --step x",
	"rebindTask":                "tasks rebind " + apitest.ID,
	"cancelTask":                "tasks cancel " + apitest.ID,
	"startTaskAnyway":           "tasks start-anyway " + apitest.ID,
	"reopenTask":                "tasks reopen " + apitest.ID,
	"listComments":              "tasks show " + apitest.ID + " --comments",
	"createComment":             "tasks comment " + apitest.ID + " --body x",
	"listInbox":                 "tasks list --attention all",
	"getOrchestrator":           "orchestrator show",
	"listOrchestratorLog":       "orchestrator log",
	"getScheduler":              "scheduler",
	"getUsage":                  "usage",
	"getUsageSeries":            "usage series",
	"getUsageSummary":           "usage",
	"getTaskUsage":              "tasks usage " + apitest.ID,
	"listBudgets":               "usage",
	"getInstance":               "status",
	"listRunBlockers":           "status",
	"listInboxDone":             "tasks done",
	"acknowledgeTask":           "tasks acknowledge " + apitest.ID,
	"acknowledgeAllInboxDone":   "tasks acknowledge --all",
	"postOrchestratorMessage":   "send x",
	"listOrchestratorMessages":  "messages",
	"getOrchestratorMessage":    "send x --wait",
	"listOrchestratorTurns":     "orchestrator notes",
	"listOrchestratorRules":     "orchestrator rules",
	"takeOrchestratorTurn":      "orchestrator wait",
	"getOrchestratorBrief":      "orchestrator brief",
	"writeOrchestratorMessage":  "orchestrator message --turn " + apitest.ID + " --file {dir}/message.json",
	"saveOrchestratorNotes":     "orchestrator save-notes --turn " + apitest.ID + " --file {dir}/notes.json",
	"setOrchestratorTime":       "orchestrator set-time --turn " + apitest.ID + " --at 2h --note x",
	"dropOrchestratorTime":      "orchestrator drop-time " + apitest.ID + " --turn " + apitest.ID,
	"closeOrchestratorQuestion": "orchestrator close-question " + apitest.ID + " --turn " + apitest.ID + " --reason x",
	"createOrchestratorRule":    "orchestrator propose-rule x --log-reason x",
	"updateOrchestratorRule":    "orchestrator propose-rule x --rule " + apitest.ID + " --log-reason x",
	"listSessions":              "runs list",
	"getSession":                "runs recording --follow " + apitest.ID,
	"getRunRecording":           "runs recording " + apitest.ID,
	"stopRun":                   "runs stop " + apitest.ID,
	"getRunActivity":            "runs activity",
	"getRunEndings":             "runs endings",
	"getActivityToday":          "activity today",
	"getTaskActivity":           "activity tasks",
	"getResourceActivity":       "activity resources",
	"getLimitActivity":          "activity limits",
	"getActivityReading":        "activity reading",
	"getOrchestratorActivity":   "activity orchestrator",
	"getRunStatistics":          "runs statistics",
	"listStatisticsTasks":       "runs statistics --tasks returned",
	"getTaskRounds":             "tasks rounds " + apitest.ID,
	"listProviderAccounts":      "providers list",
	"createProviderAccount":     "providers add x --provider claude",
	"updateProviderAccount":     "providers edit x --reserve 10",
	"deleteProviderAccount":     "providers remove x",
	"attachProviderAccount":     "providers attach x " + apitest.ID,
	"detachProviderAccount":     "providers detach x " + apitest.ID,
	"rotateRunnerToken":         "runners rotate-token " + apitest.ID + " --runner-token-file {dir}/token",
	"createRunner":              "runners create --name x --runner-token-file {dir}/token",
	"checkRunnerSignIn":         "runners check-sign-in " + apitest.ID + " --wait 0s",
	"getRunnerMetrics":          "runners metrics " + apitest.ID,
	"replaceRunner":             "runners set " + apitest.ID + " --priority 1",
	"getRunner":                 "runners show " + apitest.ID,
	"deleteRunner":              "runners delete " + apitest.ID,
	"listRunners":               "runners list",
	"getRentalOffer":            "rentals start --name burst-1 --location fsn1 --hours 1 --slots claude=1 --yes",
	"listRentals":               "rentals status",
	"createRental":              "rentals start --name burst-1 --location fsn1 --hours 1 --slots claude=1 --yes",
	"getRental":                 "rentals status " + apitest.ID,
	"confirmRentalProject":      "rentals start --name burst-1 --location fsn1 --hours 1 --slots claude=1 --yes",
	"stopRental":                "rentals stop " + apitest.ID + " --no-wait",
	"listHosts":                 "hosts list",
	"getHost":                   "hosts show " + apitest.ID,
	"createHost":                "hosts create --name x",
	"createHostCommand":         "hosts command " + apitest.ID,
	"replaceHost":               "hosts update " + apitest.ID + " --name x",
	"deleteHost":                "hosts delete " + apitest.ID,
	"startHostOperation":        "hosts operation " + apitest.ID + " check",
	"getHostOperation":          "hosts operation show " + apitest.ID + " " + apitest.ID,
	"getRunnerLogin":            "runner-login show",
	"updateRunnerLogin":         "runner-login set --git-name x",
	"deleteRunnerLogin":         "runner-login delete",
	"listWorkflows":             "workflows list",
	"getWorkflow":               "workflows show " + apitest.ID,
	"replaceWorkflow":           "workflows replace " + apitest.ID + " --file {dir}/workflow.yaml",
	"copyWorkflow":              "workflows copy " + apitest.ID,
	"compareWorkflow":           "workflows compare " + apitest.ID,
	"deleteWorkflow":            "workflows delete " + apitest.ID,
	"importWorkflow":            "workflows import --file {dir}/workflow.yaml",
	"exportWorkflow":            "workflows export " + apitest.ID,
	"getSettings":               "providers default",
	"replaceSettings":           "providers default --clear",
	"setTargetRelease":          "tasks target " + apitest.ID + " --release next",
	"listReleases":              "releases list --project " + apitest.ID,
	"listAllReleases":           "releases list",
	"getRelease":                "releases show next --project " + apitest.ID,
	"publishRelease":            "releases publish 1.0.0 --project " + apitest.ID,
	"checkRelease":              "releases check 1.0.0 --project " + apitest.ID,
	"listSources":               "sources list",
	"getExternalUsage":          "usage external",
	"reportExternalUsage":       "usage external enable",
	"getSource":                 "sources show " + apitest.ID,
	"createSource":              "sources add --kind github --project " + apitest.ID + " --name x --repository example/x",
	"updateSource":              "sources update " + apitest.ID + " --name x",
	"deleteSource":              "sources delete " + apitest.ID,
	"listIncomingItems":         "incoming list",
}

// planned maps an operation to the command a task will add and the task. The
// pull request that adds the command moves the entry to commands. The test
// fails when a planned command already exists.
var planned = map[string]struct{ command, task string }{}

// states are the answers a line needs other than the smallest one of the
// schema, by the operation the line is for.
var states = map[string]map[string]func(any) any{
	// --follow reads the session only while its run is live, and ends with it.
	"getSession": {
		"listSessions": func(v any) any { return setRun(v.(map[string]any)["items"].([]any)[0], "running", v) },
		"getSession":   func(v any) any { return setRun(v, "succeeded", v) },
	},
	// --wait asks for the turn of the message until the turn ended.
	"getOrchestratorMessage": {
		"postOrchestratorMessage": setTurn,
		"getOrchestratorMessage":  setTurn,
		"listOrchestratorTurns": func(v any) any {
			v.(map[string]any)["items"].([]any)[0].(map[string]any)["state"] = "done"
			return v
		},
	},
	"compareWorkflow": {"getWorkflow": copied},
	// wait asks until a turn is due.
	"takeOrchestratorTurn": {"takeOrchestratorTurn": func(v any) any {
		v.(map[string]any)["turn"] = map[string]any{"id": apitest.ID, "delivered_at": "2026-12-20T10:00:00Z", "events": []any{}, "brief": "x"}
		return v
	}},
	// The request of the task has the outcome that the line answers with.
	"respondToTask": {"getTask": func(v any) any {
		v.(map[string]any)["pending_request"] = map[string]any{"id": apitest.ID, "kind": "approval", "outcomes": []string{"x"}}
		return v
	}},
}

// copied is a workflow that names the built-in one it came from, which compare
// needs.
func copied(v any) any {
	v.(map[string]any)["origin"] = map[string]any{"name": "x", "revision": 1, "workflow_id": apitest.ID}
	return v
}

// setRun sets the state of the run of a session and returns the whole answer.
func setRun(session any, state string, answer any) any {
	run := session.(map[string]any)["runs"].([]any)[0].(map[string]any)
	run["id"], run["state"] = apitest.ID, state
	return answer
}

func setTurn(v any) any {
	v.(map[string]any)["turn_id"] = apitest.ID
	return v
}

// inputs are what a line reads from its standard input, by operation.
var inputs = map[string]string{"reportExternalUsage": "wku_" + strings.Repeat("a", 43)}

// files are what the lines of commands read from {dir}.
var files = map[string]string{
	"workflow.yaml": "name: x\nsteps:\n  - key: approve\n    name: Approve\n    type: human\n    human:\n      kind: approval\n",
	"message.json":  `{"body":"x"}`,
	"notes.json":    `{"text":"x","open":[],"closed":[]}`,
}

func TestCommandsCallTheirOperation(t *testing.T) {
	t.Parallel()
	for operation, line := range commands {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			fake := apitest.New(t)
			for id, edit := range states[operation] {
				fake.Edit[id] = edit
			}
			dir := t.TempDir()
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			args := strings.Fields(line)
			for i := range args {
				args[i] = strings.ReplaceAll(args[i], "{dir}", dir)
			}
			env := map[string]string{"WINDKRAFT_SERVER": fake.URL, "WINDKRAFT_TOKEN": secret, "XDG_CONFIG_HOME": dir, "CLAUDE_CONFIG_DIR": dir, "AppData": dir}
			lookup := func(k string) (string, bool) {
				v, ok := env[k]
				return v, ok
			}
			if strings.HasPrefix(line, "rentals start") {
				maps.Copy(env, renterEnv(t, hetznertest.NewComputer(t, hetznertest.New(t))))
			}
			// A line that waits for something the fake never answers ends here.
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			var out, errOut bytes.Buffer
			execute(ctx, args, strings.NewReader(inputs[operation]), &out, &errOut, lookup)
			if called := fake.Take(); !called[operation] {
				t.Errorf("`windkraft %s` does not call %s: it calls %v, standard error: %q",
					line, operation, slices.Sorted(maps.Keys(called)), errOut.String())
			}
		})
	}
}

// hasCommand tells whether the cobra tree has the command path.
func hasCommand(root *cobra.Command, path string) bool {
	cmd := root
	for _, name := range strings.Fields(path) {
		var next *cobra.Command
		for _, c := range cmd.Commands() {
			if c.Name() == name {
				next = c
			}
		}
		if next == nil {
			return false
		}
		cmd = next
	}
	return cmd != root
}

func TestEveryOperationHasACommandOrAReason(t *testing.T) {
	t.Parallel()
	ids := apitest.Operations(t)
	have := map[string]bool{}
	for _, id := range ids {
		if have[id] {
			t.Errorf("the operation %s appears twice in the API description", id)
		}
		have[id] = true
		var where []string
		if _, ok := commands[id]; ok {
			where = append(where, "commands")
		}
		if _, ok := planned[id]; ok {
			where = append(where, "planned")
		}
		if _, ok := apitest.NoClient[id]; ok {
			where = append(where, "apitest.NoClient")
		}
		switch len(where) {
		case 0:
			t.Errorf("the operation %s has no command, no task that plans one and no reason: add it to commands or planned in parity_test.go or to apitest.NoClient", id)
		case 1:
		default:
			t.Errorf("the operation %s is in %s: it belongs in one list", id, strings.Join(where, " and "))
		}
	}
	for id := range commands {
		if !have[id] {
			t.Errorf("commands names %s, which is no operation of the API description", id)
		}
	}
	for id := range planned {
		if !have[id] {
			t.Errorf("planned names %s, which is no operation of the API description", id)
		}
	}
	for id, reason := range apitest.NoClient {
		if !have[id] {
			t.Errorf("apitest.NoClient names %s, which is no operation of the API description", id)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("the exception %s has no reason", id)
		}
	}
}

func TestPlannedCommandsAreMissing(t *testing.T) {
	t.Parallel()
	root := (&app{}).command()
	for id, p := range planned {
		if hasCommand(root, p.command) {
			t.Errorf("%s: the command %q exists now, so move %s from planned to commands", id, p.command, id)
		}
		if !strings.HasPrefix(p.task, "#") {
			t.Errorf("%s: the task %q is no task number", id, p.task)
		}
	}
}
