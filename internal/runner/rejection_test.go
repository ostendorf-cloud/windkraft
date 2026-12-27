// SPDX-License-Identifier: Elastic-2.0

package runner

import (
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
	gate.reject("work", old)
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
