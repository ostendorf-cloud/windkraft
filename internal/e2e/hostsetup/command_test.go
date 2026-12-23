// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"context"
	"encoding/base64"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
)

// TestHostOfACommand adds a machine with the command of a host and runs the operations of that host
// on it. SSH serves the test alone here: it brings the loopback of the container to the server.
func TestHostOfACommand(t *testing.T) {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" && os.Getenv("CI") != "" {
		t.Fatal("CI is set and GITHUB_TOKEN is not: the start of the runner service would go untested")
	}
	host := startContainer(t)
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		out, err := host.command(ctx, "exec", host.name, "journalctl", "--no-pager", "--lines", "200", "--unit", "windkraft-host", "--unit", "windkraft-runner")
		t.Logf("journal (error: %v)\n%s", err, hide(out, token))
	})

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

	connection := gen.HostConnectionCommand
	created, err := client.CreateHost(t.Context(), gen.HostCreate{Name: "host-command", Connection: &connection})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	host.runsTheCommand(t, client, created.Id)
	waitFor(t, "the host to connect", func() bool { return getHost(t, client, created.Id).Connected })

	succeeded(t, operate(t, client, created.Id, token, "check", gen.HostOperationStart{Kind: gen.HostOperationKindCheck}))

	form := setupForm(t, token)
	form.RunnerName = &created.Name
	setup := gen.HostOperationStart{Kind: gen.HostOperationKindSetup, Setup: &form}
	expect := succeeded
	if token == "" {
		expect = failedAtRunnerCheck
	}
	expect(t, operate(t, client, created.Id, token, "first setup", setup))
	before := host.snapshot(t, token != "")
	expect(t, operate(t, client, created.Id, token, "second setup", setup))
	unchanged(t, before, host.snapshot(t, token != ""))

	update := operate(t, client, created.Id, token, "update", gen.HostOperationStart{Kind: gen.HostOperationKindUpdate})
	expect(t, update)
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
	c.shell(t, "command -v curl >/dev/null || { apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends curl ca-certificates; }")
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

// movesToTheCommand moves a host that was set up over SSH and checks that the server keeps no SSH
// data and the machine no key of windkraft.
func (c *container) movesToTheCommand(t *testing.T, client *windkraftcli.Client, hostID uuid.UUID, publicKey string) {
	t.Helper()
	c.runsTheCommand(t, client, hostID)
	waitFor(t, "the host to move", func() bool { return getHost(t, client, hostID).Connection == gen.HostConnectionCommand })
	moved := getHost(t, client, hostID)
	if moved.Address != nil || moved.Port != nil || moved.LoginUser != nil || moved.PublicKey != nil {
		t.Fatalf("the moved host keeps SSH data: %+v", moved)
	}
	fields := strings.Fields(publicKey)
	if _, err := base64.StdEncoding.DecodeString(fields[1]); err != nil {
		t.Fatalf("not a public key: %v", err)
	}
	if keys := c.shell(t, "cat /home/"+loginUser+"/.ssh/authorized_keys"); strings.Contains(keys, fields[1]) {
		t.Fatal("authorized_keys still holds the key of windkraft")
	}
}

func getHost(t *testing.T, client *windkraftcli.Client, id uuid.UUID) gen.Host {
	t.Helper()
	host, err := client.GetHost(t.Context(), id)
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	return host
}

// waitFor waits until done reports true. A move installs packages, so it may take minutes.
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
