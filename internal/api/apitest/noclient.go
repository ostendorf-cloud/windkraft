// SPDX-License-Identifier: Elastic-2.0

package apitest

// NoClient maps an operation that has neither a command of the command line
// tool nor an MCP tool to the reason. Both parity tests read it, so a reason is
// written once. The same reasons are in the docs, in the section "Only in the
// web app".
var NoClient = map[string]string{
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
	"importOrchestratorRules":     "session only: a person writes the rules",
}
