// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

const (
	// eventPage is how many open events a turn looks at. What is beyond goes
	// into the next one.
	eventPage = 500
	// recentPage is how many past messages may go into a brief.
	recentPage = 60
	// stateTasks is how many open tasks the state may list.
	stateTasks = 400
)

// event is one row of the events a turn reads.
type event = sqlcgen.ListOpenEventsRow

func (g *Gate) events(ctx context.Context, q *sqlcgen.Queries, turn *sqlcgen.OrchestratorTurn) ([]event, error) {
	if turn == nil {
		rows, err := q.ListOpenEvents(ctx, eventPage)
		if err != nil {
			return nil, fmt.Errorf("list the events: %w", err)
		}
		return rows, nil
	}
	rows, err := q.ListEventsOfTurn(ctx, &turn.ID)
	if err != nil {
		return nil, fmt.Errorf("list the events of the turn: %w", err)
	}
	out := make([]event, len(rows))
	for i, r := range rows {
		out[i] = event(r)
	}
	return out, nil
}

// eventLine says what happened, for an event that is no message.
func eventLine(e event) string {
	task := ""
	if e.TaskNumber != nil && e.TaskTitle != nil {
		task = fmt.Sprintf("#%d %s", *e.TaskNumber, *e.TaskTitle)
		if e.TaskID != nil {
			task += " (task " + e.TaskID.String() + ")"
		}
	}
	detail := ""
	if e.Detail != nil {
		detail = *e.Detail
	}
	switch e.Kind {
	case engine.WakeTaskWaiting:
		return "Waits for an answer: " + task
	case engine.WakeTaskAttention:
		return "Needs attention: " + task
	case engine.WakeTaskDone:
		return "Done: " + task
	case engine.WakeTaskCanceled:
		return "A person canceled: " + task
	case engine.WakeRunSlow:
		return "A run takes unusually long, " + detail + ": " + task
	case engine.WakeTime:
		return "The time you set is reached: " + detail
	case engine.WakeFallback:
		return "Items wait with you for more than 30 minutes without an action. Look at GET /v1/inbox."
	case engine.WakeReleaseDone, engine.WakeReleaseHeld, engine.WakeReleasePublished:
		if e.ProjectID != nil {
			return "Project " + e.ProjectID.String() + ": " + detail
		}
	case engine.WakeRoundEnded:
		return "A round of opinions ended: " + task
	case engine.WakePersonDecided:
		if task != "" {
			return detail + " " + task
		}
	}
	return detail
}

// restOf names where all of a cut line of an event can be read.
func restOf(e event) string {
	switch {
	case e.EntryID != nil:
		return "GET /v1/orchestrator/log, entry " + e.EntryID.String()
	case e.ProjectID != nil && e.Release != nil:
		return "GET /v1/projects/" + e.ProjectID.String() + "/releases/" + *e.Release
	}
	return "GET /v1/orchestrator/messages"
}

