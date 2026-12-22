// SPDX-License-Identifier: Elastic-2.0

package hosts_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/hosts"
	"github.com/ostendorf-cloud/windkraft/internal/hosts/hoststest"
)

func TestDialPinsAndRefuses(t *testing.T) {
	t.Parallel()
	client := hoststest.NewSigner(t)
	host := hoststest.Start(t, client.PublicKey(), map[string]hoststest.Answer{"true": {Out: "ok\n"}})
	cfg := hosts.DialConfig{Address: host.Addr, Port: host.Port, User: "root", Signer: client}

	// No pinned key: the handshake stops, and the error carries the key the host showed.
	_, err := hosts.Dial(t.Context(), cfg)
	var hk *hosts.HostKeyError
	if !errors.As(err, &hk) || hk.Changed() {
		t.Fatalf("first connect: %v, want an unpinned HostKeyError", err)
	}
	if got := hosts.AuthorizedKey(hk.Offered); got != host.HostKeyLine() {
		t.Errorf("offered = %q, want %q", got, host.HostKeyLine())
	}
	if len(host.Commands()) != 0 {
		t.Error("a command ran before the host key was confirmed")
	}

	// The pinned key lets the connection through.
	cfg.Pinned = host.HostKeyLine()
	r, err := hosts.Dial(t.Context(), cfg)
	if err != nil {
		t.Fatalf("pinned connect: %v", err)
	}
	defer func() { _ = r.Close() }()
	res, err := r.Run(t.Context(), "true", nil)
	if err != nil || res.Stdout != "ok\n" || res.ExitCode != 0 {
		t.Errorf("Run = %+v, %v", res, err)
	}
	res, err = r.Run(t.Context(), "unknown", nil)
	if err != nil || res.ExitCode != 127 {
		t.Errorf("unknown command = %+v, %v", res, err)
	}

	// Another key than the pinned one is refused.
	other := hoststest.Start(t, client.PublicKey(), nil)
	cfg.Address, cfg.Port = other.Addr, other.Port
	_, err = hosts.Dial(t.Context(), cfg)
	if !errors.As(err, &hk) || !hk.Changed() {
		t.Fatalf("changed key: %v, want a changed HostKeyError", err)
	}
}

// The file of a plugin marketplace is read whole, and it can be some hundred KB.
func TestRunKeepsALargeOutput(t *testing.T) {
	t.Parallel()
	client := hoststest.NewSigner(t)
	out := strings.Repeat("x", 200_000)
	host := hoststest.Start(t, client.PublicKey(), map[string]hoststest.Answer{"cat file": {Out: out}})
	r, err := hosts.Dial(t.Context(), hosts.DialConfig{Address: host.Addr, Port: host.Port, User: "root", Signer: client, Pinned: host.HostKeyLine()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	res, err := r.Run(t.Context(), "cat file", nil)
	if err != nil || res.Stdout != out {
		t.Errorf("Run = %d bytes, %v, want %d", len(res.Stdout), err, len(out))
	}
}

func TestDialRefusedLogin(t *testing.T) {
	t.Parallel()
	host := hoststest.Start(t, hoststest.NewSigner(t).PublicKey(), nil)
	cfg := hosts.DialConfig{Address: host.Addr, Port: host.Port, User: "root", Signer: hoststest.NewSigner(t), Pinned: host.HostKeyLine()}
	if _, err := hosts.Dial(t.Context(), cfg); !errors.Is(err, hosts.ErrLogin) {
		t.Errorf("error = %v, want ErrLogin", err)
	}
}

func TestDialUnreachable(t *testing.T) {
	t.Parallel()
	cfg := hosts.DialConfig{Address: "127.0.0.1", Port: 1, User: "root", Signer: hoststest.NewSigner(t)}
	if _, err := hosts.Dial(t.Context(), cfg); err == nil {
		t.Error("a closed port connects")
	}
}

func TestSudoCommand(t *testing.T) {
	t.Parallel()
	if got := hosts.SudoCommand(true, "id -u"); got != "sh -c 'id -u'" {
		t.Errorf("root: %q", got)
	}
	if got := hosts.SudoCommand(false, "echo 'x'"); got != `sudo -n sh -c 'echo '\''x'\'''` {
		t.Errorf("sudo: %q", got)
	}
}

func TestSudoRunsThroughSudoForAnAdmin(t *testing.T) {
	t.Parallel()
	client := hoststest.NewSigner(t)
	want := hosts.SudoCommand(false, "id -u")
	host := hoststest.Start(t, client.PublicKey(), map[string]hoststest.Answer{want: {Out: "0\n"}})
	r, err := hosts.Dial(t.Context(), hosts.DialConfig{Address: host.Addr, Port: host.Port, User: "admin", Signer: client, Pinned: host.HostKeyLine()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	res, err := r.Sudo(context.Background(), "id -u", nil)
	if err != nil || strings.TrimSpace(res.Stdout) != "0" {
		t.Errorf("Sudo = %+v, %v", res, err)
	}
	if cmds := host.Commands(); len(cmds) != 1 || cmds[0] != want {
		t.Errorf("commands = %v", cmds)
	}
}
