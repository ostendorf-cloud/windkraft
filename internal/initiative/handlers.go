// SPDX-License-Identifier: Elastic-2.0

// Package initiative serves the initiatives: an idea of a person that becomes
// a concept with acceptance criteria, one approval of exactly one version of
// that concept, and later tasks. This package stores the state and offers the
// operations. It does not run an agent.
package initiative

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/page"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/question"
)

// Initiative is what the delivery check sees of an initiative.
type Initiative struct {
	ID    uuid.UUID
	Title string
	// ProjectIDs are the projects of the version that is about to be approved.
	ProjectIDs []uuid.UUID
}

// DeliveryCheck checks that the delivery target of an initiative is ready. It
// runs inside approve, before the approval is stored, and refuses with an
// error whose text goes to the person.
type DeliveryCheck func(ctx context.Context, i Initiative, version int) error

// Handlers implements the initiative operations of the contract.
type Handlers struct {
	pool  *pgxpool.Pool
	bus   events.Bus
	check DeliveryCheck
}

// NewHandlers returns the handlers on a pool and the event bus.
func NewHandlers(pool *pgxpool.Pool, bus events.Bus) *Handlers {
	return &Handlers{pool: pool, bus: bus}
}

// SetDeliveryCheck sets the check of the delivery target that approve runs. Set
// it before the server starts. Without one approve skips the check.
func (h *Handlers) SetDeliveryCheck(c DeliveryCheck) { h.check = c }

// publish tells the subscribers that an initiative changed.
func (h *Handlers) publish(id uuid.UUID) {
	h.bus.Publish(events.Event{Kind: events.KindInitiative, ID: id})
}

// act runs fn in a transaction on the locked initiative, publishes the change
// after the commit and returns the initiative in the full form.
func (h *Handlers) act(ctx context.Context, id uuid.UUID, fn func(q *sqlcgen.Queries, row sqlcgen.Initiative) error) (gen.Initiative, error) {
	var out gen.Initiative
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		row, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if err := fn(q, row); err != nil {
			return err
		}
		row, err = q.GetInitiative(ctx, id)
		if err != nil {
			return fmt.Errorf("reload initiative: %w", err)
		}
		out, err = load(ctx, q, row)
		return err
	})
	if err != nil {
		return gen.Initiative{}, err
	}
	h.publish(id)
	return out, nil
}

// userOf returns the signed-in person of the request, with a session or a
// personal token.
func userOf(ctx context.Context) (uuid.UUID, error) {
	u, ok := auth.UserFrom(ctx)
	if !ok || u.ID == uuid.Nil {
		return uuid.Nil, problem.ErrUnauthenticated
	}
	return u.ID, nil
}

// ListInitiatives returns a page of initiatives, newest first.
func (h *Handlers) ListInitiatives(ctx context.Context, req gen.ListInitiativesRequestObject) (gen.ListInitiativesResponseObject, error) {
	cursor, err := page.Decode(req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	size := page.Size(req.Params.Limit)
	p := sqlcgen.ListInitiativesParams{
		States: []string{}, PageSize: page.Fetch(size), HasCursor: cursor.ID != uuid.Nil, AfterID: cursor.ID,
	}
	if req.Params.State != nil {
		for _, s := range *req.Params.State {
			p.States = append(p.States, string(s))
		}
	}
	rows, err := sqlcgen.New(h.pool).ListInitiatives(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list initiatives: %w", err)
	}
	rows, next := page.Cut(rows, size, func(r sqlcgen.Initiative) page.Cursor { return page.Cursor{ID: r.ID} })
	items := make([]gen.InitiativeSummary, 0, len(rows))
	for _, r := range rows {
		items = append(items, summary(r))
	}
	return gen.ListInitiatives200JSONResponse{Items: items, NextCursor: next}, nil
}

// CreateInitiative creates an initiative in state asking.
func (h *Handlers) CreateInitiative(ctx context.Context, req gen.CreateInitiativeRequestObject) (gen.CreateInitiativeResponseObject, error) {
	user, err := userOf(ctx)
	if err != nil {
		return nil, err
	}
	var out gen.Initiative
	var id uuid.UUID
	err = db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		row, err := Open(ctx, q, user, req.Body.Title, req.Body.Idea)
		if err != nil {
			return err
		}
		id = row.ID
		out, err = load(ctx, q, row)
		return err
	})
	if err != nil {
		return nil, err
	}
	h.publish(id)
	return gen.CreateInitiative201JSONResponse(out), nil
}

