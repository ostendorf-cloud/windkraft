// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ostendorf-cloud/windkraft/internal/api/apitest"
)

// The parity test keeps the API and the MCP tools in step: every operation of
// api/openapi.yaml has a tool, a reason why the command line tool has a command
// for it but no tool does, or a reason why neither has one. A new operation
// fails the test until it is entered in tools, noTool or apitest.NoClient, and
// an entry of tools fails when its call does not reach the operation.

// toolCall is a tool with its arguments.
type toolCall struct {
	name string
	args map[string]any
}

// args are the arguments of a call, as pairs of name and value.
type args = map[string]any

// tools maps an operation to a tool call that reaches it. A call may reach more
// than one operation.
var tools = map[string]toolCall{
	"listProjects":              {"projects_list", nil},
	"getProject":                {"project_show", args{"ref": apitest.ID}},
	"listPriorityGroups":        {"priority_groups_list", nil},
	"createPriorityGroup":       {"priority_group_create", args{"name": "x"}},
	"updatePriorityGroup":       {"priority_group_update", args{"ref": apitest.ID, "name": "x"}},
	"deletePriorityGroup":       {"priority_group_delete", args{"ref": apitest.ID}},
	"setProjectPriorityGroup":   {"project_set_priority_group", args{"ref": apitest.ID}},
	"updateProject":             {"project_set_workflow", args{"ref": apitest.ID, "workflow": apitest.ID}},
	"listDecisions":             {"decisions_list", nil},
	"getDecision":               {"decision_show", args{"id": apitest.ID}},
	"getProjectConcept":         {"project_concept", args{"project": apitest.ID}},
	"listTasks":                 {"tasks_list", nil},
	"createTask":                {"task_create", args{"project": apitest.ID, "title": "x"}},
	"listSimilarTasks":          {"tasks_similar", args{"title": "x"}},
	"getTask":                   {"task_show", args{"ref": apitest.ID}},
	"updateTask":                {"task_update", args{"ref": apitest.ID, "title": "x"}},
	"respondToTask":             {"task_respond", args{"ref": apitest.ID, "outcome": "x"}},
	"deferTask":                 {"task_park", args{"ref": apitest.ID}},
	"activateTask":              {"task_start", args{"ref": apitest.ID}},
	"passOnTask":                {"task_pass_on", args{"ref": apitest.ID, "reason": "x"}},
	"holdTask":                  {"task_hold", args{"ref": apitest.ID, "reason": "x"}},
	"endTaskHold":               {"task_end_hold", args{"ref": apitest.ID}},
	"setTaskLevel":              {"task_level", args{"ref": apitest.ID, "level": "urgent", "log_reason": "x"}},
	"retryTask":                 {"task_retry", args{"ref": apitest.ID}},
	"moveTask":                  {"task_move", args{"ref": apitest.ID, "step": "x"}},
	"rebindTask":                {"task_rebind", args{"ref": apitest.ID}},
	"cancelTask":                {"task_cancel", args{"ref": apitest.ID}},
	"startTaskAnyway":           {"task_start_anyway", args{"ref": apitest.ID}},
	"reopenTask":                {"task_reopen", args{"ref": apitest.ID}},
	"listComments":              {"task_show", args{"ref": apitest.ID, "comments": true}},
	"createComment":             {"task_comment", args{"ref": apitest.ID, "body": "x"}},
	"listTaskOpinions":          {"task_opinions", args{"ref": apitest.ID}},
	"requestTaskOpinions":       {"task_ask_models", args{"ref": apitest.ID}},
	"getTaskRounds":             {"task_rounds", args{"ref": apitest.ID}},
	"getTaskUsage":              {"task_usage", args{"ref": apitest.ID}},
	"listInbox":                 {"status", nil},
	"listInboxDone":             {"tasks_done", nil},
	"getInstance":               {"status", nil},
	"listRunBlockers":           {"status", nil},
	"getScheduler":              {"scheduler", nil},
	"getUsage":                  {"usage", nil},
	"getUsageSeries":            {"usage_series", nil},
	"getUsageSummary":           {"usage", nil},
	"getExternalUsage":          {"usage_external", nil},
	"listBudgets":               {"budgets", nil},
	"listUsageReviews":          {"usage_reviews_list", nil},
	"getUsageReview":            {"usage_review_show", args{"id": apitest.ID}},
	"requestUsageReview":        {"usage_review_run", nil},
	"createUsageReviewTask":     {"usage_review_create_task", args{"id": apitest.ID, "finding": 1, "project": apitest.ID}},
	"postOrchestratorMessage":   {"send_message", args{"text": "x"}},
	"listOrchestratorMessages":  {"list_messages", nil},
	"getOrchestrator":           {"orchestrator_show", nil},
	"listOrchestratorLog":       {"orchestrator_log", nil},
	"listOrchestratorTurns":     {"orchestrator_notes", nil},
	"listOrchestratorRules":     {"orchestrator_rules", nil},
	"getOrchestratorBrief":      {"orchestrator_brief", nil},
	"writeOrchestratorMessage":  {"orchestrator_message", args{"turn": apitest.ID, "body": "x"}},
	"saveOrchestratorNotes":     {"orchestrator_save_notes", args{"turn": apitest.ID, "text": "x", "open": []any{}, "closed": []any{}}},
	"setOrchestratorTime":       {"orchestrator_set_time", args{"turn": apitest.ID, "at": "2h", "note": "x"}},
	"dropOrchestratorTime":      {"orchestrator_drop_time", args{"turn": apitest.ID, "time": apitest.ID}},
	"closeOrchestratorQuestion": {"orchestrator_close_question", args{"turn": apitest.ID, "question": apitest.ID, "reason": "x"}},
	"createOrchestratorRule":    {"orchestrator_propose_rule", args{"text": "x", "log_reason": "x"}},
	"updateOrchestratorRule":    {"orchestrator_propose_rule", args{"text": "x", "rule": apitest.ID, "log_reason": "x"}},
	"listSessions":              {"runs_list", nil},
	"getRunRecording":           {"run_recording", args{"run": apitest.ID}},
	"stopRun":                   {"run_stop", args{"run": apitest.ID}},
	"getRunActivity":            {"runs_activity", nil},
	"getRunEndings":             {"runs_endings", nil},
	"getRunStatistics":          {"runs_statistics", nil},
	"listStatisticsTasks":       {"runs_statistics_tasks", args{"metric": "returned"}},
	"getActivityToday":          {"activity_today", nil},
	"getTaskActivity":           {"activity_tasks", nil},
	"getResourceActivity":       {"activity_resources", nil},
	"getLimitActivity":          {"activity_limits", nil},
	"getActivityReading":        {"activity_reading", nil},
	"getOrchestratorActivity":   {"activity_orchestrator", nil},
	"listProviderAccounts":      {"list_provider_accounts", nil},
	"createProviderAccount":     {"add_provider_account", args{"name": "x", "provider": "claude"}},
	"updateProviderAccount":     {"update_provider_account", args{"name": "x", "reserve": 10}},
	"deleteProviderAccount":     {"remove_provider_account", args{"name": "x"}},
	"attachProviderAccount":     {"attach_provider_account", args{"name": "x", "runner": apitest.ID}},
	"detachProviderAccount":     {"detach_provider_account", args{"name": "x", "runner": apitest.ID}},
	"listRunners":               {"runners_list", nil},
	"getRunner":                 {"runner_show", args{"ref": apitest.ID}},
	"replaceRunner":             {"runner_set", args{"ref": apitest.ID, "priority": 1}},
	"deleteRunner":              {"runner_delete", args{"ref": apitest.ID}},
	"checkRunnerSignIn":         {"runner_check_sign_in", args{"ref": apitest.ID}},
	"getRunnerMetrics":          {"runner_metrics", args{"ref": apitest.ID}},
	"listHosts":                 {"hosts_list", nil},
	"getHost":                   {"host_show", args{"ref": apitest.ID}},
	"getHostOperation":          {"host_operation_show", args{"host": apitest.ID, "operation": apitest.ID}},
	"listRentals":               {"rentals_list", nil},
	"getRental":                 {"rental_show", args{"ref": apitest.ID}},
	"getRunnerLogin":            {"runner_login_show", nil},
	"listWorkflows":             {"workflows_list", nil},
	"getWorkflow":               {"workflow_show", args{"ref": apitest.ID}},
	"replaceWorkflow": {"workflow_replace", args{"workflow": apitest.ID, "name": "x", "version": 1, "steps": []any{
		args{"key": "approve", "name": "Approve", "type": "human", "human": args{"kind": "approval"}},
	}}},
	"copyWorkflow":      {"workflow_copy", args{"workflow": apitest.ID}},
	"compareWorkflow":   {"workflow_compare", args{"ref": apitest.ID}},
	"deleteWorkflow":    {"workflow_delete", args{"ref": apitest.ID}},
	"getSettings":       {"default_run_show", nil},
	"replaceSettings":   {"default_run_set", args{"provider": "claude"}},
	"setTargetRelease":  {"task_set_target_release", args{"refs": []string{apitest.ID}, "release": "next"}},
	"listReleases":      {"releases_list", args{"project": apitest.ID}},
	"listAllReleases":   {"releases_list", nil},
	"getRelease":        {"release_show", args{"project": apitest.ID, "release": "next"}},
	"publishRelease":    {"release_publish", args{"project": apitest.ID, "version": "1.0.0"}},
	"checkRelease":      {"release_check", args{"project": apitest.ID, "version": "1.0.0"}},
	"listSources":       {"sources_list", nil},
	"listIncomingItems": {"incoming_list", nil},
}

