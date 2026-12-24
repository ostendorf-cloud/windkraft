// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/opinion"
	"github.com/ostendorf-cloud/windkraft/internal/provider"
	"github.com/ostendorf-cloud/windkraft/internal/settings"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// opinionModels reads what a turn can ask in a round of opinions.
func opinionModels(ctx context.Context, q *sqlcgen.Queries) (brief.OpinionModels, error) {
	out := brief.OpinionModels{Known: provider.AllKnownModels()}
	stored, err := storedAuthority(ctx, q)
	if err != nil {
		return out, err
	}
	out.Authority = string(modeOf(gen.KeyOpinions, stored))
	current, err := q.GetSettings(ctx)
	if err != nil {
		return out, fmt.Errorf("read settings: %w", err)
	}
	runs, err := settings.OpinionRuns(current.OpinionRuns)
	if err != nil {
		return out, err
	}
	for i := range runs {
		raw, err := workflow.ChoiceToJSON(&runs[i])
		if err != nil {
			return out, err
		}
		out.Setting = append(out.Setting, string(raw))
	}
	return out, nil
}

// endedRounds puts the rounds of the events into the new input. input has one
// entry for each row, in the same order.
func (g *Gate) endedRounds(ctx context.Context, q *sqlcgen.Queries, rows []event, input []brief.NewInput) error {
	for i, e := range rows {
		if e.OpinionRoundID == nil || e.TaskID == nil || e.TaskNumber == nil || e.TaskTitle == nil {
			continue
		}
		round, err := opinion.Round(ctx, q, *e.OpinionRoundID)
		if err != nil {
			return err
		}
		reason, err := q.GetRoundReason(ctx, e.OpinionRoundID.String())
		if err != nil && !db.IsNoRows(err) {
			return fmt.Errorf("read why the round was asked: %w", err)
		}
		ended := endedRound(round)
		ended.TaskID, ended.Number, ended.Title = e.TaskID.String(), *e.TaskNumber, *e.TaskTitle
		ended.Link, ended.Reason = g.svc.TaskURL(*e.TaskID), reason
		input[i].Round = &ended
	}
	return nil
}

func endedRound(r gen.OpinionRound) brief.EndedRound {
	out := brief.EndedRound{State: string(r.State), Agreed: len(r.Agreed)}
	if r.FailureDetail != nil {
		out.Failure = *r.FailureDetail
	}
	if r.Recommendation != nil {
		out.Recommendation = *r.Recommendation
	}
	if r.Decision != nil {
		out.Decision = *r.Decision
	}
	for _, o := range r.Opinions {
		name := []string{string(o.Run.Provider)}
		if o.Run.Model != nil {
			name = append(name, *o.Run.Model)
		}
		m := brief.RoundModel{Number: o.Number, Name: strings.Join(name, " ")}
		if o.LeftOut != nil {
			m.LeftOut = string(*o.LeftOut)
			if o.Detail != nil {
				m.Detail = *o.Detail
			}
		}
		out.Models = append(out.Models, m)
	}
	for _, p := range r.Disputed {
		point := brief.RoundPoint{Statement: p.Statement}
		for _, pos := range p.Positions {
			rp := brief.RoundPosition{Number: pos.Number, Position: pos.Position}
			if pos.Reaction != nil {
				rp.Reaction = string(*pos.Reaction)
			}
			point.Positions = append(point.Positions, rp)
		}
		out.Disputed = append(out.Disputed, point)
	}
	return out
}
