// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// breakGit sends git to a host that wants a sign-in for one repository, and returns the repair.
func breakGit(t *testing.T, address string) (repair func()) {
	t.Helper()
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(host.Close)
	config := os.Getenv("GIT_CONFIG_GLOBAL")
	original, err := os.ReadFile(config) //nolint:gosec // the configuration of the test
	if err != nil {
		t.Fatal(err)
	}
	write := func(content string) {
		// A rename, so git never reads half a file.
		if err := workspace.WriteFileAtomic(config, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	// git takes the longest prefix, so this rule wins over the one of the local remote.
	write(string(original) + "\n[url \"" + host.URL + "/\"]\n\tinsteadOf = " + address + "\n")
	return func() { write(string(original)) }
}

func TestATaskWaitsWhileTheRunnerCannotSignInToGitAndRunsAfterTheRepair(t *testing.T) {
	w := newWorld(t, 1)
	repair := breakGit(t, repoURL)
	w.script(
		agentEntry{Mode: "ok_no_commit", Result: `{"outcome":"no_questions","comment":"Nothing to ask."}`},
		agentEntry{Mode: "ok_no_commit", Result: namedPlanResult},
	)

	task := w.newTask("Add cursor pagination")
	var got gen.Task
	w.eventually("the task names the runner that is not ready", func() bool {
		got = w.task(task.Id)
		return statusOf(got) == "waiting" && len(got.RunnersNotReady) == 1
	})
	if r := got.RunnersNotReady[0]; r.Name != "local" || r.Cause != "login" || r.Reason == "" {
		t.Errorf("runners_not_ready = %+v", r)
	}
	if w.starts() != 0 || got.AttentionReason != nil {
		t.Errorf("the agent started %d times, attention %v", w.starts(), got.AttentionReason)
	}

	repair()
	w.waitAt(task.Id, "plan_approval", "waiting_for_person")
	if left := w.task(task.Id).RunnersNotReady; len(left) != 0 {
		t.Errorf("runners_not_ready after the repair = %+v", left)
	}
}
