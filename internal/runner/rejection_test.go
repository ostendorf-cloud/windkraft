// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"log/slog"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestCodexRejection(t *testing.T) {
	t.Parallel()
	const line = "Not logged in. Run `codex login`"
	if !codexRejected(line) || !codexRejected(line+" or set CODEX_API_KEY.") || codexRejected("quoted: "+line) || codexRejected(line+" failed") {
		t.Error("wrong diagnostic match")
	}
	var gate loginGate
	old, fresh := [32]byte{1}, [32]byte{2}
	stale := gate.snapshot("work")
	gate.reject("work", old, old)
	gate.recover("work", stale, fresh, fresh)
	gate.recover("work", gate.snapshot("work"), old, old)
	gate.recover("work", gate.snapshot("work"), old, fresh)
	f := wire.Start{AgentType: gen.Codex, Login: "work"}
	if !gate.blocked(&f) || gate.blocked(&wire.Start{AgentType: gen.Claude, Login: "work"}) || gate.blocked(&wire.Start{AgentType: gen.Codex}) {
		t.Error("wrong account blocked")
	}
	frame := wire.SignInStatus{Statuses: []wire.SignInStatusEntry{{AgentType: gen.Codex, Login: "work", State: "signed_in"}}}
	gate.filter(frame)
	if frame.Statuses[0].State != "signed_out" {
		t.Error("stale check reopened login")
	}
	gate.recover("work", gate.snapshot("work"), fresh, fresh)
	if gate.blocked(&f) {
		t.Error("fresh sign-in blocked")
	}
}

func TestKeyringNeedsANewSignIn(t *testing.T) {
	t.Parallel()
	var g loginGate
	var none [32]byte
	g.reject("", none, none)
	old := g.snapshot("")
	g.recover("", old, none, none)
	g.signedIn("", old)
	g.recover("", old, none, none)
	if g.snapshot("") == nil {
		t.Fatal("stale status reopened the login")
	}
	g.recover("", g.snapshot(""), none, none)
	if g.snapshot("") != nil {
		t.Fatal("fresh keyring status did not reopen the login")
	}
}

func TestDelayedStatusDoesNotReopenRejectedLogin(t *testing.T) {
	t.Parallel()
	var g loginGate
	const login = "work"
	ready := make(chan struct{})
	release := make(chan struct{})
	result := make(chan wire.SignInStatus)
	go func() {
		seen := g.snapshot(login)
		close(ready)
		<-release
		id := [32]byte{2}
		g.recover(login, seen, id, id)
		frame := wire.SignInStatus{Statuses: []wire.SignInStatusEntry{
			{AgentType: gen.Codex, Login: login, State: "signed_in"},
			{AgentType: gen.Codex, Login: "peer", State: "signed_in"},
		}}
		g.mu.Lock()
		g.filter(frame)
		g.mu.Unlock()
		result <- frame
	}()
	<-ready
	g.reject(login, [32]byte{1}, [32]byte{1})
	close(release)
	if got := (<-result).Statuses; got[0].State != "signed_out" || got[1].State != "signed_in" {
		t.Error("wrong login excluded by delayed check")
	}
}

func TestOverlappingCodexRejections(t *testing.T) {
	t.Parallel()
	a, b, c := [32]byte{1}, [32]byte{2}, [32]byte{3}
	for name, order := range map[string][][32]byte{"old first": {a, b}, "old last": {b, a}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			load := func() *loginGate {
				t.Helper()
				g := new(loginGate)
				if err := g.restore(root, slog.New(slog.DiscardHandler)); err != nil {
					t.Fatal(err)
				}
				return g
			}
			g := load()
			for _, id := range order {
				g.reject("work", id, b)
			}
			for _, gate := range []*loginGate{g, load()} {
				gate.recover("work", gate.snapshot("work"), b, b)
				if gate.snapshot("work") == nil {
					t.Fatal("unchanged rejected login reopened")
				}
			}
			g.recover("work", g.snapshot("work"), c, c)
			if load().snapshot("work") != nil {
				t.Fatal("third credential did not restore access")
			}
		})
	}
}
