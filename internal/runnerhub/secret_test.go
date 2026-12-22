// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

func TestSecretCaughtFrameReachesTheEngine(t *testing.T) {
	e := newEnv(t)
	s := e.seedRun(e.runnerID, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	c.sendJSON(wire.SecretCaught{Type: wire.TypeSecretCaught, RunID: s.RunID, Place: wire.PlaceOutput, Source: "variable", Name: "DB_PASSWORD"})
	got := recv(t, e.reports.caught, "SecretCaught")
	want := engine.SecretCatch{Place: "output", Source: "variable", Name: "DB_PASSWORD"}
	if got.RunnerID != e.runnerID || got.RunID != s.RunID || got.Catch != want {
		t.Errorf("SecretCaught = %+v", got)
	}
}

func TestSecretCaughtFrameIsIgnoredWhenItIsNotValid(t *testing.T) {
	e := newEnv(t)
	other, _ := e.addRunner("other", true)
	foreign := e.seedRun(other, "running")
	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")

	for name, f := range map[string]wire.SecretCaught{
		"a run of another runner": {RunID: foreign.RunID, Place: "output", Source: "pattern"},
		"an unknown run":          {RunID: uuid.New(), Place: "output", Source: "pattern"},
		"an unknown place":        {RunID: foreign.RunID, Place: "elsewhere", Source: "pattern"},
		"a name like a value":     {RunID: foreign.RunID, Place: "output", Source: "variable", Name: "p4ss-word!"},
	} {
		f.Type = wire.TypeSecretCaught
		c.sendJSON(f)
		recv(t, e.handled, name)
	}
	noRecv(t, e.reports.caught, "a call for an invalid secret_caught frame")
	e.heartbeat(c, goodMetrics())
}
