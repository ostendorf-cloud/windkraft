// SPDX-License-Identifier: Elastic-2.0

// Package opinion serves the rounds in which several models give their view on
// a task. The engine runs them.
package opinion

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/settings"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Handlers implements the opinion operations of the contract.
type Handlers struct {
	pool   *pgxpool.Pool
	engine *engine.Service
}

// NewHandlers returns the handlers on a pool and the engine that runs the rounds.
func NewHandlers(pool *pgxpool.Pool, svc *engine.Service) *Handlers {
	return &Handlers{pool: pool, engine: svc}
}

// ListTaskOpinions returns a page of the rounds of a task, newest first.
func (h *Handlers) ListTaskOpinions(ctx context.Context, req gen.ListTaskOpinionsRequestObject) (gen.ListTaskOpinionsResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	q := sqlcgen.New(h.pool)
	if _, err := q.GetTask(ctx, req.TaskId); db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	} else if err != nil {
		return nil, fmt.Errorf("get task: %w", err)
	}
	size := page.Size(req.Params.Limit)
	rows, err := q.ListOpinionRoundsOfTask(ctx, sqlcgen.ListOpinionRoundsOfTaskParams{
		TaskID: req.TaskId, HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID, PageSize: page.Fetch(size),
	})
	if err != nil {
		return nil, fmt.Errorf("list rounds: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.ListOpinionRoundsOfTaskRow) page.Cursor { return page.Cursor{ID: r.OpinionRound.ID} })
	items, err := convert(ctx, q, rows)
	if err != nil {
		return nil, err
	}
	return gen.ListTaskOpinions200JSONResponse{Items: items, NextCursor: next}, nil
}

// RequestTaskOpinions starts a round with the models of the request, else those
// of the settings.
func (h *Handlers) RequestTaskOpinions(ctx context.Context, req gen.RequestTaskOpinionsRequestObject) (gen.RequestTaskOpinionsResponseObject, error) {
	user, ok := auth.UserFrom(ctx)
	if !ok || user.ID == uuid.Nil {
		return nil, problem.ErrUnauthenticated
	}
	var roundID uuid.UUID
	err := h.engine.Do(ctx, func(tx *engine.Tx) error {
		q := tx.Queries()
		// A rename of an account waits, so that no old name is stored.
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		var named *[]gen.RunChoice
		if req.Body != nil {
			named = req.Body.Models
		}
		models, err := Models(ctx, q, named)
		if err != nil {
			return err
		}
		roundID, err = h.engine.StartOpinionRound(ctx, tx, req.TaskId, models, engine.Person(&user.ID))
		return err
	})
	if err != nil {
		return nil, err
	}
	round, err := Newest(ctx, sqlcgen.New(h.pool), req.TaskId, roundID)
	if err != nil {
		return nil, err
	}
	return gen.RequestTaskOpinions201JSONResponse(round), nil
}

// Models returns the models of a new round: the named ones once they are
// checked, else those of the setting opinion_runs. The caller holds the lock of
// the provider accounts.
func Models(ctx context.Context, q *sqlcgen.Queries, named *[]gen.RunChoice) ([]gen.RunChoice, error) {
	if named != nil {
		fields, err := settings.ValidateModels(ctx, q, "models", *named)
		if err != nil {
			return nil, err
		}
		if len(fields) > 0 {
			return nil, problem.Invalid(fields...)
		}
		return *named, nil
	}
	current, err := q.GetSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	models, err := settings.OpinionRuns(current.OpinionRuns)
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, problem.Invalid(problem.Field("models", gen.Required))
	}
	return models, nil
}

// Newest returns the newest round of a task, which must be roundID.
func Newest(ctx context.Context, q *sqlcgen.Queries, taskID, roundID uuid.UUID) (gen.OpinionRound, error) {
	rows, err := q.ListOpinionRoundsOfTask(ctx, sqlcgen.ListOpinionRoundsOfTaskParams{TaskID: taskID, PageSize: 1})
	if err != nil {
		return gen.OpinionRound{}, fmt.Errorf("load round: %w", err)
	}
	items, err := convert(ctx, q, rows)
	if err != nil {
		return gen.OpinionRound{}, err
	}
	if len(items) == 0 || items[0].Id != roundID {
		return gen.OpinionRound{}, fmt.Errorf("the new round %s is not the newest of the task", roundID)
	}
	return items[0], nil
}

// Round returns one round in the form of the contract.
func Round(ctx context.Context, q *sqlcgen.Queries, roundID uuid.UUID) (gen.OpinionRound, error) {
	row, err := q.GetOpinionRound(ctx, roundID)
	if err != nil {
		return gen.OpinionRound{}, fmt.Errorf("load round: %w", err)
	}
	// Without the person who asked: the caller does not need the name.
	items, err := convert(ctx, q, []sqlcgen.ListOpinionRoundsOfTaskRow{{OpinionRound: row}})
	if err != nil {
		return gen.OpinionRound{}, err
	}
	return items[0], nil
}

// cost is what runs cost. It stays unknown until one of them reports a cost.
type cost struct {
	micros int64
	known  bool
}

func (c *cost) add(o cost) {
	c.micros += o.micros
	c.known = c.known || o.known
}

func (c cost) usd() *float64 {
	if !c.known {
		return nil
	}
	v := float64(c.micros) / 1e6
	return &v
}