// Open inserts an initiative in state asking and queues its first turn, in the
// transaction of the caller. The caller publishes the change after the commit.
func Open(ctx context.Context, q *sqlcgen.Queries, user uuid.UUID, title, idea string) (sqlcgen.Initiative, error) {
	row, err := q.InsertInitiative(ctx, sqlcgen.InsertInitiativeParams{Title: title, Idea: idea, CreatedByUserID: user})
	if err != nil {
		return sqlcgen.Initiative{}, fmt.Errorf("insert initiative: %w", err)
	}
	if err := enqueueTurn(ctx, q, row, TriggerCreated); err != nil {
		return sqlcgen.Initiative{}, err
	}
	return row, nil
}

// GetInitiative returns one initiative.
func (h *Handlers) GetInitiative(ctx context.Context, req gen.GetInitiativeRequestObject) (gen.GetInitiativeResponseObject, error) {
	q := sqlcgen.New(h.pool)
	row, err := q.GetInitiative(ctx, req.InitiativeId)
	if db.IsNoRows(err) {
		return nil, problem.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get initiative: %w", err)
	}
	out, err := load(ctx, q, row)
	if err != nil {
		return nil, err
	}
	return gen.GetInitiative200JSONResponse(out), nil
}

// SaveInitiativeRound saves a round of questions or a concept.
func (h *Handlers) SaveInitiativeRound(ctx context.Context, req gen.SaveInitiativeRoundRequestObject) (gen.SaveInitiativeRoundResponseObject, error) {
	user, err := userOf(ctx)
	if err != nil {
		return nil, err
	}
	body := *req.Body
	if err := CheckRound(body); err != nil {
		return nil, err
	}
	out, err := h.act(ctx, req.InitiativeId, func(q *sqlcgen.Queries, row sqlcgen.Initiative) error {
		return SaveRound(ctx, q, row, &user, body)
	})
	if err != nil {
		return nil, err
	}
	return gen.SaveInitiativeRound200JSONResponse(out), nil
}

// CheckRound applies the rules of a round that need no database: exactly one
// of questions and concept, and the rules of each.
func CheckRound(body gen.SaveRound) error {
	switch {
	case body.Questions != nil && body.Concept != nil:
		return problem.Invalid(problem.Field("concept", gen.InvalidFormat))
	case body.Questions == nil && body.Concept == nil:
		return problem.Invalid(problem.Field("questions", gen.Required))
	}
	if body.Questions != nil {
		return checkQuestions(*body.Questions)
	}
	return checkConcept(*body.Concept)
}

// Lock loads the initiative with a row lock, for a caller that saves a round
// in its own transaction.
func Lock(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) (sqlcgen.Initiative, error) {
	return lock(ctx, q, id)
}

// SaveRound saves the next round of an initiative: bundled questions or a
// concept. The caller holds the lock of the row and has run CheckRound. user is
// the person behind the round, nil for an agent turn. It answers invalid_state
// for a final initiative and when the initiative holds MaxRounds rounds.
func SaveRound(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Initiative, user *uuid.UUID, body gen.SaveRound) error {
	// Every refusal comes before the first write, so a caller that goes on
	// after a refusal in the same transaction has nothing to undo.
	from, to := []State{Asking, ConceptReady}, Asking
	if body.Questions == nil {
		from, to = conceptFrom, ConceptReady
	}
	if !slices.Contains(from, State(row.State)) {
		return problem.InvalidState("The initiative is " + row.State + ", so this action is not valid")
	}
	number := int32(1)
	if last, err := q.GetLastInitiativeRound(ctx, row.ID); err == nil {
		if last.Number >= MaxRounds {
			return problem.InvalidState("The initiative holds the most rounds it may hold")
		}
		number = last.Number + 1
	} else if !db.IsNoRows(err) {
		return fmt.Errorf("load last round: %w", err)
	}
	if body.Concept != nil {
		count, err := q.CountExistingProjects(ctx, body.Concept.ProjectIds)
		if err != nil {
			return fmt.Errorf("check projects: %w", err)
		}
		if int(count) != len(body.Concept.ProjectIds) {
			return problem.Invalid(problem.Field("concept.project_ids", gen.UnknownProject))
		}
	}
	if err := transition(ctx, q, row, from, to); err != nil {
		return err
	}
	if body.Questions != nil {
		return saveQuestions(ctx, q, row.ID, number, *body.Questions)
	}
	return saveConcept(ctx, q, row, number, user, *body.Concept)
}

