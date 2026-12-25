// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"math"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/release"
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
	case engine.WakeFreeSlots:
		return detail + ` See "Backlog you may start".`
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
	in := brief.OrchestratorInput{Input: newInput(rows), Now: g.svc.Now()}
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
			return engine.TurnPlan{Stage: gen.StageSort, Take: taken, Brief: func(access bool) (string, error) {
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
	return engine.TurnPlan{Stage: gen.StageDecide, Take: taken, Brief: func(access bool) (string, error) {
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
	projects, err := q.ListProjectsForLookup(ctx)
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	for _, p := range projects {
		in.Projects = append(in.Projects, brief.ProjectRef{ID: p.ID.String(), Name: p.Name, RepositoryURL: p.RepositoryUrl})
	}
	return nil
}

// targetName says which project or runner an action is about, or nothing.
func targetName(project, runner *string) string {
	switch {
	case project != nil:
		return " for project " + *project
	case runner != nil:
		return " for runner " + *runner
	}
	return ""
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

// startableBacklog reads the backlog the orchestrator may start, for the keys
// that are not never.
func startableBacklog(ctx context.Context, q *sqlcgen.Queries) (brief.Backlog, error) {
	stored, err := storedAuthority(ctx, q)
	if err != nil {
		return brief.Backlog{}, err
	}
	own, others := modeOf(gen.KeyTasks, stored), modeOf(gen.KeyStartOthers, stored)
	out := brief.Backlog{Tasks: string(own), StartOthers: string(others)}
	rows, err := q.ListStartableBacklog(ctx, sqlcgen.ListStartableBacklogParams{
		Own: own != gen.AuthorityNever, Others: others != gen.AuthorityNever,
		AfterPlace: -2, AfterID: uuid.Nil, PageSize: math.MaxInt32,
	})
	if err != nil {
		return brief.Backlog{}, fmt.Errorf("list the backlog: %w", err)
	}
	for _, r := range rows {
		out.List = append(out.List, brief.BacklogTask{Number: r.Number, ID: r.ID, Title: r.Title})
	}
	return out, nil
}

// maxBriefRunners bounds the runners a brief reads. The part is cut far before.
const maxBriefRunners = 200

// briefRunners reads the runners as the brief lists them.
func (g *Gate) briefRunners(ctx context.Context, q *sqlcgen.Queries) (brief.Runners, error) {
	stored, err := storedAuthority(ctx, q)
	if err != nil {
		return brief.Runners{}, err
	}
	out := brief.Runners{
		Server:   g.svc.Release(),
		Projects: string(modeOf(gen.KeyProjects, stored)), Modes: string(modeOf(gen.KeyRunners, stored)),
	}
	rows, err := q.ListBriefRunners(ctx, maxBriefRunners)
	if err != nil {
		return out, fmt.Errorf("list the runners: %w", err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	capacities, err := q.ListRunnerCapacities(ctx, ids)
	if err != nil {
		return out, fmt.Errorf("list runner capacities: %w", err)
	}
	work, err := q.CountLiveWorkByRunner(ctx, ids)
	if err != nil {
		return out, fmt.Errorf("count the live work of runners: %w", err)
	}
	for _, r := range rows {
		state := brief.RunnerState{ID: r.ID, Name: r.Name, Enabled: r.Enabled, Managed: r.Managed, OperationRuns: r.OperationRuns}
		if r.Version != nil {
			state.Version = *r.Version
			// A server or runner that is no release is not marked.
			behind, err := release.Higher(out.Server, state.Version)
			state.Behind = err == nil && behind
		}
		for _, w := range work {
			if w.ID == r.ID {
				state.Runs, state.Checks = int(w.LiveRuns), int(w.LiveChecks)
			}
		}
		for _, c := range capacities {
			if c.RunnerID != r.ID {
				continue
			}
			slots := brief.RunnerSlots{AgentType: c.AgentType, Slots: int(c.Slots)}
			if c.Account != nil {
				slots.Account = *c.Account
			}
			state.Capacity = append(state.Capacity, slots)
		}
		out.List = append(out.List, state)
	}
	return out, nil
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
		text := fmt.Sprintf("#%d", h.Number)
		if h.InBacklog {
			text += " in the backlog"
		}
		if !h.ByOrchestrator {
			text += ", held by a person"
		}
		in.Holds = append(in.Holds, brief.OpenItem{Text: text + ": " + h.Reason})
	}
	if in.Backlog, err = startableBacklog(ctx, q); err != nil {
		return err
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
		text += targetName(r.ProjectName, r.RunnerName)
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
		text += targetName(p.ProjectName, p.RunnerName)
		in.Proposals = append(in.Proposals, brief.OpenItem{Text: text + " waits for a person: " + p.Reason})
	}
	if in.Models, err = opinionModels(ctx, q); err != nil {
		return err
	}
	if in.Runners, err = g.briefRunners(ctx, q); err != nil {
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
