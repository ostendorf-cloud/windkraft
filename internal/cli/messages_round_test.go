// SPDX-License-Identifier: Elastic-2.0

package cli_test

import (
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

func TestWhatCameOfNamesTheStateOfARound(t *testing.T) {
	t.Parallel()
	for state, want := range map[gen.OpinionRoundState]string{
		gen.OpinionRoundStateRunning: "requestTaskOpinions (round running)",
		gen.OpinionRoundStateFailed:  "requestTaskOpinions (round failed)",
		gen.OpinionRoundStateDone:    "requestTaskOpinions",
	} {
		m := gen.OrchestratorMessage{Actions: []gen.OrchestratorMessageAction{
			{Operation: "requestTaskOpinions", State: gen.ActionDone, Round: &state},
		}}
		if got := cli.WhatCameOf(m); got != want {
			t.Errorf("%s: %q, want %q", state, got, want)
		}
	}
}