// The reasons that several operations share.
const (
	tokenToFile    = "the token goes to a file on the machine of the person: `runners create`, `runners rotate-token`"
	noHostWrite    = "no tool writes to a host: `windkraft hosts` does"
	loginReadOnly  = "the login is read only in the tools: `windkraft runner-login` changes it"
	noProjectWrite = "no tool: `windkraft projects` does it; `project_set_workflow` and `project_set_priority_group` set only the workflow and the group"
	noSeen         = "no tool marks a finished task as seen: `tasks acknowledge` does"
	yamlFiles      = "YAML files: `workflows import` and `workflows export`; `workflow_show` and `workflow_replace` read and save the steps"
	noSourceWrite  = "no tool: `windkraft sources` does it; `sources_list` shows every source with its rule"
)

// noTool maps an operation that has a command but no tool to the reason.
var noTool = map[string]string{
	"createRunner":            tokenToFile,
	"reportExternalUsage":     "no tool reports usage: the hooks that `usage external enable` adds do it",
	"rotateRunnerToken":       tokenToFile,
	"createHost":              noHostWrite,
	"createHostCommand":       noHostWrite,
	"replaceHost":             noHostWrite,
	"deleteHost":              noHostWrite,
	"startHostOperation":      noHostWrite,
	"getRentalOffer":          "the price belongs to the purchase: `windkraft rentals start` shows it and asks",
	"createRental":            noHostWrite,
	"confirmRentalProject":    noHostWrite,
	"stopRental":              noHostWrite,
	"updateRunnerLogin":       loginReadOnly,
	"deleteRunnerLogin":       loginReadOnly,
	"createProject":           noProjectWrite,
	"liftMergeHold":           noProjectWrite,
	"acknowledgeTask":         noSeen,
	"acknowledgeAllInboxDone": noSeen,
	"importWorkflow":          yamlFiles,
	"exportWorkflow":          yamlFiles,
	"getSource":               noSourceWrite,
	"createSource":            noSourceWrite,
	"updateSource":            noSourceWrite,
	"deleteSource":            noSourceWrite,
	"getSession":              "`run_show` finds the run through the list of sessions",
	"getOrchestratorMessage":  "`list_messages` shows what came of each message",
	"takeOrchestratorTurn":    "no tool waits for a turn: `orchestrator wait` does",
}

