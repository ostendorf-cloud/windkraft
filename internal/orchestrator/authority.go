// SPDX-License-Identifier: Elastic-2.0

// Package orchestrator is the identity that acts for a person, the gate that
// checks what it may do, the log of every action and the way to take one back
// (decisions/0009 and 0010).
package orchestrator

import (
	"context"
	"slices"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// MaxActions is how many actions one list holds.
const MaxActions = 20

// MaxReasonChars is the longest reason of an action.
const MaxReasonChars = 1000

type row struct {
	key gen.OrchestratorKey
	def gen.OrchestratorAuthorityMode
	// allowed are the modes a person may set. A key with one is fixed.
	allowed []gen.OrchestratorAuthorityMode
}

var (
	anyMode    = []gen.OrchestratorAuthorityMode{gen.AuthorityAlone, gen.AuthorityAsk, gen.AuthorityNever}
	notAlone   = []gen.OrchestratorAuthorityMode{gen.AuthorityAsk, gen.AuthorityNever}
	fixedAlone = []gen.OrchestratorAuthorityMode{gen.AuthorityAlone}
	fixedAsk   = []gen.OrchestratorAuthorityMode{gen.AuthorityAsk}
)

// table is the approved table of authority, in its order. Everything that is
// not in it is closed to the orchestrator.
var table = []row{
	{gen.KeyTasks, gen.AuthorityAlone, anyMode},
	{gen.KeyStartOthers, gen.AuthorityAsk, anyMode},
	{gen.KeyTriage, gen.AuthorityAlone, anyMode},
	{gen.KeyPlan, gen.AuthorityAlone, anyMode},
	{gen.KeyAnswers, gen.AuthorityAlone, anyMode},
	{gen.KeyPassOn, gen.AuthorityAlone, fixedAlone},
	{gen.KeyHold, gen.AuthorityAlone, anyMode},
	{gen.KeyCancel, gen.AuthorityAlone, anyMode},
	{gen.KeyRuns, gen.AuthorityAlone, anyMode},
	{gen.KeyOpinions, gen.AuthorityAsk, anyMode},
	{gen.KeyStepSettings, gen.AuthorityAlone, anyMode},
	{gen.KeyProjects, gen.AuthorityAsk, anyMode},
	{gen.KeyRunners, gen.AuthorityAsk, anyMode},
	{gen.KeyLimits, gen.AuthorityAsk, notAlone},
	{gen.KeyConfirmAction, gen.AuthorityAsk, fixedAsk},
	{gen.KeyRules, gen.AuthorityAsk, fixedAsk},
}

func rowOf(key gen.OrchestratorKey) (row, bool) {
	i := slices.IndexFunc(table, func(r row) bool { return r.key == key })
	if i < 0 {
		return row{}, false
	}
	return table[i], true
}

// modeOf returns the mode of a key: the stored one when it is allowed, else the
// default. An unknown key is closed.
func modeOf(key gen.OrchestratorKey, stored map[string]string) gen.OrchestratorAuthorityMode {
	r, ok := rowOf(key)
	if !ok {
		return gen.AuthorityNever
	}
	if m := gen.OrchestratorAuthorityMode(stored[string(key)]); slices.Contains(r.allowed, m) {
		return m
	}
	return r.def
}

// strictness orders the modes: the higher one leaves the orchestrator less.
var strictness = map[gen.OrchestratorAuthorityMode]int{gen.AuthorityAlone: 0, gen.AuthorityAsk: 1, gen.AuthorityNever: 2}

// stricterKey returns other when its mode is stricter than the one of key, for
// an action that does what both keys decide on.
func stricterKey(key, other gen.OrchestratorKey, stored map[string]string) gen.OrchestratorKey {
	if strictness[modeOf(other, stored)] > strictness[modeOf(key, stored)] {
		return other
	}
	return key
}

// CurrentAuthority returns every row of the authority with its mode now, in the
// order of the table.
func CurrentAuthority(ctx context.Context, q *sqlcgen.Queries) ([]gen.OrchestratorAuthority, error) {
	stored, err := storedAuthority(ctx, q)
	if err != nil {
		return nil, err
	}
	return authority(stored), nil
}

// Authority returns every key with its mode, in the order of the table.
func authority(stored map[string]string) []gen.OrchestratorAuthority {
	out := make([]gen.OrchestratorAuthority, 0, len(table))
	for _, r := range table {
		out = append(out, gen.OrchestratorAuthority{
			Key: r.key, Mode: modeOf(r.key, stored), Default: r.def, Allowed: slices.Clone(r.allowed), Fixed: len(r.allowed) == 1,
		})
	}
	return out
}
