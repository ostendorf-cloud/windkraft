// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// One runner with two accounts of Claude Code and one slot each runs two tasks at once, one on each
// account and with its login.
func TestTwoAccountsOnOneRunnerRunOneTaskEach(t *testing.T) {
	w := newWorld(t, 1)
	w.exec("INSERT INTO provider_accounts (name, family, billing) VALUES ('second', 'anthropic', 'subscription')")
	status, data := w.do(http.MethodPut, "/provider-accounts/second/runners/"+w.runner.Id.String(), nil)
	if status != http.StatusOK {
		t.Fatalf("attach = %d: %s", status, data)
	}
	// The check of the runner covers the new login.
	w.eventually("both accounts signed in", func() bool {
		capacity := get[gen.Runner](w, "/runners/"+w.runner.Id.String()).Capacity
		return len(capacity) == 2 && !slices.ContainsFunc(capacity, func(c gen.RunnerCapacityState) bool {
			return c.SignIn.State == gen.RunnerSignInStateSignedOut || c.SignIn.Checking
		})
	})

	held := agentEntry{Mode: "gate_ok", Result: questionsResult, NoCommit: true}
	w.script(held, held)
	first := w.newTask("Add cursor pagination")
	second := w.newTask("Add a filter")
	// Neither run ends before the gate opens, so both run at once.
	w.eventually("two starts", func() bool { return w.starts() == 2 })
	if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.waitAt(first.Id, "answers", "waiting_for_person")
	w.waitAt(second.Id, "answers", "waiting_for_person")

	var accounts []string
	for _, task := range []gen.Task{first, second} {
		for _, s := range w.sessions(task.Id) {
			accounts = append(accounts, s.Account)
		}
	}
	slices.Sort(accounts)
	if want := []string{"personal", "second"}; !slices.Equal(accounts, want) {
		t.Errorf("accounts = %v, want %v", accounts, want)
	}
	// One run uses the default login and the other the login directory of the second account.
	logins := []string{loginOf(w.args(1)), loginOf(w.args(2))}
	slices.Sort(logins)
	if want := []string{"", "second"}; !slices.Equal(logins, want) {
		t.Errorf("logins = %q, want %q", logins, want)
	}
}

// A rename of the account of a running task goes through: the run ends and counts under the new name.
func TestRenamingTheAccountOfARunningTask(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	w.script(agentEntry{Mode: "gate_ok", Result: questionsResult, NoCommit: true})
	task := w.newTask("Add cursor pagination")
	w.eventually("a start", func() bool { return w.starts() == 1 })

	name := "ultra"
	if _, err := c.UpdateProviderAccount(t.Context(), "personal", gen.ProviderAccountPatch{Name: &name}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := os.WriteFile(filepath.Join(w.agentDir, "gate"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.waitAt(task.Id, "answers", "waiting_for_person")

	sessions := w.sessions(task.Id)
	if len(sessions) != 1 || sessions[0].Account != name {
		t.Errorf("sessions = %+v", sessions)
	}
	capacity := get[gen.Runner](w, "/runners/"+w.runner.Id.String()).Capacity
	if len(capacity) != 1 || capacity[0].Account == nil || *capacity[0].Account != name {
		t.Errorf("capacity = %+v", capacity)
	}
}

// loginOf reads the login the fake program was started with.
func loginOf(args string) string {
	_, after, _ := strings.Cut(args, "--login=")
	login, _, _ := strings.Cut(after, "\n")
	login, _, _ = strings.Cut(login, " ")
	return strings.TrimSpace(strings.Trim(login, `"]`))
}
