// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestOnlyAWaitingOrCheckingTaskLeavesAPausedRunner(t *testing.T) {
	t.Parallel()
	for status, want := range map[string]bool{
		engine.StatusWaiting: true, engine.StatusChecking: true,
		engine.StatusRunning: false, engine.StatusWaitingForPerson: false,
	} {
		task := engine.Task{State: engine.StateActive, StepStatus: &status, OnPausedRunner: true}
		if got := slices.Contains(engine.Actions(task), gen.Rebind); got != want {
			t.Errorf("%s: rebind offered = %v, want %v", status, got, want)
		}
		task.OnPausedRunner = false
		if slices.Contains(engine.Actions(task), gen.Rebind) {
			t.Errorf("%s: rebind offered without a paused runner", status)
		}
	}
}

func TestOnlyAWaitingTaskLeavesTheRunnerItIsKeptOn(t *testing.T) {
	t.Parallel()
	for status, want := range map[string]bool{
		engine.StatusWaiting: true, engine.StatusChecking: false,
		engine.StatusRunning: false, engine.StatusWaitingForPerson: false,
	} {
		task := engine.Task{State: engine.StateActive, StepStatus: &status, KeptOnRunner: true}
		if got := slices.Contains(engine.Actions(task), gen.Rebind); got != want {
			t.Errorf("%s: rebind offered = %v, want %v", status, got, want)
		}
	}
}
