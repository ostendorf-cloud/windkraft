// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TestTheCommandApprovesOnlyThePlanThatWasRead runs the command windkraft
// against the real server: with the request ID of the plan before a change it
// approves nothing, with the one after it the task goes on.
func TestTheCommandApprovesOnlyThePlanThatWasRead(t *testing.T) {
	w := newWorld(t, 2)
	w.useLegacyPublication()
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"no_questions","comment":"Nothing to ask."}`},
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"planned","comment":"Plan ready.","description":"## Plan","branch":"feat/some-change"}`},
		ok(result("implemented", "Built it.")), ok(result("approved", "Fine.")),
		ok(result("approved", "No findings.")), ok(openedResult),
	)
	task := w.newTask("Change my plan")
	read := w.waitAt(task.Id, "plan_approval", "waiting_for_person").PendingRequest.Id

	command := w.command()
	approve := func(request uuid.UUID) (string, error) {
		return command("tasks", "respond", strconv.Itoa(task.Number), "--approve", "--request", request.String())
	}

	if status, body := w.do("PATCH", "/tasks/"+task.Id.String(), map[string]any{"description": "## Another plan"}); status != 200 {
		t.Fatalf("PATCH = %d: %s", status, body)
	}
	if out, err := approve(read); err == nil || !strings.Contains(out, "nothing was sent") {
		t.Fatalf("approve with the old ID = %v: %s", err, out)
	}
	now := w.task(task.Id)
	if stepOf(now) != "plan_approval" || now.PendingRequest == nil || now.PendingRequest.Id == read {
		t.Fatalf("task = %+v, want it to wait with a new request", now)
	}
	if out, err := approve(now.PendingRequest.Id); err != nil {
		t.Fatalf("approve with the new ID: %v: %s", err, out)
	}
	w.waitState(task.Id, "done")
}

// TestTheCommandAnswersWithNoneOfTheOptions answers two multiple questions with
// none of their options, once with the flag and once with a note alone. The next
// agent reads both.
func TestTheCommandAnswersWithNoneOfTheOptions(t *testing.T) {
	w := newWorld(t, 2)
	options := `"options":[{"label":"CSV"},{"label":"JSON"}]`
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"questions","comment":"Two questions.","questions":[` +
			`{"id":"q1","title":"Formats","body":"Which?","kind":"multiple",` + options + `},` +
			`{"id":"q2","title":"Imports","body":"Which?","kind":"multiple",` + options + `}]}`},
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"planned","comment":"Plan ready.","description":"## Plan","branch":"feat/some-change"}`},
	)
	task := w.newTask("Ask about formats")
	w.waitAt(task.Id, "answers", "waiting_for_person")

	command := w.command()
	number := strconv.Itoa(task.Number)
	if out, err := command("tasks", "respond", number, "--select-none", "q1", "--answer", "q2=None of them"); err != nil {
		t.Fatalf("respond: %v: %s", err, out)
	}
	w.waitAt(task.Id, "plan_approval", "waiting_for_person")

	brief := w.brief(2)
	if n := strings.Count(brief, "Answer: none selected"); n != 2 || !strings.Contains(brief, "Note: None of them") {
		t.Errorf("brief names %d times none selected:\n%s", n, brief)
	}
}

// command builds windkraft and returns a function that runs it against the
// server of the world with a token of its person. An entry of env wins over the environment of the test.
func (w *world) command(env ...string) func(args ...string) (string, error) {
	w.t.Helper()
	t := w.t
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "windkraft")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../../cmd/windkraft").CombinedOutput(); err != nil { //nolint:gosec // A path of the test.
		t.Fatalf("build the command: %v\n%s", err, out)
	}
	home := t.TempDir()
	return func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), bin, args...) //nolint:gosec // The binary built above.
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home,
			"WINDKRAFT_SERVER=http://"+w.addr, "WINDKRAFT_TOKEN="+secret)
		cmd.Env = append(cmd.Env, env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}
