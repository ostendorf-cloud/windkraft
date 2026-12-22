// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

// A run that is handed out before the hello is compared would be missing from
// it and count as lost.
func TestNoStartBeforeTheHelloIsCompared(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	lost, fresh := uuid.New(), uuid.New()
	gate := make(chan struct{})
	e.reports.connectGate = gate
	e.reports.setReconcile(engine.Reconcile{LostRuns: []uuid.UUID{lost}})
	start := func(run uuid.UUID) engine.RunStart {
		return engine.RunStart{RunID: run, SessionID: uuid.New(), TaskID: uuid.New(), TaskNumber: 1}
	}

	c, _ := e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	if got := e.hub.Connected(); len(got) != 0 {
		t.Errorf("connected during the comparison = %v, want none", got)
	}
	if err := e.hub.StartRun(t.Context(), e.runnerID, start(fresh)); !errors.Is(err, engine.ErrRunnerGone) {
		t.Errorf("StartRun during the comparison = %v, want ErrRunnerGone", err)
	}

	close(gate)
	deadline := time.Now().Add(5 * time.Second)
	for len(e.hub.Connected()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the runner never counted as connected")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := e.hub.StartRun(t.Context(), e.runnerID, start(lost)); !errors.Is(err, engine.ErrRunnerGone) {
		t.Errorf("StartRun of a lost run = %v, want ErrRunnerGone", err)
	}
	if err := e.hub.StartRun(t.Context(), e.runnerID, start(fresh)); err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	// The first frame after the welcome is the start of the run that was not lost.
	if got := expect[*wire.Start](c); got.RunID != fresh {
		t.Errorf("start of run %s, want %s", got.RunID, fresh)
	}
}

// A page reads the runners again on their events, and the runner counts as
// connected only once the hello is compared.
func TestARunnerEventFollowsTheComparison(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	gate := make(chan struct{})
	e.reports.connectGate = gate

	e.connect(wire.Hello{Version: "1"})
	recv(t, e.reports.hellos, "hello")
	before := e.bus.count(events.KindRunner, e.runnerID)

	close(gate)
	deadline := time.Now().Add(5 * time.Second)
	for e.bus.count(events.KindRunner, e.runnerID) == before {
		if time.Now().After(deadline) {
			t.Fatal("no runner event after the comparison")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := e.hub.Connected(); len(got) != 1 {
		t.Errorf("connected on the event = %v, want the runner", got)
	}
}
