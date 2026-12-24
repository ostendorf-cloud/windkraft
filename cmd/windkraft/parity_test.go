// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v4"
)

// The parity test keeps the API and the command line tool in step: every
// operation of api/openapi.yaml has a command, a task that plans one, or a
// reason why it has none. A new operation fails the test until it is entered
// in one of the three lists below.

// commands maps an operation to the command that calls it. The command is a
// path in the cobra tree. A command may call more than one operation.
var commands = map[string]string{
	"listProjects":              "projects list",
	"listTaskOpinions":          "tasks opinions",
	"listUsageReviews":          "usage-reviews list",
	"getUsageReview":            "usage-reviews show",
	"requestUsageReview":        "usage-reviews run",
	"createUsageReviewTask":     "usage-reviews create-task",
	"requestTaskOpinions":       "tasks ask-models",
	"getProject":                "projects show",
	"createProject":             "projects create",
	"updateProject":             "projects update",
	"liftMergeHold":             "projects lift-merge-hold",
	"listPriorityGroups":        "priority-groups list",
	"listDecisions":             "decisions list",
	"getDecision":               "decisions show",
	"getProjectConcept":         "projects concept",
	"createPriorityGroup":       "priority-groups create",
	"updatePriorityGroup":       "priority-groups update",
	"deletePriorityGroup":       "priority-groups delete",
	"setProjectPriorityGroup":   "projects update",
	"listTasks":                 "tasks list",
	"createTask":                "tasks create",
	"listSimilarTasks":          "tasks similar",
	"getTask":                   "tasks show",
	"updateTask":                "tasks update",
	"respondToTask":             "tasks respond",
	"deferTask":                 "tasks park",
	"activateTask":              "tasks start",
	"passOnTask":                "tasks pass-on",
	"holdTask":                  "tasks hold",
	"endTaskHold":               "tasks end-hold",
	"setTaskLevel":              "tasks level",
	"retryTask":                 "tasks retry",
	"moveTask":                  "tasks move",
	"rebindTask":                "tasks rebind",
	"cancelTask":                "tasks cancel",
	"startTaskAnyway":           "tasks start-anyway",
	"reopenTask":                "tasks reopen",
	"listComments":              "tasks show",
	"createComment":             "tasks comment",
	"listInbox":                 "tasks list",
	"getOrchestrator":           "orchestrator show",
	"listOrchestratorLog":       "orchestrator log",
	"getScheduler":              "scheduler",
	"getUsage":                  "usage",
	"getUsageSeries":            "usage series",
	"getTaskUsage":              "tasks usage",
	"listBudgets":               "usage",
	"getInstance":               "status",
	"listRunBlockers":           "status",
	"listInboxDone":             "tasks done",
	"acknowledgeTask":           "tasks acknowledge",
	"acknowledgeAllInboxDone":   "tasks acknowledge",
	"postOrchestratorMessage":   "send",
	"listOrchestratorMessages":  "messages",
	"getOrchestratorMessage":    "send",
	"uploadOrchestratorFile":    "send",
	"getOrchestratorFile":       "messages file",
	"deleteOrchestratorFile":    "messages delete-file",
	"listOrchestratorTurns":     "orchestrator notes",
	"listOrchestratorRules":     "orchestrator rules",
	"takeOrchestratorTurn":      "orchestrator wait",
	"getOrchestratorBrief":      "orchestrator brief",
	"writeOrchestratorMessage":  "orchestrator message",
	"saveOrchestratorNotes":     "orchestrator save-notes",
	"setOrchestratorTime":       "orchestrator set-time",
	"dropOrchestratorTime":      "orchestrator drop-time",
	"closeOrchestratorQuestion": "orchestrator close-question",
	"createOrchestratorRule":    "orchestrator propose-rule",
	"updateOrchestratorRule":    "orchestrator propose-rule",
	"listSessions":              "runs list",
	"getSession":                "runs recording",
	"getRunRecording":           "runs recording",
	"stopRun":                   "runs stop",
	"getRunActivity":            "runs activity",
	"getRunEndings":             "runs endings",
	"getActivityToday":          "activity today",
	"getTaskActivity":           "activity tasks",
	"getResourceActivity":       "activity resources",
	"getLimitActivity":          "activity limits",
	"getActivityReading":        "activity reading",
	"getOrchestratorActivity":   "activity orchestrator",
	"getRunStatistics":          "runs statistics",
	"listStatisticsTasks":       "runs statistics",
	"getTaskRounds":             "tasks rounds",
	"listProviderAccounts":      "providers list",
	"createProviderAccount":     "providers add",
	"updateProviderAccount":     "providers edit",
	"deleteProviderAccount":     "providers remove",
	"attachProviderAccount":     "providers attach",
	"detachProviderAccount":     "providers detach",
	"rotateRunnerToken":         "runners rotate-token",
	"createRunner":              "runners create",
	"checkRunnerSignIn":         "runners check-sign-in",
	"getRunnerMetrics":          "runners metrics",
	"replaceRunner":             "runners set",
	"getRunner":                 "runners show",
	"deleteRunner":              "runners delete",
	"listRunners":               "runners list",
	"listHosts":                 "hosts list",
	"getHost":                   "hosts show",
	"createHost":                "hosts create",
	"createHostCommand":         "hosts command",
	"replaceHost":               "hosts update",
	"deleteHost":                "hosts delete",
	"startHostOperation":        "hosts operation",
	"getHostOperation":          "hosts operation show",
	"getRunnerLogin":            "runner-login show",
	"updateRunnerLogin":         "runner-login set",
	"deleteRunnerLogin":         "runner-login delete",
	"listWorkflows":             "workflows list",
	"getWorkflow":               "workflows show",
	"replaceWorkflow":           "workflows replace",
	"copyWorkflow":              "workflows copy",
	"compareWorkflow":           "workflows compare",
	"deleteWorkflow":            "workflows delete",
	"importWorkflow":            "workflows import",
	"exportWorkflow":            "workflows export",
	"getSettings":               "providers default",
	"replaceSettings":           "providers default",
	"setTargetRelease":          "tasks target",
	"listReleases":              "releases list",
	"listAllReleases":           "releases list",
	"getRelease":                "releases show",
	"publishRelease":            "releases publish",
	"checkRelease":              "releases check",
	"listSources":               "sources list",
	"getSource":                 "sources show",
	"createSource":              "sources add",
	"updateSource":              "sources update",
	"deleteSource":              "sources delete",
	"listIncomingItems":         "incoming list",
}

