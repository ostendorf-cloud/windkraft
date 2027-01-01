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
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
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
	client, addr := startServer(t, "http://127.0.0.1:"+tunnelPort)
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
	succeeded(t, operate(t, client, created.Id, token, "remove", gen.HostOperationStart{Kind: gen.HostOperationKindRemove}))

	// A deleted host stops its service for good.
	if err := client.DeleteHost(t.Context(), created.Id); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	waitFor(t, "the service to stop", func() bool {
		return strings.TrimSpace(host.shell(t, "systemctl is-active windkraft-host || true")) != "active"
	})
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