// input turns the events of a turn into its new input, each message with its
// files.
func (g *Gate) input(ctx context.Context, q *sqlcgen.Queries, rows []event) ([]brief.NewInput, error) {
	ids := []uuid.UUID{}
	for _, e := range rows {
		if e.MessageID != nil {
			ids = append(ids, *e.MessageID)
		}
	}
	files, err := briefFiles(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := newInput(rows)
	for i := range out {
		if out[i].MessageID != nil {
			out[i].Files = files[*out[i].MessageID]
		}
	}
	return out, nil
}

// briefFiles lists the files of each message as a brief names them.
func briefFiles(ctx context.Context, q *sqlcgen.Queries, ids []uuid.UUID) (map[uuid.UUID][]brief.File, error) {
	rows, err := filesOfMessages(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]brief.File{}
	for message, files := range rows {
		for _, f := range files {
			file := brief.File{ID: f.ID, Name: f.Name, MediaType: f.MediaType, Size: f.Size}
			if f.RemovedReason != nil {
				file.Removed = *f.RemovedReason
			}
			out[message] = append(out[message], file)
		}
	}
	return out, nil
}

// runFiles are the files a start of the turn carries: those of the messages it
// takes that still have content.
func runFiles(input []brief.NewInput, taken []uuid.UUID) []engine.RunFile {
	var out []engine.RunFile
	for _, in := range input {
		if !slices.Contains(taken, in.Event) {
			continue
		}
		for _, f := range in.Files {
			if f.Removed == "" {
				out = append(out, engine.RunFile{ID: f.ID, MediaType: f.MediaType, Size: f.Size})
			}
		}
	}
	return out
}

func newInput(rows []event) []brief.NewInput {
	out := make([]brief.NewInput, 0, len(rows))
	for _, e := range rows {
		in := brief.NewInput{Event: e.ID}
		switch {
		case e.MessageID != nil && e.MessageBody != nil:
			in.MessageID, in.Corrects, in.Text = e.MessageID, e.CorrectsID, *e.MessageBody
			if e.MessageLogin != nil {
				in.Author = *e.MessageLogin
			}
			if e.Detail != nil {
				in.Author += ", " + *e.Detail
			}
		default:
			in.Text = eventLine(e)
			in.Rest = restOf(e)
		}
		out = append(out, in)
	}
	return out
}

// Plan implements engine.Turns.
func (g *Gate) Plan(ctx context.Context, q *sqlcgen.Queries, turn *sqlcgen.OrchestratorTurn) (engine.TurnPlan, error) {
	rows, err := g.events(ctx, q, turn)
	if err != nil {
		return engine.TurnPlan{}, err
	}
	// The small model sorts a turn with nothing but new messages of people.
	sort := turn == nil || turn.Stage == string(gen.StageSort)
	for _, e := range rows {
		sort = sort && e.Kind == engine.WakeMessage && e.CorrectsID == nil && e.MessageID != nil && e.Detail == nil
	}
	input, err := g.input(ctx, q, rows)
	if err != nil {
		return engine.TurnPlan{}, err
	}
	// The small model gets no files.
	for _, i := range input {
		sort = sort && len(i.Files) == 0
	}
	in := brief.OrchestratorInput{Input: input, Now: g.svc.Now()}
	if err := g.endedRounds(ctx, q, rows, in.Input); err != nil {
		return engine.TurnPlan{}, err
	}
	if turn != nil && turn.FailureDetail != nil && turn.Attempts > 0 {
		in.Failure = *turn.FailureDetail
	}
	if err := g.shared(ctx, q, rows, &in); err != nil {
		return engine.TurnPlan{}, err
	}
	if sort {
		_, taken, ok, err := brief.BuildSortStage(in, true)
		if err != nil {
			return engine.TurnPlan{}, err
		}
		if ok {
			return engine.TurnPlan{Stage: gen.StageSort, Take: taken, Brief: func(access, _ bool) (string, error) {
				out, _, _, err := brief.BuildSortStage(in, access)
				return out, err
			}}, nil
		}
	}
	id := uuid.Nil
	if turn != nil {
		id = turn.ID
	}
	if err := g.state(ctx, q, id, &in); err != nil {
		return engine.TurnPlan{}, err
	}
	if err := g.records(ctx, q, rows, &in); err != nil {
		return engine.TurnPlan{}, err
	}
	_, taken, err := brief.BuildDecide(in, true)
	if err != nil {
		return engine.TurnPlan{}, err
	}
	return engine.TurnPlan{Stage: gen.StageDecide, Take: taken, Files: runFiles(in.Input, taken), Brief: func(access, localFiles bool) (string, error) {
		in := in
		in.LocalFiles = localFiles
		out, _, err := brief.BuildDecide(in, access)
		return out, err
	}}, nil
}

// shared reads what both stages get: the rules, the last messages and the
// projects.
func (g *Gate) shared(ctx context.Context, q *sqlcgen.Queries, rows []event, in *brief.OrchestratorInput) error {
	rules, err := q.ListOrchestratorRules(ctx)
	if err != nil {
		return fmt.Errorf("list the rules: %w", err)
	}
	for _, r := range rules {
		if r.Enabled {
			in.Rules = append(in.Rules, brief.OwnerRule{Text: r.Text, ProjectID: r.ProjectID})
		}
	}
	skip := []uuid.UUID{}
	for _, e := range rows {
		if e.MessageID != nil {
			skip = append(skip, *e.MessageID)
		}
	}
	msgs, err := q.ListRecentOrchestratorMessages(ctx, sqlcgen.ListRecentOrchestratorMessagesParams{SkipIds: skip, PageSize: recentPage})
	if err != nil {
		return fmt.Errorf("list the last messages: %w", err)
	}
	for _, m := range msgs {
		author := "orchestrator"
		if m.GithubLogin != nil {
			author = *m.GithubLogin
		}
		in.Recent = append(in.Recent, brief.PastMessage{ID: m.ID, Author: author, At: m.CreatedAt, Body: m.Body})
	}
	ids := make([]uuid.UUID, len(in.Recent))
	for i, m := range in.Recent {
		ids[i] = m.ID
	}
	files, err := briefFiles(ctx, q, ids)
	if err != nil {
		return err
	}
	for i := range in.Recent {
		in.Recent[i].Files = files[in.Recent[i].ID]
	}
	projects, err := q.ListProjectsForLookup(ctx)
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	for _, p := range projects {
		in.Projects = append(in.Projects, brief.ProjectRef{ID: p.ID.String(), Name: p.Name, RepositoryURL: p.RepositoryUrl})
	}
	return nil
}

// askedLevel is the level an action asked for, or empty.
func askedLevel(a gen.OrchestratorTurnAction) string {
	if a.Operation != opPassOnTask && a.Operation != opSetTaskLevel {
		return ""
	}
	body, _ := a.Body.(map[string]any)
	level, _ := body["level"].(string)
	return level
}

// state reads what only the strong model gets: the open tasks, the open items
// and the notes.
func (g *Gate) state(ctx context.Context, q *sqlcgen.Queries, turnID uuid.UUID, in *brief.OrchestratorInput) error {
	tasks, err := q.ListStateTasks(ctx, stateTasks)
	if err != nil {
		return fmt.Errorf("list the open tasks: %w", err)
	}
	for _, t := range tasks {
		status := t.State
		if t.StepKey != nil && t.StepStatus != nil {
			status += " " + *t.StepKey + " " + *t.StepStatus
		}
		if t.AttentionReason != nil && t.State == engine.StateNeedsAttention {
			status += " " + *t.AttentionReason
		}
		level := ""
		if t.State == engine.StateNeedsAttention || (t.StepStatus != nil && *t.StepStatus == engine.StatusWaitingForPerson) {
			status += ", waits for " + t.AttentionAudience
			if t.AttentionLevel != nil && t.AttentionAudience == string(gen.AttentionAudiencePerson) {
				level = *t.AttentionLevel
			}
		}
		if t.TargetRelease != nil {
			status += ", release " + *t.TargetRelease
		}
		in.Tasks = append(in.Tasks, brief.StateTask{Number: t.Number, Title: t.Title, Status: status, Level: level})
	}
	total, err := q.CountOpenStateTasks(ctx)
	if err != nil {
		return fmt.Errorf("count the open tasks: %w", err)
	}
	in.TaskTotal = int(total)

	questions, err := q.ListOpenQuestions(ctx)
	if err != nil {
		return fmt.Errorf("list the open questions: %w", err)
	}
	for _, o := range questions {
		in.Questions = append(in.Questions, brief.OpenItem{ID: o.ID.String(), Text: o.Kind + " " + o.Title})
	}
	times, err := q.ListOpenTimes(ctx)
	if err != nil {
		return fmt.Errorf("list the times: %w", err)
	}
	for _, t := range times {
		in.Times = append(in.Times, brief.OpenItem{ID: t.ID.String(), Text: t.At.UTC().Format("2006-01-02T15:04Z") + " " + t.Note})
	}
	holds, err := q.ListBriefHolds(ctx)
	if err != nil {
		return fmt.Errorf("list the holds: %w", err)
	}
	for _, h := range holds {
		in.Holds = append(in.Holds, brief.OpenItem{Text: fmt.Sprintf("#%d %s", h.Number, h.Reason)})
	}
	refused, err := q.ListRefusedActions(ctx, turnID)
	if err != nil {
		return fmt.Errorf("list the refused actions: %w", err)
	}
	for _, r := range refused {
		var a gen.OrchestratorTurnAction
		if err := json.Unmarshal(r.Action, &a); err != nil {
			return fmt.Errorf("read a stored action: %w", err)
		}
		state, detail := r.State, r.Detail
		if r.EntryState != nil && *r.EntryState != string(gen.EntryDone) {
			state = *r.EntryState
			if r.EntryDetail != nil {
				detail = r.EntryDetail
			}
		}
		text := a.Operation
		if r.TaskNumber != nil {
			text += fmt.Sprintf(" #%d", *r.TaskNumber)
		}
		if level := askedLevel(a); level != "" {
			text += " with level " + level
		}
		text += " was " + state
		if detail != nil {
			text += ": " + *detail
		}
		in.Refused = append(in.Refused, brief.OpenItem{Text: text})
	}
	proposals, err := q.ListBriefProposals(ctx)
	if err != nil {
		return fmt.Errorf("list the proposals: %w", err)
	}
	for _, p := range proposals {
		text := p.Operation
		if p.TaskNumber != nil {
			text += fmt.Sprintf(" #%d", *p.TaskNumber)
		}
		in.Proposals = append(in.Proposals, brief.OpenItem{Text: text + " waits for a person: " + p.Reason})
	}
	if in.Models, err = opinionModels(ctx, q); err != nil {
		return err
	}
	raw, err := q.GetNotesBefore(ctx)
	if err != nil && !db.IsNoRows(err) {
		return fmt.Errorf("read the notes: %w", err)
	}
	notes, err := decodeNotes(raw)
	if err != nil {
		return err
	}
	in.Notes = renderNotes(notes)
	return nil
}
