// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"slices"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// The table of authority is approved (decisions/0009): every key, its default
// and the modes a person may set are written out here a second time, so a
// change of one is a change of both.
func TestTheApprovedTable(t *testing.T) {
	t.Parallel()
	const alone, ask, never = gen.AuthorityAlone, gen.AuthorityAsk, gen.AuthorityNever
	any3 := []gen.OrchestratorAuthorityMode{alone, ask, never}
	want := []struct {
		key     gen.OrchestratorKey
		def     gen.OrchestratorAuthorityMode
		allowed []gen.OrchestratorAuthorityMode
	}{
		{gen.KeyTasks, alone, any3},
		{gen.KeyStartOthers, ask, any3},
		{gen.KeyTriage, alone, any3},
		{gen.KeyPlan, alone, any3},
		{gen.KeyAnswers, alone, any3},
		{gen.KeyPassOn, alone, []gen.OrchestratorAuthorityMode{alone}},
		{gen.KeyHold, alone, any3},
		{gen.KeyCancel, alone, any3},
		{gen.KeyRuns, alone, any3},
		{gen.KeyOpinions, ask, any3},
		{gen.KeyStepSettings, alone, any3},
		{gen.KeyProjects, ask, any3},
		{gen.KeyRunners, ask, any3},
		{gen.KeyLimits, ask, []gen.OrchestratorAuthorityMode{ask, never}},
		{gen.KeyConfirmAction, ask, []gen.OrchestratorAuthorityMode{ask}},
		{gen.KeyRules, ask, []gen.OrchestratorAuthorityMode{ask}},
	}
	got := authority(nil)
	if len(got) != len(want) {
		t.Fatalf("the table has %d keys, want %d", len(got), len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.Key != w.key || g.Default != w.def || g.Mode != w.def || !slices.Equal(g.Allowed, w.allowed) || g.Fixed != (len(w.allowed) == 1) {
			t.Errorf("row %d = %+v, want %s with default %s and %v", i, g, w.key, w.def, w.allowed)
		}
		// A stored mode counts only when the key takes it.
		for _, m := range any3 {
			mode := w.def
			if slices.Contains(w.allowed, m) {
				mode = m
			}
			if got := modeOf(w.key, map[string]string{string(w.key): string(m)}); got != mode {
				t.Errorf("%s stored as %s = %s, want %s", w.key, m, got, mode)
			}
		}
	}
	if got := modeOf("merge", map[string]string{"merge": string(alone)}); got != never {
		t.Errorf("an unknown key = %s, want never", got)
	}
}
