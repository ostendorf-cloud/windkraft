// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/orchestrator"
)

// The kinds of answers, as ListOrchestratorAnswerTimes names them.
const (
	answerProposal = "proposal"
	answerQuestion = "question"
	answerPassedOn = "passed_on"
)

// Orchestrator reports the turns of the orchestrator, its decisions per row of
// the authority and how long a person took to answer, for a half open range.
func (s *Store) Orchestrator(ctx context.Context, from, to time.Time) (gen.OrchestratorActivity, error) {
	out := gen.OrchestratorActivity{From: from.UTC(), To: to.UTC()}
	if err := checkRange(out.From, out.To); err != nil {
		return out, err
	}
	turns, err := s.orchestratorTurns(ctx, out.From, out.To)
	if err != nil {
		return out, err
	}
	out.Turns = turns
	if out.Decisions, err = s.orchestratorDecisions(ctx, out.From, out.To); err != nil {
		return out, err
	}
	out.Answers, err = s.orchestratorAnswers(ctx, out.From, out.To)
	return out, err
}

// orchestratorTurns returns the three kinds of turns, also those without one.
func (s *Store) orchestratorTurns(ctx context.Context, from, to time.Time) ([]gen.OrchestratorActivityTurns, error) {
	rows, err := s.q.CountOrchestratorTurnUsage(ctx, sqlcgen.CountOrchestratorTurnUsageParams{RangeStart: from, RangeEnd: to})
	if err != nil {
		return nil, fmt.Errorf("count the turns: %w", err)
	}
	out := []gen.OrchestratorActivityTurns{
		{Source: gen.TurnBuiltIn, Stage: gen.StageSort},
		{Source: gen.TurnBuiltIn, Stage: gen.StageDecide},
		{Source: gen.TurnExternal, Stage: gen.StageDecide},
	}
	for _, r := range rows {
		i := slices.IndexFunc(out, func(t gen.OrchestratorActivityTurns) bool {
			return string(t.Source) == r.Source && string(t.Stage) == r.Stage
		})
		if i < 0 {
			return nil, fmt.Errorf("count the turns: no row for %s turns of the stage %s", r.Source, r.Stage)
		}
		t := &out[i]
		t.Turns, t.Runs, t.RunsWithUsage = r.Turns, r.Runs, r.RunsWithUsage
		if r.RunsWithUsage > 0 {
			t.InputTokens, t.OutputTokens = &r.InputTokens, &r.OutputTokens
			t.CacheReadTokens, t.CacheCreationTokens = &r.CacheReadTokens, &r.CacheCreationTokens
		}
		if r.RunsWithCost > 0 {
			cost := float64(r.CostMicros) / 1e6
			t.CostUsd = &cost
		}
	}
	return out, nil
}

// orchestratorDecisions returns every row of the authority with its numbers.
func (s *Store) orchestratorDecisions(ctx context.Context, from, to time.Time) ([]gen.OrchestratorActivityDecisions, error) {
	authority, err := orchestrator.CurrentAuthority(ctx, s.q)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.CountOrchestratorDecisions(ctx, sqlcgen.CountOrchestratorDecisionsParams{RangeStart: from, RangeEnd: to})
	if err != nil {
		return nil, fmt.Errorf("count the decisions: %w", err)
	}
	out := make([]gen.OrchestratorActivityDecisions, 0, len(authority))
	for _, a := range authority {
		d := gen.OrchestratorActivityDecisions{Key: a.Key, Mode: a.Mode}
		if i := slices.IndexFunc(rows, func(r sqlcgen.CountOrchestratorDecisionsRow) bool { return r.Key == string(a.Key) }); i >= 0 {
			r := rows[i]
			d.Alone, d.Accepted, d.PassedOn, d.Declined, d.TakenBack = r.Alone, r.Accepted, r.PassedOn, r.Declined, r.TakenBack
		}
		out = append(out, d)
	}
	return out, nil
}

// orchestratorAnswers returns the answer times of all kinds and of each.
func (s *Store) orchestratorAnswers(ctx context.Context, from, to time.Time) (gen.OrchestratorActivityAnswers, error) {
	rows, err := s.q.ListOrchestratorAnswerTimes(ctx, sqlcgen.ListOrchestratorAnswerTimesParams{RangeStart: from, RangeEnd: to})
	if err != nil {
		return gen.OrchestratorActivityAnswers{}, fmt.Errorf("list the answer times: %w", err)
	}
	// of takes the cases of one kind, or all for an empty one. The query gives
	// them shortest first.
	of := func(kind string) gen.ActivityDurations {
		var durations []time.Duration
		for _, r := range rows {
			if kind == "" || r.Kind == kind {
				durations = append(durations, time.Duration(r.Seconds*float64(time.Second)))
			}
		}
		return gen.ActivityDurations{Count: int64(len(durations)), MedianSeconds: median(durations), SlowestTenthSeconds: slowestTenth(durations)}
	}
	return gen.OrchestratorActivityAnswers{
		Total: of(""), Proposals: of(answerProposal), Questions: of(answerQuestion), PassedOn: of(answerPassedOn),
	}, nil
}