// states are the answers a call needs other than the smallest one of the
// schema, by the operation the call is for.
var states = map[string]map[string]func(any) any{
	// The request of the task has the outcome that the call answers with.
	"respondToTask": {"getTask": func(v any) any {
		v.(map[string]any)["pending_request"] = args{"id": apitest.ID, "kind": "approval", "outcomes": []string{"x"}}
		return v
	}},
	// compare needs a workflow that names the built-in one it came from.
	"compareWorkflow": {"getWorkflow": func(v any) any {
		v.(map[string]any)["origin"] = args{"name": "x", "revision": 1, "workflow_id": apitest.ID}
		return v
	}},
}

func TestToolsCallTheirOperation(t *testing.T) {
	t.Parallel()
	for operation, call := range tools {
		t.Run(operation, func(t *testing.T) {
			t.Parallel()
			fake := apitest.New(t)
			for id, edit := range states[operation] {
				fake.Edit[id] = edit
			}
			cs := connectTo(t, fake.URL)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			arguments := call.args
			if arguments == nil {
				arguments = args{}
			}
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: call.name, Arguments: arguments})
			if err != nil {
				t.Fatalf("%s: %v", call.name, err)
			}
			if called := fake.Take(); !called[operation] {
				t.Errorf("the tool %s with %v does not call %s: it calls %v, result: %s",
					call.name, call.args, operation, slices.Sorted(maps.Keys(called)), text(res))
			}
		})
	}
}

func TestEveryOperationHasAToolOrAReason(t *testing.T) {
	t.Parallel()
	have := map[string]bool{}
	for _, id := range apitest.Operations(t) {
		have[id] = true
		var where []string
		if _, ok := tools[id]; ok {
			where = append(where, "tools")
		}
		if _, ok := noTool[id]; ok {
			where = append(where, "noTool")
		}
		if _, ok := apitest.NoClient[id]; ok {
			where = append(where, "apitest.NoClient")
		}
		switch len(where) {
		case 0:
			t.Errorf("the operation %s has no tool and no reason: add it to tools or noTool in parity_test.go or to apitest.NoClient", id)
		case 1:
		default:
			t.Errorf("the operation %s is in %s: it belongs in one list", id, strings.Join(where, " and "))
		}
	}
	for id := range tools {
		if !have[id] {
			t.Errorf("tools names %s, which is no operation of the API description", id)
		}
	}
	for id, reason := range noTool {
		if !have[id] {
			t.Errorf("noTool names %s, which is no operation of the API description", id)
		}
		if strings.TrimSpace(reason) == "" {
			t.Errorf("noTool gives %s no reason", id)
		}
	}
}
