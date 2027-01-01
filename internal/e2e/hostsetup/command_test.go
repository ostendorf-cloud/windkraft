// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/rentals/hetznertest"
)

// TestHostOfACommand adds a machine with the command of a host, checks it, sets it up, waits for its
// runner, sets it up again, updates it and removes the runner. SSH serves the test alone here: it
// brings the loopback of the container to the server, and it is what the hardening has to protect.
func TestHostOfACommand(t *testing.T) {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" && os.Getenv("CI") != "" {
		t.Fatal("CI is set and GITHUB_TOKEN is not: the start of the runner service would go untested")
	}
	if token == "" {
		t.Logf("GITHUB_TOKEN is not set: the check of the runner has to fail with %q, and the service start is not tested", noLogin)
	}

	host := startContainer(t, "with-curl")
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for _, args := range [][]string{
			{"systemctl", "--failed", "--no-pager"},
			{"journalctl", "--no-pager", "--lines", "200", "--unit", "windkraft-host", "--unit", "windkraft-runner", "--unit", "ssh"},
		} {
			out, err := host.command(ctx, append([]string{"exec", host.name}, args...)...)
			t.Logf("%s (error: %v)\n%s", strings.Join(args, " "), err, hide(out, token))
		}
	})

	// The way back to the server: a service takes plain HTTP on loopback only, so the container
	// listens on its own loopback and SSH brings each connection to the server of the test.
	testKey, _ := newKey(t)
	host.authorize(t, string(ssh.MarshalAuthorizedKey(testKey.PublicKey())))
	tunnel, err := host.dial(t, testKey).Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen in the container: %v", err)
	}
	t.Cleanup(func() { _ = tunnel.Close() })
	_, tunnelPort, err := net.SplitHostPort(tunnel.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	project := hetznertest.New(t)
	client, addr, pool := startServer(t, "http://127.0.0.1:"+tunnelPort, project)
	go forward(context.WithoutCancel(t.Context()), tunnel, addr)

	// A password, so that the test sees the hardening close it.
	password := randomHex(t, 16)
	host.shell(t, "echo '"+loginUser+":"+password+"' | chpasswd")
	if err := host.passwordLogin(t, password); err != nil {
		t.Fatalf("password login before the setup: %v", err)
	}

	created, err := client.CreateHost(t.Context(), gen.HostCreate{Name: runnerName})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	host.runsTheCommand(t, client, created.Id)
	waitFor(t, "the host to connect", func() bool { return getHost(t, client, created.Id).Connected })

	succeeded(t, operate(t, client, created.Id, token, "check", gen.HostOperationStart{Kind: gen.HostOperationKindCheck}))

	form := setupForm(t, token)
	setup := gen.HostOperationStart{Kind: gen.HostOperationKindSetup, Setup: &form}
	expect := succeeded
	if token == "" {
		expect = failedAtRunnerCheck
	}
	first := operate(t, client, created.Id, token, "first setup", setup)
	expect(t, first)
	if token != "" {
		triedNoProgram(t, first)
		waitConnected(t, client)
	}

	// The hardening keeps the way in with a key and closes the one with a password.
	if _, err := host.tryDial(t, testKey); err != nil {
		t.Errorf("no login with a key after the setup: %v", err)
	}
	if err := host.passwordLogin(t, password); err == nil {
		t.Error("a login with a password works after the setup")
	}

	before := host.snapshot(t, token != "")
	again := operate(t, client, created.Id, token, "second setup", setup)
	expect(t, again)
	unchanged(t, before, host.snapshot(t, token != ""))
	if token != "" {
		triedNoProgram(t, again)
	}
	for _, s := range again.Steps {
		// A step that failed or was skipped was judged by expect.
		if s.State != gen.HostStepStateSucceeded || slices.Contains(unchanging, s.Key) {
			continue
		}
		if !strings.Contains(s.Message, "already done") {
			t.Errorf("the step %s of the second setup does not say already done: %s", s.Key, s.Message)
		}
	}

	if token != "" {
		host.shell(t, "rm /usr/local/bin/codex")
		succeeded(t, operate(t, client, created.Id, token, "repair Codex", gen.HostOperationStart{Kind: gen.HostOperationKindSetup, Setup: &gen.HostSetup{AddAgent: new(gen.AddCodex)}}))
		connectedNow(t, client)
	}
	// After the snapshots: mise writes into the home of the runner user.
	host.findsPinnedPrograms(t)
	host.runsBoxedTools(t)
	host.installsFromPyPI(t, token)

	// A changed unit makes the update write it again and restart the paused runner, which the
	// server then turns away, as when an update brings a new runner.
	if token != "" {
		host.shell(t, "echo '# changed by the test' >> /etc/systemd/system/windkraft-runner.service; systemctl daemon-reload")
	}
	checked := operate(t, client, created.Id, token, "check", gen.HostOperationStart{Kind: gen.HostOperationKindCheck})
	succeeded(t, checked)
	if !slices.ContainsFunc(checked.Steps, func(s gen.HostStep) bool { return s.Key == "runner-check" }) {
		t.Fatal("no managed plugin check")
	}
	updated := operate(t, client, created.Id, token, "update", gen.HostOperationStart{Kind: gen.HostOperationKindUpdate})
	expect(t, updated)
	if !slices.ContainsFunc(updated.Steps, func(s gen.HostStep) bool { return s.Key == "plugins" && s.State == gen.HostStepStateSucceeded }) {
		t.Fatal("no plugin sync during update")
	}
	if token != "" {
		connectedNow(t, client)
	}
	// Without a token the runner never started, so only the removal without the proof can work.
	if token != "" {
		host.endsARental(t, client, pool, project, created.Id)
	} else {
		succeeded(t, operate(t, client, created.Id, token, "remove", gen.HostOperationStart{Kind: gen.HostOperationKindRemove}))
		if err := client.DeleteHost(t.Context(), created.Id); err != nil {
			t.Fatalf("DeleteHost: %v", err)
		}
	}

	// A deleted host stops its service for good.
	waitFor(t, "the service to stop", func() bool {
		return strings.TrimSpace(host.shell(t, "systemctl is-active windkraft-host || true")) != "active"
	})
}