// checkQuestions applies the rules of a question list.
func checkQuestions(questions []gen.Question) error {
	var fields []gen.FieldError
	seen := map[string]bool{}
	for i, qu := range questions {
		if seen[qu.Id] {
			fields = append(fields, problem.Field(fmt.Sprintf("questions[%d].id", i), gen.NotUnique))
		}
		seen[qu.Id] = true
		if msg := question.CheckOptions(qu); msg != "" {
			fields = append(fields, problem.FieldWithDetail(fmt.Sprintf("questions[%d]", i), gen.InvalidFormat, msg))
		}
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}

// checkConcept applies the rules the schema cannot state.
func checkConcept(c gen.ConceptInput) error {
	seen := map[uuid.UUID]bool{}
	var fields []gen.FieldError
	for i, id := range c.ProjectIds {
		if seen[id] {
			fields = append(fields, problem.Field(fmt.Sprintf("concept.project_ids[%d]", i), gen.NotUnique))
		}
		seen[id] = true
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}

func saveQuestions(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, number int32, questions []gen.Question) error {
	roundID, err := q.InsertInitiativeRound(ctx, sqlcgen.InsertInitiativeRoundParams{InitiativeID: id, Number: number})
	if err != nil {
		return fmt.Errorf("insert round: %w", err)
	}
	p := sqlcgen.InsertInitiativeQuestionsParams{RoundID: roundID}
	for i, qu := range questions {
		p.QuestionIds = append(p.QuestionIds, qu.Id)
		p.Positions = append(p.Positions, int32(i)) //nolint:gosec // At most 20 questions.
		p.Titles = append(p.Titles, qu.Title)
		p.Bodies = append(p.Bodies, qu.Body)
		rec := ""
		if qu.Recommended != nil {
			rec = *qu.Recommended
		}
		p.Recommended = append(p.Recommended, rec)
		kind := gen.Text
		if qu.Kind != nil {
			kind = *qu.Kind
		}
		p.Kinds = append(p.Kinds, string(kind))
		options := []gen.QuestionOption{}
		if qu.Options != nil {
			options = *qu.Options
		}
		raw, err := json.Marshal(options)
		if err != nil {
			return fmt.Errorf("write options: %w", err)
		}
		p.Options = append(p.Options, raw)
		recommended := []string{}
		if qu.RecommendedOptions != nil {
			recommended = *qu.RecommendedOptions
		}
		raw, err = json.Marshal(recommended)
		if err != nil {
			return fmt.Errorf("write recommended options: %w", err)
		}
		p.RecommendedOptions = append(p.RecommendedOptions, raw)
	}
	if err := q.InsertInitiativeQuestions(ctx, p); err != nil {
		return fmt.Errorf("insert questions: %w", err)
	}
	return nil
}

func saveConcept(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.Initiative, number int32, user *uuid.UUID, c gen.ConceptInput) error {
	version := int32(1)
	if row.CurrentVersion != nil {
		version = *row.CurrentVersion + 1
	}
	hash := Hash(row.Idea, c)
	v, err := q.InsertInitiativeVersion(ctx, sqlcgen.InsertInitiativeVersionParams{
		InitiativeID: row.ID, Version: version, Concept: c.Concept,
		AcceptanceCriteria: c.AcceptanceCriteria, OutOfScope: nonNil(c.OutOfScope),
		CostText: c.CostFrame.Text, CostMaxMicros: c.CostFrame.MaxCostMicros, Sha256: hash[:],
		CreatedByUserID: user,
	})
	if err != nil {
		return fmt.Errorf("insert version: %w", err)
	}
	if err := q.InsertInitiativeVersionProjects(ctx, sqlcgen.InsertInitiativeVersionProjectsParams{VersionID: v.ID, ProjectIds: c.ProjectIds}); err != nil {
		return fmt.Errorf("insert version projects: %w", err)
	}
	if _, err := q.InsertInitiativeRound(ctx, sqlcgen.InsertInitiativeRoundParams{InitiativeID: row.ID, Number: number, VersionID: &v.ID}); err != nil {
		return fmt.Errorf("insert round: %w", err)
	}
	if err := q.SetInitiativeVersion(ctx, sqlcgen.SetInitiativeVersionParams{ID: row.ID, CurrentVersion: &version}); err != nil {
		return fmt.Errorf("set version: %w", err)
	}
	return nil
}

// AnswerInitiativeRound answers the latest round of questions. It does not
// change the state: the client of the agent saves the next round.
func (h *Handlers) AnswerInitiativeRound(ctx context.Context, req gen.AnswerInitiativeRoundRequestObject) (gen.AnswerInitiativeRoundResponseObject, error) {
	user, err := userOf(ctx)
	if err != nil {
		return nil, err
	}
	body := req.Body
	out, err := h.act(ctx, req.InitiativeId, func(q *sqlcgen.Queries, row sqlcgen.Initiative) error {
		if Final(State(row.State)) {
			return problem.InvalidState("The initiative is " + row.State + ", so this action is not valid")
		}
		last, err := q.GetLastInitiativeRound(ctx, row.ID)
		if db.IsNoRows(err) {
			return problem.Conflict("The initiative has no round to answer")
		}
		if err != nil {
			return fmt.Errorf("load last round: %w", err)
		}
		if int(last.Number) != body.Round || last.VersionID != nil || last.AnsweredAt != nil {
			return problem.Conflict("This round is not the open round of questions")
		}
		rows, err := q.ListQuestionsOfInitiativeRound(ctx, last.ID)
		if err != nil {
			return fmt.Errorf("load questions: %w", err)
		}
		stored := make([]question.Stored, 0, len(rows))
		for _, r := range rows {
			stored = append(stored, question.Stored{ID: r.QuestionID, Kind: r.Kind, Options: r.Options})
		}
		decideAll := body.DecideAllOpen != nil && *body.DecideAllOpen
		answers, fields, err := question.ValidateAnswers(stored, body.Answers, decideAll)
		if err != nil {
			return err
		}
		if len(fields) > 0 {
			return problem.Invalid(fields...)
		}
		if err := storeAnswers(ctx, q, last.ID, user, decideAll, answers); err != nil {
			return err
		}
		// The round counts as answered once every question has its answer.
		done, err := q.GetLastInitiativeRound(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("reload last round: %w", err)
		}
		if done.AnsweredAt == nil {
			return nil
		}
		return enqueueTurn(ctx, q, row, TriggerAnswered)
	})
	if err != nil {
		return nil, err
	}
	return gen.AnswerInitiativeRound200JSONResponse(out), nil
}

func storeAnswers(ctx context.Context, q *sqlcgen.Queries, roundID, user uuid.UUID, decideAll bool, answers []gen.Answer) error {
	p := sqlcgen.AnswerInitiativeQuestionsParams{RoundID: roundID}
	for _, a := range answers {
		p.QuestionIds = append(p.QuestionIds, a.QuestionId)
		text := ""
		if a.Answer != nil {
			text = *a.Answer
		}
		p.Answers = append(p.Answers, text)
		selected := []string{}
		if a.Selected != nil {
			selected = *a.Selected
		}
		raw, err := json.Marshal(selected)
		if err != nil {
			return fmt.Errorf("write selected: %w", err)
		}
		p.Selected = append(p.Selected, raw)
		p.DecideYourself = append(p.DecideYourself, a.DecideYourself != nil && *a.DecideYourself)
	}
	if err := q.AnswerInitiativeQuestions(ctx, p); err != nil {
		return fmt.Errorf("store answers: %w", err)
	}
	if err := q.AnswerInitiativeRound(ctx, sqlcgen.AnswerInitiativeRoundParams{ID: roundID, DecideAllOpen: decideAll, AnsweredByUserID: &user}); err != nil {
		return fmt.Errorf("close round: %w", err)
	}
	return nil
}

// ApproveInitiative approves exactly one version of the concept. Only a
// session may do it: the token of a person, the token of a run and a client of
// an agent cannot.
func (h *Handlers) ApproveInitiative(ctx context.Context, req gen.ApproveInitiativeRequestObject) (gen.ApproveInitiativeResponseObject, error) {
	user, err := auth.SessionUser(ctx)
	if err != nil {
		return nil, err
	}
	body := req.Body
	out, err := h.act(ctx, req.InitiativeId, func(q *sqlcgen.Queries, row sqlcgen.Initiative) error {
		if err := transition(ctx, q, row, []State{ConceptReady}, Approved); err != nil {
			return err
		}
		if row.CurrentVersion == nil || int(*row.CurrentVersion) != body.Version {
			return problem.Conflict("The concept changed: approve the latest version")
		}
		v, err := q.GetLatestInitiativeVersion(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("load version: %w", err)
		}
		want, err := hex.DecodeString(body.Sha256)
		if err != nil || !bytes.Equal(want, v.Sha256) {
			return problem.Conflict("The hash does not match the version")
		}
		if h.check != nil {
			projects, err := q.ListInitiativeVersionProjects(ctx, []uuid.UUID{v.ID})
			if err != nil {
				return fmt.Errorf("load projects: %w", err)
			}
			ids := make([]uuid.UUID, 0, len(projects))
			for _, p := range projects {
				ids = append(ids, p.ProjectID)
			}
			if err := h.check(ctx, Initiative{ID: row.ID, Title: row.Title, ProjectIDs: ids}, body.Version); err != nil {
				e := problem.InvalidState("The delivery target is not ready")
				e.Detail = err.Error()
				return e
			}
		}
		version := v.Version
		if err := q.SetInitiativeApproval(ctx, sqlcgen.SetInitiativeApprovalParams{
			ID: row.ID, ApprovedVersion: &version, ApprovedSha256: v.Sha256, ApprovedByUserID: &user.ID,
		}); err != nil {
			return fmt.Errorf("store approval: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.ApproveInitiative200JSONResponse(out), nil
}

// RequestInitiativeChanges sends a concept back to the questions with a comment.
func (h *Handlers) RequestInitiativeChanges(ctx context.Context, req gen.RequestInitiativeChangesRequestObject) (gen.RequestInitiativeChangesResponseObject, error) {
	if _, err := userOf(ctx); err != nil {
		return nil, err
	}
	body := req.Body
	out, err := h.act(ctx, req.InitiativeId, func(q *sqlcgen.Queries, row sqlcgen.Initiative) error {
		if err := transition(ctx, q, row, []State{ConceptReady}, Asking); err != nil {
			return err
		}
		if row.CurrentVersion == nil || int(*row.CurrentVersion) != body.Version {
			return problem.Conflict("The concept changed: comment on the latest version")
		}
		last, err := q.GetLastInitiativeRound(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("load last round: %w", err)
		}
		comment := body.Comment
		if err := q.SetInitiativeChangeRequest(ctx, sqlcgen.SetInitiativeChangeRequestParams{ID: last.ID, ChangeRequest: &comment}); err != nil {
			return fmt.Errorf("store change request: %w", err)
		}
		return enqueueTurn(ctx, q, row, TriggerChangesRequested)
	})
	if err != nil {
		return nil, err
	}
	return gen.RequestInitiativeChanges200JSONResponse(out), nil
}

// CancelInitiative cancels an initiative that is not final.
func (h *Handlers) CancelInitiative(ctx context.Context, req gen.CancelInitiativeRequestObject) (gen.CancelInitiativeResponseObject, error) {
	if _, err := userOf(ctx); err != nil {
		return nil, err
	}
	out, err := h.act(ctx, req.InitiativeId, func(q *sqlcgen.Queries, row sqlcgen.Initiative) error {
		return transition(ctx, q, row, cancelFrom, Canceled)
	})
	if err != nil {
		return nil, err
	}
	return gen.CancelInitiative200JSONResponse(out), nil
}

var cancelFrom = []State{Asking, ConceptReady, Approved, Building, WaitingForOwner}

// Transition moves an initiative for the system: the steps that start the work,
// wait for the owner, finish or fail. No route offers it. It answers
// invalid_state for a move a person makes or that the table does not list.
func (h *Handlers) Transition(ctx context.Context, id uuid.UUID, to State) error {
	_, err := h.act(ctx, id, func(q *sqlcgen.Queries, row sqlcgen.Initiative) error {
		from := State(row.State)
		if !SystemMoveAllowed(from, to) {
			return problem.InvalidState("The system may not move an initiative from " + row.State + " to " + string(to))
		}
		return transition(ctx, q, row, []State{from}, to)
	})
	return err
}