// planned maps an operation to the command a task will add and the task. The
// pull request that adds the command moves the entry to commands. The test
// fails when a planned command already exists.
var planned = map[string]struct{ command, task string }{}

// exceptions maps an operation without a command to the reason, or to the
// task that covers it. The same reasons are in the docs, in the section
// "Only in the web app".
var exceptions = map[string]string{
	"acceptIncomingItem":          "session only: only a person in the web app starts an incoming item",
	"ignoreIncomingItem":          "session only: only a person in the web app ignores an incoming item",
	"closeCaughtSecret":           "session only: secrets stay with a person (decision 0009)",
	"receiveGitHubHook":           "GitHub calls it and signs the delivery",
	"receiveLinearHook":           "Linear calls it and signs the delivery",
	"getHostInstallScript":        "the command of a host downloads it on the machine to add",
	"enrollHost":                  "the script of the command calls it on the machine to add",
	"startGithubLogin":            "session only: sign-in is a browser flow",
	"finishGithubLogin":           "session only: sign-in is a browser flow",
	"logout":                      "session only: ends a browser session",
	"getMe":                       "no routine step needs it: a token has the rights of its owner and `windkraft status` shows the work",
	"listAPITokens":               "session only: a token may not mint or list tokens",
	"createAPIToken":              "session only: a token may not mint tokens",
	"deleteAPIToken":              "session only: a token may not mint or revoke tokens",
	"getMyNotifications":          "session only: a token may not change how its owner is reached",
	"putMyNotifications":          "session only: a token may not change how its owner is reached",
	"getMyWebhook":                "session only: a token may not change how its owner is reached",
	"putMyWebhook":                "session only: a token may not change how its owner is reached",
	"deleteMyWebhook":             "session only: a token may not change how its owner is reached",
	"rotateMyWebhookSecret":       "session only: a token may not change how its owner is reached",
	"updateOrchestrator":          "session only: a person decides what the orchestrator may do",
	"createOrchestratorToken":     "session only: a token may not mint tokens",
	"deleteOrchestratorToken":     "session only: a token may not revoke tokens",
	"acceptOrchestratorProposal":  "session only: no model accepts its own proposal",
	"declineOrchestratorProposal": "session only: a person decides on a proposal",
	"takeBackOrchestratorAction":  "session only: a person takes an action back",
	"watchRunTerminal":            "a websocket for the browser that needs the cookie and the origin; `runs recording --follow` replaces it",
	"getPushConfig":               "browser push: the browser registers itself",
	"createPushSubscription":      "browser push: the browser registers itself",
	"deletePushSubscription":      "browser push: the browser registers itself",
	"watchEvents":                 "the event stream of the browser; the command line polls",
	"connectRunner":               "the runner protocol, used by windkraft-runner",
	"getRunnerRunFile":            "the runner protocol: windkraft-runner downloads the files of a turn",
	"getRunnerSignIn":             "reads a vendor link and a one-time code of a browser sign-in; the web app does it",
	"startRunnerSignIn":           "shows a vendor link and a one-time code for a browser; the web app does it",
	"cancelRunnerSignIn":          "shows a vendor link and a one-time code for a browser; the web app does it",
	"getProjectBoard":             "display only; `tasks list --project` lists the same tasks",
	"replaceBudgets":              "replaces the whole list of budgets, which bounds what accounts may spend; done in the web app, `usage` reads them",
	"updateScheduler":             "switches whether new runs and checks start; done in the web app, `scheduler` reads the state",
	"createWorkflow":              "`workflows import` does the same from YAML",
	"getWorkflowRevision":         "display only: the web app shows the steps of a task with it",
	"answerOrchestratorQuestion":  "session only: a person answers a question or a card",
	"retryOrchestratorTurn":       "session only: a person lets a failed turn start again",
	"deleteOrchestratorRule":      "session only: a person writes the rules",
}

