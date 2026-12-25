// SPDX-License-Identifier: Elastic-2.0

package engine_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

func TestARunThatStartsNamesTheRunnerTheTaskLeaves(t *testing.T) {
	t.Parallel()
	runner, run := uuid.New(), uuid.New()
	for _, tt := range []struct {
		name, left string
		want       []engine.NewComment
	}{
		{name: "no move"},
		{name: "move", left: "laptop", want: []engine.NewComment{
			{Kind: "system", Code: engine.CodeWorkKept, StepKey: sp("implement"), RunID: &run, Body: "laptop"},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := cmd(engine.CmdRunStarting)
			c.RunID, c.RunnerID, c.LeftRunner = &run, &runner, tt.left
			got := decide(t, task("active", "implement", "waiting"), flow(), c)
			if diff := cmp.Diff(tt.want, got.Effects.Comments); diff != "" {
				t.Errorf("comments (-want +got):\n%s", diff)
			}
		})
	}
}

// A task without a runner may still have runners that keep its workspace.
func TestTheEndOfATaskCleansUpTheKeptWorkspaces(t *testing.T) {
	t.Parallel()
	runner := uuid.New()
	for name, bound := range map[string]*uuid.UUID{"with a runner": &runner, "without a runner": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tk := task("active", "implement", "waiting")
			tk.RunnerID = bound
			got := decide(t, tk, flow(), cmd(engine.CmdCancel))
			if !got.Effects.CleanupKept || (got.Effects.Cleanup == nil) != (bound == nil) {
				t.Errorf("effects = %+v", got.Effects)
			}
		})
	}
}
