// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup/setuptest"
	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
	"github.com/ostendorf-cloud/windkraft/internal/runner/checks"
	"github.com/ostendorf-cloud/windkraft/internal/runner/testutil"
	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// signInAdapter is the fake program with a login that the test gives it.
type signInAdapter struct {
	fakeAdapter
	signedIn *atomic.Bool
}

func (a signInAdapter) SignInStatus(context.Context, []string, checks.Exec) agent.SignInStatus {
	if a.signedIn.Load() {
		return agent.SignInStatus{State: agent.StateSignedIn, Kind: agent.KindSubscription}
	}
	return agent.SignInStatus{State: agent.StateSignedOut, Reason: agent.ReasonNotSignedIn}
}

// TestARentalFromThePurchaseToTheDeletedServer rents a server with the command windkraft, runs a task
// on it and ends it twice: the first end finds a commit that is not pushed and keeps the server, the
// second one deletes it. Hetzner, hcloud, ssh and the machine are stand-ins, everything else is real.
func TestARentalFromThePurchaseToTheDeletedServer(t *testing.T) {
	w := newWorld(t, 1)
	w.hetzner = hetznertest.New(t)
	w.serveHosts()
	w.waitConnected(true)

	computer := hetznertest.NewComputer(t, w.hetzner)
	fake := setuptest.New()
	machine := hoststest.New(nil)
	// The machine has no runner program, so it answers work-saved from the real directories of the runner.
	var tasks atomic.Pointer[workspace.Workspace]
	machine.Handle(func(command string, stdin []byte) hoststest.Answer {
		if ws := tasks.Load(); ws != nil && strings.Contains(command, "work-saved") {
			var b strings.Builder
			enc := json.NewEncoder(&b)
			if err := ws.WorkOfTasks(t.Context(), func(work workspace.TaskWork) error { return enc.Encode(work) }); err != nil {
				return hoststest.Answer{Err: err.Error(), Code: 1}
			}
			return hoststest.Answer{Out: b.String()}
		}
		return fake.Answer(command, stdin)
	})
	computer.OnEnroll(func(address, token string) error {
		if address != w.publicURL+"/v1/host-install" {
			return fmt.Errorf("the install script comes from %s", address)
		}
		return w.enrollHost(token, machine)
	})
	home := t.TempDir()
	key := filepath.Join(home, "key.pub")
	if err := os.WriteFile(key, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f person@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setup := filepath.Join(home, "setup.json")
	if err := os.WriteFile(setup, []byte(`{"git_name":"Build Bot","git_email":"bot@example.com","gh_token":"ghp_e2e"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	command := w.command("PATH="+computer.Bin, "HOME="+home)

	// The runner of this computer takes no work, so the task goes to the rented one.
	local := w.runner
	if status, data := w.do("PUT", "/runners/"+local.Id.String(), map[string]any{
		"name": "local", "enabled": false, "read_access": true, "capacity": []map[string]any{{"agent_type": string(w.program), "slots": 1}},
	}); status != 200 {
		t.Fatalf("pause: %d %s", status, data)
	}
	w.stopRunner()

	type printed struct {
		out string
		err error
	}
	started := make(chan printed, 1)
	go func() {
		out, err := command("rentals", "start", "--name", "burst-1", "--location", "fsn1", "--hours", "4", "--slots", "claude=1", "--ssh-key", key, "--setup-file", setup, "--yes")
		started <- printed{out, err}
	}()
	// The machine in memory runs no program, so the runner starts here with the token of the setup.
	var token string
	w.eventually("the setup wrote the token of the runner", func() bool {
		token = strings.TrimSpace(fake.Content("/etc/windkraft-runner/token"))
		return token != "" || len(started) > 0
	})
	if token == "" {
		p := <-started
		t.Fatalf("rentals start: %v\n%s", p.err, p.out)
	}
	w.workDir = t.TempDir()
	t.Setenv("FAKE_AGENT_ROOT", w.workDir)
	signedIn := &atomic.Bool{}
	w.startWithAdapter(token, signInAdapter{fakeAdapter{bin: w.fakeBin, agentType: w.program}, signedIn})
	rentedRunner := func() gen.Runner {
		t.Helper()
		for _, r := range get[gen.RunnerList](w, "/runners").Items {
			if r.Name == "burst-1" {
				return r
			}
		}
		t.Fatal("the rented runner is not registered")
		return gen.Runner{}
	}
	claudeSlots := func() (int, gen.RunnerSignInState) {
		t.Helper()
		for _, c := range rentedRunner().Capacity {
			if c.AgentType == w.program {
				return c.Slots, c.SignIn.State
			}
		}
		return -1, ""
	}
	w.eventually("the runner reports that nobody is signed in", func() bool {
		_, state := claudeSlots()
		return state == gen.RunnerSignInStateSignedOut
	})
	if slots, _ := claudeSlots(); slots != 0 {
		t.Errorf("the account has %d slots before its sign-in", slots)
	}
	signedIn.Store(true)
	select {
	case p := <-started:
		if p.err != nil || !strings.Contains(p.out, "burst-1") {
			t.Fatalf("rentals start: %v\n%s", p.err, p.out)
		}
	case <-time.After(time.Minute):
		out, err := command("rentals", "status", "burst-1")
		t.Fatalf("rentals start does not end: %v\n%s\n%+v", err, out, rentedRunner())
	}
	if slots, _ := claudeSlots(); slots != 1 {
		t.Errorf("the account has %d slots after its sign-in", slots)
	}
	rental := func() gen.Rental {
		t.Helper()
		out, err := command("rentals", "status", "burst-1", "-o", "json")
		var r gen.Rental
		if err != nil || json.Unmarshal([]byte(out), &r) != nil {
			t.Fatalf("rentals status: %v\n%s", err, out)
		}
		return r
	}
	rented := rental()
	if rented.State != gen.RentalActive || rented.RunnerId == nil || len(w.hetzner.Left()) == 0 {
		t.Fatalf("rental = %+v, project %v", rented, w.hetzner.Left())
	}

	w.script(ok(questionsResult))
	task := w.newTask("Add cursor pagination")
	if got := w.waitAt(task.Id, "answers", "waiting_for_person"); got.RunnerId == nil || *got.RunnerId != *rented.RunnerId {
		t.Fatalf("the task ran on %v, not on the rented runner", got.RunnerId)
	}

	ws := w.run.ws
	tasks.Store(ws)
	dir, err := ws.TaskDir(task.Id)
	if err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(dir, "worktree")
	testutil.Git(t, worktree, "commit", "--allow-empty", "-s", "-m", "feat: work that is not pushed")
	if out, err := command("rentals", "stop", "burst-1", "--no-wait"); err != nil {
		t.Fatalf("rentals stop: %v\n%s", err, out)
	}
	w.eventually("the commit keeps the server", func() bool {
		r := rental()
		return r.State == gen.RentalEnding && r.WaitingFor != nil && strings.Contains(*r.WaitingFor, "not pushed")
	})
	if len(w.hetzner.Left()) == 0 {
		t.Fatal("the server is gone with a commit that is not pushed")
	}

	testutil.Git(t, worktree, "push", "origin", "HEAD")
	if out, err := command("rentals", "stop", "burst-1"); err != nil {
		t.Fatalf("the second rentals stop: %v\n%s", err, out)
	}
	if r := rental(); r.State != gen.RentalEnded {
		t.Errorf("rental = %+v", r)
	}
	if left := w.hetzner.Left(); len(left) != 0 {
		t.Errorf("the project still holds %v", left)
	}
	if status, _ := w.do("GET", "/runners/"+rented.RunnerId.String(), nil); status != 404 {
		t.Errorf("the rented runner answers %d", status)
	}
	// Its work is pushed, so the task is not lost and waits for another runner.
	if got := w.task(task.Id); got.RunnerId != nil || got.AttentionReason != nil {
		t.Errorf("task = runner %v, attention %v", got.RunnerId, got.AttentionReason)
	}
}