// operations reads the operation IDs of the API description.
func operations(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("read the API description: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse the API description: %v", err)
	}
	var ids []string
	for path, item := range doc.Paths {
		for method, node := range item {
			switch method {
			case "get", "put", "post", "delete", "patch":
			default:
				continue
			}
			var op struct {
				ID string `yaml:"operationId"`
			}
			if err := node.Decode(&op); err != nil || op.ID == "" {
				t.Errorf("%s %s has no operationId: %v", method, path, err)
				continue
			}
			ids = append(ids, op.ID)
		}
	}
	slices.Sort(ids)
	return ids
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
	ids := operations(t)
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
		if _, ok := exceptions[id]; ok {
			where = append(where, "exceptions")
		}
		switch len(where) {
		case 0:
			t.Errorf("the operation %s has no command, no task that plans one and no reason: add it to commands, planned or exceptions in parity_test.go", id)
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
	for id, reason := range exceptions {
		if !have[id] {
			t.Errorf("exceptions names %s, which is no operation of the API description", id)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("the exception %s has no reason", id)
		}
	}
}

func TestCommandsOfTheTableExist(t *testing.T) {
	t.Parallel()
	root := (&app{}).command()
	for id, command := range commands {
		if !hasCommand(root, command) {
			t.Errorf("%s: the command %q is not in the command tree", id, command)
		}
	}
	for id, p := range planned {
		if hasCommand(root, p.command) {
			t.Errorf("%s: the command %q exists now, so move %s from planned to commands", id, p.command, id)
		}
		if !strings.HasPrefix(p.task, "#") {
			t.Errorf("%s: the task %q is no task number", id, p.task)
		}
	}
}
