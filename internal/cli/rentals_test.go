// SPDX-License-Identifier: Elastic-2.0

package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func TestCheckRentalName(t *testing.T) {
	t.Parallel()
	for name, good := range map[string]bool{
		"a": true, "burst-1": true, strings.Repeat("a", 40): true,
		"": false, "-a": false, "a-": false, "Burst": false, "a_b": false, "a b": false, strings.Repeat("a", 41): false, "a\n": false,
	} {
		if err := cli.CheckRentalName(name); (err == nil) != good {
			t.Errorf("CheckRentalName(%q) = %v", name, err)
		}
	}
}

func TestRentalPriority(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		have []int
		want int
		fail bool
	}{{nil, -10, false}, {[]int{5, 20}, -5, false}, {[]int{0, -7}, -17, false}, {[]int{-90}, -100, false}, {[]int{-91}, 0, true}} {
		runners := make([]gen.Runner, len(c.have))
		for i, p := range c.have {
			runners[i].Priority = p
		}
		if got, err := cli.RentalPriority(runners); got != c.want || (err != nil) != c.fail {
			t.Errorf("RentalPriority(%v) = %d, %v", c.have, got, err)
		}
	}
}

func TestInstallAddress(t *testing.T) {
	t.Parallel()
	const good = "https://api.example.com/v1/host-install"
	if got, err := cli.InstallAddress("curl -fsSL " + good + " | sudo sh -s -- --token wke_x"); err != nil || got != good {
		t.Errorf("InstallAddress = %q, %v", got, err)
	}
	// The address goes into a script, so nothing that could end its quotes passes.
	for _, bad := range []string{
		"", good, "curl -fsSL " + good, "wget " + good + " | sh", "curl -fsSL file:///etc/passwd | sh", "curl -fsSL https://a.example/'$(id)' | sh",
		"curl -fsSL https://u:p@a.example/x | sh", "curl -fsSL -k https://a.example/x | sh",
	} {
		if got, err := cli.InstallAddress(bad); err == nil {
			t.Errorf("InstallAddress(%q) = %q", bad, got)
		}
	}
}

func TestReadSSHIdentity(t *testing.T) {
	t.Parallel()
	const public = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f x\n"
	home := t.TempDir()
	lookup := func(k string) (string, bool) { return home, k == "HOME" }
	if _, err := cli.ReadSSHIdentity("", lookup); err == nil || !strings.Contains(err.Error(), "--ssh-key") {
		t.Errorf("without a key: %v", err)
	}
	if err := os.Mkdir(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".ssh", "id_ecdsa.pub")
	if err := os.WriteFile(path, []byte(public), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := cli.ReadSSHIdentity("", lookup)
	if err != nil {
		t.Fatal(err)
	}
	// The private key is only in the agent, so ssh gets the public file. Then it is beside it.
	command := func(id cli.SSHIdentity) string {
		return cli.Machine{Address: "192.0.2.1", KnownHosts: "/a b/%h", Identity: id}.Command("it's")
	}
	if got := command(id); !strings.Contains(got, "-i "+path+" ") || !strings.Contains(got, `'UserKnownHostsFile="/a b/%%h"'`) || !strings.HasSuffix(got, ` root@192.0.2.1 'it'\''s'`) {
		t.Errorf("command = %s", got)
	}
	private := strings.TrimSuffix(path, ".pub")
	if err := os.WriteFile(private, []byte("canary-private-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if id, err = cli.ReadSSHIdentity(path, lookup); err != nil || !strings.Contains(command(id), "-i "+private+" ") {
		t.Errorf("command = %s, %v", command(id), err)
	}
	if _, err := cli.ReadSSHIdentity(private, lookup); err == nil || strings.Contains(err.Error(), "canary") {
		t.Errorf("a private key: %v", err)
	}
}

func TestRentalFilesAreOfOneMachine(t *testing.T) {
	t.Parallel()
	files, id := cli.NewRentalFiles(t.TempDir()), uuid.New()
	if _, _, found, err := files.Read(id); found || err != nil {
		t.Fatalf("Read without a file = %v, %v", found, err)
	}
	if err := files.Write(id, "192.0.2.1", "ssh-ed25519 AAAA", "ssh-ed25519 BBBB"); err != nil {
		t.Fatal(err)
	}
	address, keys, found, err := files.Read(id)
	if err != nil || !found || address != "192.0.2.1" || len(keys) != 2 || keys[1] != "ssh-ed25519 BBBB" {
		t.Errorf("Read = %q, %v, %v, %v", address, keys, found, err)
	}
	info, err := os.Stat(files.Path(id))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
	for _, bad := range []string{"", "a b\nc d\n", "nothing\n"} {
		if err := os.WriteFile(files.Path(id), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := files.Read(id); err == nil {
			t.Errorf("Read of %q passed", bad)
		}
	}
}
