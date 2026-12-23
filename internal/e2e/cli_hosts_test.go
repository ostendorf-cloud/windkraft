// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
)

// TestATokenChecksAHostAndPinsItsKey calls the server with an API token the way the command windkraft
// does: it creates a host with a generated key, checks it against a fake SSH host, confirms the host key
// the first check showed and checks again.
func TestATokenChecksAHostAndPinsItsKey(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	created, err := c.CreateHost(ctx, gen.HostCreate{Name: "build-01", Address: new("127.0.0.1"), LoginUser: new("admin"), KeySource: new(gen.Generate)})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if !strings.HasPrefix(*created.PublicKey, "ssh-ed25519 ") || *created.Port != 22 {
		t.Fatalf("host = %+v", created)
	}

	// The fake host accepts the public key of the answer, and the host entry points to it.
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(*created.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	vm := hoststest.Start(t, pub, map[string]hoststest.Answer{
		"sudo -n true":        {},
		"cat /etc/os-release": {Out: "PRETTY_NAME=\"Debian GNU/Linux 13\"\nID=debian\nVERSION_ID=\"13\"\n"},
		"uname -m":            {Out: "aarch64\n"},
		"cat /proc/1/comm":    {Out: "systemd\n"},
		"df -Pk /var/lib":     {Out: "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 1 1 20971520 5% /\n"},
	})
	if _, err := c.ChangeHost(ctx, "build-01", func(u *gen.HostUpdate) error {
		u.Address, u.Port = &vm.Addr, &vm.Port
		return nil
	}); err != nil {
		t.Fatalf("ChangeHost: %v", err)
	}

	hosts, err := c.ListHosts(ctx)
	if err != nil {
		t.Fatalf("ListHosts: %v", err)
	}
	found := false
	for _, h := range hosts {
		found = found || h.Id == created.Id
	}
	if !found {
		t.Fatalf("ListHosts = %+v lacks the host", hosts)
	}

	check := func() gen.HostOperation {
		t.Helper()
		op, err := c.StartHostOperation(ctx, created.Id, gen.HostOperationStart{Kind: gen.HostOperationKindCheck})
		if err != nil || op.State != gen.HostOperationStateRunning {
			t.Fatalf("StartHostOperation = %+v, %v", op, err)
		}
		var steps []string
		done, err := c.WaitHostOperation(ctx, created.Id, op.Id, 20*time.Millisecond, func(s gen.HostStep) { steps = append(steps, s.Key+":"+string(s.State)) })
		if err != nil {
			t.Fatalf("WaitHostOperation: %v", err)
		}
		if len(steps) == 0 {
			t.Errorf("no step was reported")
		}
		return done
	}

	// The first check stops at the host key and leaves its fingerprint waiting.
	first := check()
	if first.State != gen.HostOperationStateFailed {
		t.Fatalf("the first check = %+v", first)
	}
	host, err := c.FindHost(ctx, "build-01")
	if err != nil || host.PendingHostKeyFingerprint == nil || host.HostKeyFingerprint != nil {
		t.Fatalf("host after the first check = %+v, %v", host, err)
	}
	pinned, err := c.ConfirmHostKey(ctx, host.Id, *host.PendingHostKeyFingerprint)
	if err != nil || pinned.HostKeyFingerprint == nil || *pinned.HostKeyFingerprint != *host.PendingHostKeyFingerprint {
		t.Fatalf("ConfirmHostKey = %+v, %v", pinned, err)
	}

	second := check()
	if second.State != gen.HostOperationStateSucceeded {
		t.Fatalf("the second check = %+v", second)
	}
	read, err := c.GetHostOperation(ctx, created.Id, second.Id)
	if err != nil || read.State != gen.HostOperationStateSucceeded {
		t.Errorf("GetHostOperation = %+v, %v", read, err)
	}

	// The server accepts the smallest setup file and one of an older release. The fake host
	// knows no command of the setup, so the operation itself fails.
	for name, content := range map[string]string{
		"minimal": `{"agents":{}}`,
		"old":     `{"runner_name":"build-01","allowed_repositories":["o/r"],"agents":{"codex":true},"claude_slots":2}`,
	} {
		file := filepath.Join(t.TempDir(), "setup.json")
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		body, err := windkraftcli.ReadHostSetupFile(file)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		op, err := c.StartHostOperation(ctx, created.Id, gen.HostOperationStart{Kind: gen.HostOperationKindSetup, Setup: &body})
		if err != nil {
			t.Fatalf("%s: the server refused the setup: %v", name, err)
		}
		if _, err := c.WaitHostOperation(ctx, created.Id, op.Id, 20*time.Millisecond, func(gen.HostStep) {}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	if err := c.DeleteHost(ctx, created.Id); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	if _, err := c.GetHost(ctx, created.Id); err == nil {
		t.Error("the host is still there after DeleteHost")
	}
}