// convert writes rounds with their runs in the form of the contract.
func convert(ctx context.Context, q *sqlcgen.Queries, rows []sqlcgen.ListOpinionRoundsOfTaskRow) ([]gen.OpinionRound, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.OpinionRound.ID)
	}
	jobRows, err := q.ListOpinionJobsOfRounds(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list jobs: %w", err)
	}
	costRows, err := q.ListOpinionJobCosts(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("sum the cost: %w", err)
	}
	costs := map[uuid.UUID]cost{}
	for _, c := range costRows {
		if c.CostedRequests > 0 {
			costs[c.JobID] = cost{micros: c.CostMicros, known: true}
		}
	}
	jobs := map[uuid.UUID][]sqlcgen.ListOpinionJobsOfRoundsRow{}
	for _, j := range jobRows {
		jobs[j.OpinionJob.RoundID] = append(jobs[j.OpinionJob.RoundID], j)
	}
	out := make([]gen.OpinionRound, 0, len(rows))
	for _, r := range rows {
		round, err := convertRound(r, jobs[r.OpinionRound.ID], costs)
		if err != nil {
			return nil, err
		}
		out = append(out, round)
	}
	return out, nil
}

func convertRound(r sqlcgen.ListOpinionRoundsOfTaskRow, jobs []sqlcgen.ListOpinionJobsOfRoundsRow, costs map[uuid.UUID]cost) (gen.OpinionRound, error) {
	o := r.OpinionRound
	out := gen.OpinionRound{
		Id: o.ID, TaskId: o.TaskID, State: gen.OpinionRoundState(o.State), Stage: gen.OpinionStage(o.Stage),
		RequestedBy: requester(r), ByOrchestrator: o.ByOrchestrator, ForApproval: o.TextSha256 != nil,
		Recommendation: o.Recommendation, Decision: o.Decision, FailureDetail: o.FailureDetail,
		CreatedAt: o.CreatedAt, FinishedAt: o.FinishedAt,
		Opinions: []gen.Opinion{}, SummaryRuns: []gen.OpinionStrongRun{},
	}
	var agreed []string
	var disputed []gen.OpinionDisputedPoint
	if err := json.Unmarshal(o.Agreed, &agreed); err != nil {
		return out, fmt.Errorf("read the agreed points: %w", err)
	}
	if err := json.Unmarshal(o.Disputed, &disputed); err != nil {
		return out, fmt.Errorf("read the disputed points: %w", err)
	}
	out.Agreed, out.Disputed = engine.ShownPoints(agreed, disputed)

	reactions := map[int32]sqlcgen.ListOpinionJobsOfRoundsRow{}
	for _, j := range jobs {
		if j.OpinionJob.Kind == "reaction" {
			reactions[j.OpinionJob.Number] = j
		}
	}
	var total cost
	for _, row := range jobs {
		j := row.OpinionJob
		total.add(costs[j.ID])
		switch j.Kind {
		case "opinion":
			op, err := convertOpinion(row, reactions, costs)
			if err != nil {
				return out, err
			}
			out.Opinions = append(out.Opinions, op)
		case "summary", "recommendation":
			run := gen.OpinionStrongRun{
				Kind: gen.OpinionStrongRunKind(j.Kind), State: gen.OpinionRunState(j.State), SessionId: row.SessionID,
				CostUsd: costs[j.ID].usd(),
			}
			if j.State != "succeeded" {
				run.Detail = j.FailureDetail
			}
			if j.LeftOut != nil {
				v := gen.OpinionLeftOut(*j.LeftOut)
				run.LeftOut = &v
			}
			// The summary comes first: the query orders the kinds by name.
			if j.Kind == "summary" {
				out.SummaryRuns = append([]gen.OpinionStrongRun{run}, out.SummaryRuns...)
			} else {
				out.SummaryRuns = append(out.SummaryRuns, run)
			}
		}
	}
	out.CostUsd = total.usd()
	return out, nil
}

// requester is the person who asked for a round. Nil without one.
func requester(r sqlcgen.ListOpinionRoundsOfTaskRow) *gen.User {
	id := r.OpinionRound.RequestedByUserID
	if id == nil || r.GithubLogin == nil {
		return nil
	}
	u := &gen.User{Id: *id, GithubLogin: *r.GithubLogin, Name: r.Name}
	if r.AvatarUrl != nil {
		u.AvatarUrl = *r.AvatarUrl
	}
	return u
}

func convertOpinion(row sqlcgen.ListOpinionJobsOfRoundsRow, reactions map[int32]sqlcgen.ListOpinionJobsOfRoundsRow, costs map[uuid.UUID]cost) (gen.Opinion, error) {
	j := row.OpinionJob
	out := gen.Opinion{Number: int(j.Number), State: gen.OpinionRunState(j.State), SessionId: row.SessionID}
	choice, err := workflow.ChoiceFromJSON(j.Choice)
	if err != nil {
		return out, err
	}
	if choice != nil {
		out.Run = *choice
	}
	if j.LeftOut != nil {
		v := gen.OpinionLeftOut(*j.LeftOut)
		out.LeftOut = &v
	}
	if j.State == "succeeded" {
		var result struct {
			Comment string `json:"comment"`
		}
		if err := json.Unmarshal(j.Result, &result); err != nil {
			return out, fmt.Errorf("read an opinion: %w", err)
		}
		out.Text = &result.Comment
	} else {
		out.Detail = j.FailureDetail
	}
	sum := costs[j.ID]
	if re, ok := reactions[j.Number]; ok {
		sum.add(costs[re.OpinionJob.ID])
		if re.SessionID != nil {
			out.SessionId = re.SessionID
		}
		run := gen.OpinionReactionRun{State: gen.OpinionRunState(re.OpinionJob.State)}
		if re.OpinionJob.State != "succeeded" {
			run.Detail = re.OpinionJob.FailureDetail
		}
		if re.OpinionJob.LeftOut != nil {
			v := gen.OpinionLeftOut(*re.OpinionJob.LeftOut)
			run.LeftOut = &v
		}
		out.ReactionRun = &run
	}
	out.CostUsd = sum.usd()
	return out, nil
}