// rentHost writes a rental for a host as if it had been bought, with a task that ran on its runner:
// a runner without one is removed without a look at the machine.
func rentHost(t *testing.T, pool *pgxpool.Pool, project *hetznertest.Cloud, hostID, rentalID uuid.UUID) {
	t.Helper()
	firewall := project.Add(hetznertest.Firewalls, rentalID.String())
	project.AddServer(rentalID.String(), firewall, time.Now())
	if _, err := pool.Exec(t.Context(), `INSERT INTO rentals (id, name, server_type, location, hours, priority, slots, state, host_id, price_hourly, price_monthly, currency, firewall_id, ends_at)
VALUES ($1, 'rented', 'cpx62', 'fsn1', 4, 0, '[]', 'active', $2, 0.1, 50, 'EUR', $3, now() + interval '4 hours')`, rentalID, hostID, firewall); err != nil {
		t.Fatalf("make the host a rented one: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `WITH w AS (INSERT INTO workflows (name) VALUES ('rented') RETURNING id),
p AS (INSERT INTO projects (name, repository_url, workflow_id) SELECT 'rented', 'https://github.com/example/rented', id FROM w RETURNING id),
t AS (INSERT INTO tasks (project_id, title, state, created_by) SELECT id, 'rented', 'new', 'agent' FROM p RETURNING id)
INSERT INTO sessions (task_id, step_key, step_name, runner_id, account, agent_type, model)
SELECT t.id, 'build', 'Build', h.runner_id, 'personal', 'claude', 'opus' FROM t, hosts h WHERE h.id = $1`, hostID); err != nil {
		t.Fatalf("add a task of the runner: %v", err)
	}
}

// endsARental makes the host a rented one and ends the rental. The program on the host is asked whether
// the work is pushed: it cannot tell for a directory without a record, so nothing is deleted. Without
// that directory the removal goes through and the server of the rental is deleted.
func (c *container) endsARental(t *testing.T, client *windkraftcli.Client, pool *pgxpool.Pool, project *hetznertest.Cloud, hostID uuid.UUID) {
	t.Helper()
	id := uuid.New()
	rentHost(t, pool, project, hostID, id)
	rental := func() gen.Rental {
		r, err := client.GetRental(t.Context(), id)
		if err != nil {
			t.Fatalf("GetRental: %v", err)
		}
		return r
	}
	stop := func() {
		if _, err := client.StopRental(t.Context(), id, false); err != nil {
			t.Fatalf("StopRental: %v", err)
		}
	}

	lost := "/var/lib/windkraft/work/tasks/" + uuid.NewString()
	c.shell(t, "install -d -o windkraft -g windkraft /var/lib/windkraft/work/tasks "+lost)
	stop()
	waitFor(t, "the end to refuse the directory", func() bool {
		r := rental()
		return r.WaitingFor != nil && strings.Contains(*r.WaitingFor, "could not be checked")
	})
	if len(project.Left()) != 2 {
		t.Errorf("the project holds %v, want the server and its firewall", project.Left())
	}
	c.shell(t, "test -d "+lost)

	c.shell(t, "rmdir "+lost)
	stop()
	waitFor(t, "the rental to end", func() bool { return rental().State == gen.RentalEnded })
	if left := project.Left(); len(left) != 0 {
		t.Errorf("the project still holds %v", left)
	}
	c.shell(t, "! id windkraft && test ! -e /var/lib/windkraft")
}

// runsTheCommand runs the command of the host in the container. The runner of this tree is put in
// place first: no release signed it, and the script downloads only when the version is missing.
func (c *container) runsTheCommand(t *testing.T, client *windkraftcli.Client, hostID uuid.UUID) {
	t.Helper()
	command, err := client.CreateHostCommand(t.Context(), hostID)
	if err != nil {
		t.Fatalf("CreateHostCommand: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "windkraft-runner")
	if err := os.WriteFile(binary, buildRunner(t), 0o700); err != nil { //nolint:gosec // A program.
		t.Fatal(err)
	}
	dir := "/opt/windkraft-host/" + version
	c.shell(t, "install -d -m 0755 "+dir)
	if out, err := c.command(ctx, "cp", binary, c.name+":"+dir+"/windkraft-runner"); err != nil {
		t.Fatalf("copy the runner to the host: %v\n%s", err, out)
	}
	c.shell(t, "chmod 0755 "+dir+"/windkraft-runner")
	out, err := c.command(ctx, "exec", c.name, "sh", "-ec", command.Command+" --yes")
	_, secret, _ := strings.Cut(command.Command, "--token ")
	if err != nil {
		t.Fatalf("the command of the host: %v\n%s", err, hide(out, secret))
	}
	t.Log(hide(out, secret))
}

// buildRunner builds the runner of this tree for Linux, static and with the version of the test.
func buildRunner(t *testing.T) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "windkraft-runner")
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags", "-s -w -X main.version="+version, "-o", binary, "../../../cmd/runner") //nolint:gosec // The test made the path.
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the runner: %v\n%s", err, out)
	}
	content, err := os.ReadFile(binary) //nolint:gosec // The test made the path.
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func getHost(t *testing.T, client *windkraftcli.Client, id uuid.UUID) gen.Host {
	t.Helper()
	host, err := client.GetHost(t.Context(), id)
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	return host
}

// waitFor waits until done reports true.
func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Minute)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("waited too long for %s", what)
		}
		time.Sleep(time.Second)
	}
}
