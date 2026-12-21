// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// defaultAgentTimeout is the timeout of an agent step that names none.
const defaultAgentTimeout = 3600

// startChoice is what the scheduler chose for a run: the profile of the step,
// and the account and its model family, which the run records.
type startChoice struct {
	profile string
	account string
	family  string
}

// startRun starts a run for a waiting task on a runner: it creates or resumes
// the session of task and step, inserts the run with the next attempt, binds
// the task to the runner, writes the brief and, after the commit, sends the
// start frame. When the runner cannot be reached the task waits again and the
// failed start counts no failure.
func (s *Service) startRun(ctx context.Context, taskID, runnerID uuid.UUID, step gen.Step, choice startChoice) error {
	var start RunStart
	var runID uuid.UUID
	var madeBinding bool
	err := s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		row, snap, steps, err := tx.Snapshot(ctx, taskID, true)
		if err != nil {
			return err
		}
		if row.State != StateActive || row.StepStatus == nil || *row.StepStatus != StatusWaiting || row.StepKey == nil || *row.StepKey != step.Key {
			return errSkip // The task moved on while the tick ran.
		}
		madeBinding = row.RunnerID == nil
		startedAt := s.now()
		source, err := skillsSourceOf(ctx, q, row, step)
		if err != nil {
			return err
		}
		profile, err := q.GetAgentProfileByName(ctx, choice.profile)
		if db.IsNoRows(err) {
			return &errProfileMissing{name: choice.profile}
		}
		if err != nil {
			return fmt.Errorf("load agent profile %s: %w", choice.profile, err)
		}

		session, err := q.GetAliveSession(ctx, sqlcgen.GetAliveSessionParams{TaskID: &taskID, StepKey: step.Key})
		if err == nil && (session.RunnerID != runnerID || session.AgentProfile != profile.Name) {
			// The session lives on another runner, so its workspace is not here, or it
			// belongs to another profile, which cannot continue it.
			if err := q.EndSession(ctx, session.ID); err != nil {
				return fmt.Errorf("end session: %w", err)
			}
			err = pgx.ErrNoRows
		}
		var sessionID uuid.UUID
		existing := false
		switch {
		case err == nil:
			sessionID, existing = session.ID, true
		case db.IsNoRows(err):
			sessionID, err = q.InsertSession(ctx, sqlcgen.InsertSessionParams{
				TaskID: &taskID, StepKey: step.Key, StepName: step.Name, RunnerID: runnerID,
				AgentProfile: profile.Name, AgentType: profile.AgentType, Model: profile.Model, Arguments: profile.Arguments,
			})
			if err != nil {
				return fmt.Errorf("insert session: %w", err)
			}
			tx.Publish(events.Event{Kind: events.KindSession, ID: sessionID, TaskID: &taskID, ProjectID: &row.ProjectID})
		default:
			return fmt.Errorf("load session: %w", err)
		}
		model, agentType, args := profile.Model, profile.AgentType, profile.Arguments
		if existing {
			// A session keeps the model and the arguments it started with.
			model, agentType, args = session.Model, session.AgentType, session.Arguments
		}

		next, err := q.NextAttempt(ctx, sessionID)
		if err != nil {
			return fmt.Errorf("next attempt: %w", err)
		}
		account, family := choice.account, choice.family
		runID, err = q.InsertRun(ctx, sqlcgen.InsertRunParams{SessionID: sessionID, Attempt: next.Attempt, Account: &account, Family: &family, SkillsRepositoryUrl: &source.RepositoryURL})
		if err != nil {
			return fmt.Errorf("insert run: %w", err)
		}

		readToken := ""
		if access, err := q.GetRunnerReadAccess(ctx, runnerID); err != nil {
			return fmt.Errorf("load read access of the runner: %w", err)
		} else if access {
			tok, hash, err := token.GenerateRead()
			if err != nil {
				return fmt.Errorf("make read token: %w", err)
			}
			if err := q.SetRunReadToken(ctx, sqlcgen.SetRunReadTokenParams{RunID: runID, Hash: hash}); err != nil {
				return fmt.Errorf("store read token: %w", err)
			}
			readToken = tok
		}

		if _, err := tx.TransitionFrom(ctx, row, snap, steps, Command{Kind: CmdRunStarting, RunID: &runID, RunnerID: &runnerID}); err != nil {
			return err
		}
		tx.Publish(events.Event{Kind: events.KindRun, ID: runID, TaskID: &taskID, ProjectID: &row.ProjectID})

		project, err := q.GetProject(ctx, row.ProjectID)
		if err != nil {
			return fmt.Errorf("load project: %w", err)
		}
		var readonly []ReadonlyRepository
		if step.Agent.ReadOtherRepositories != nil && *step.Agent.ReadOtherRepositories {
			others, err := q.ListReadonlyRepositories(ctx, project.RepositoryUrl)
			if err != nil {
				return fmt.Errorf("list repositories to read: %w", err)
			}
			for _, o := range others {
				readonly = append(readonly, ReadonlyRepository{URL: o.RepositoryUrl, DefaultBranch: o.DefaultBranch})
			}
		}
		text, err := s.buildBrief(ctx, q, row, project.DefaultBranch, readonly, step, steps, next.Runs > 0)
		if err != nil {
			return err
		}
		timeout := defaultAgentTimeout
		if step.Agent.TimeoutSeconds != nil {
			timeout = *step.Agent.TimeoutSeconds
		}
		if s.observer != nil && row.StepEnteredAt != nil {
			wait := max(startedAt.Sub(*row.StepEnteredAt), 0)
			obs := s.observer
			tx.After(func(context.Context) { obs.RunStarted(agentType, wait) })
		}
		start = RunStart{
			RunID: runID, SessionID: sessionID, TaskID: taskID, TaskNumber: row.Number, Branch: row.Branch, BranchPushed: row.BranchPushed, StepKey: step.Key,
			Resume: next.Runs > 0, RepositoryURL: project.RepositoryUrl, DefaultBranch: project.DefaultBranch,
			AgentType: agentType, Model: model, Arguments: args, Brief: text, TimeoutSeconds: timeout,
			Cols: terminalCols, Rows: terminalRows, ReadonlyRepositories: readonly, ReadToken: readToken, Skills: source,
		}
		return nil
	})
	if err == errSkip { //nolint:errorlint // The sentinel is returned as it is.
		return nil
	}
	var missing *errProfileMissing
	if errors.As(err, &missing) {
		return s.profileMissing(ctx, taskID, missing.name)
	}
	if errors.Is(err, errNoSkillsSource) {
		return s.noSkillsSource(ctx, taskID)
	}
	if err != nil {
		return err
	}

	if s.hub == nil {
		return s.runNotSent(ctx, taskID, runID, madeBinding, "No runner hub is connected.")
	}
	if err := s.hub.StartRun(ctx, runnerID, start); err != nil {
		return s.runNotSent(ctx, taskID, runID, madeBinding, err.Error())
	}
	return nil
}

// errProfileMissing stops the transaction of a start: the step names an agent
// profile that does not exist.
type errProfileMissing struct{ name string }

func (e *errProfileMissing) Error() string { return "agent profile " + e.name + " does not exist" }

// errNoSkillsSource stops the transaction of a start: no skills repository is
// set, so the run would have no rules.
var errNoSkillsSource = errors.New("no skills repository is set")

// NoSkillsRepositoryDetail is what a task shows when its run cannot start
// because the installation has no skills repository.
const NoSkillsRepositoryDetail = "No skills repository is set. An administrator sets it in Settings."

// skillsSourceOf returns the skills repository and the pin of a run: the
// installation sets both, and the task may replace the pin.
func skillsSourceOf(ctx context.Context, q *sqlcgen.Queries, task sqlcgen.Task, step gen.Step) (SkillsSource, error) {
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return SkillsSource{}, fmt.Errorf("load settings: %w", err)
	}
	ref := settings.SkillsRef
	if task.SkillsRef != nil && *task.SkillsRef != "" {
		ref = *task.SkillsRef
	}
	if settings.SkillsRepositoryUrl == "" || ref == "" {
		return SkillsSource{}, errNoSkillsSource
	}
	names := []string{}
	if step.Agent.Skills != nil {
		names = append(names, *step.Agent.Skills...)
	}
	return SkillsSource{RepositoryURL: settings.SkillsRepositoryUrl, Ref: ref, Names: names}, nil
}

// noSkillsSource moves a task whose run cannot start for lack of a skills
// repository to attention.
func (s *Service) noSkillsSource(ctx context.Context, taskID uuid.UUID) error {
	_, err := s.Apply(ctx, taskID, Command{Kind: CmdAttention, Reason: ReasonStepMissing, Detail: NoSkillsRepositoryDetail})
	if err != nil && !isInvalidState(err) {
		return fmt.Errorf("move task %s: %w", taskID, err)
	}
	return nil
}

// errSkip stops a transaction without an error: there is nothing to do.
var errSkip = fmt.Errorf("skip")

// runNotSent undoes a run whose start frame could not be sent: the run is lost
// and the task waits again. No failure is counted.
//
// When the start made the binding of the task to the runner, the binding is
// undone, and a session no run of which started is ended, so the next start may
// choose another runner.
func (s *Service) runNotSent(ctx context.Context, taskID, runID uuid.UUID, unbind bool, detail string) error {
	s.logger.WarnContext(ctx, "start frame not sent", "task_id", taskID, "run_id", runID, "error", detail)
	return s.Do(ctx, func(tx *Tx) error {
		q := tx.Queries()
		d := "The start frame could not be sent."
		if err := tx.endRun(ctx, sqlcgen.EndRunParams{ID: runID, State: "lost", FailureDetail: &d}); err != nil {
			return err
		}
		if unbind {
			if err := q.EndSessionOfRunIfUnstarted(ctx, runID); err != nil {
				return fmt.Errorf("end session: %w", err)
			}
		}
		row, snap, steps, err := tx.Snapshot(ctx, taskID, true)
		if err != nil {
			return err
		}
		_, err = tx.TransitionFrom(ctx, row, snap, steps, Command{Kind: CmdRunNotStarted, RunID: &runID, Unbind: unbind})
		if isInvalidState(err) {
			return nil
		}
		return err
	})
}

// buildBrief writes the brief of a run from the task, its comments and the step.
func (s *Service) buildBrief(ctx context.Context, q *sqlcgen.Queries, task sqlcgen.Task, defaultBranch string, readonly []ReadonlyRepository, step gen.Step, steps []gen.Step, resume bool) (string, error) {
	rows, err := q.ListRecentComments(ctx, task.ID)
	if err != nil {
		return "", fmt.Errorf("list comments: %w", err)
	}
	comments := commentsOf(rows)

	in := brief.Input{
		StepName: step.Name, StepKey: step.Key, Instruction: instructionOf(step), Outcomes: outcomesOf(steps, step),
		TaskNumber: task.Number, Branch: task.Branch, Title: task.Title, Description: task.Description, AskLevel: task.AskLevel,
		CreatedByAgent: task.CreatedBy == CreatorAgent, Comments: comments,
		DefaultBranch: defaultBranch, PullRequestURL: deref(task.PullRequestUrl),
		ResultSchema: string(resultSchemaOf(step)), Resume: resume,
	}
	if ret, ok := returnOf(comments, steps, step.Key); ok {
		in.Return = &brief.ReturnReason{
			StepName: ret.From.Name, Outcome: ret.Comment.Outcome, Body: ret.Comment.Body, At: ret.Comment.At, Repeated: ret.Repeated,
		}
		if ret.FromType == gen.StepTypeCheck {
			in.Return.PullRequestURL = in.PullRequestURL
		}
	}
	for _, r := range readonly {
		in.ReadonlyRepositories = append(in.ReadonlyRepositories, r.URL)
	}
	if task.SuggestionTarget != nil {
		in.SuggestionTarget = *task.SuggestionTarget
	}
	if task.ParentTaskID != nil {
		if parent, err := q.GetTaskNumber(ctx, *task.ParentTaskID); err == nil {
			in.ParentNumber = parent.Number
		} else if !db.IsNoRows(err) {
			return "", fmt.Errorf("load parent task: %w", err)
		}
	}
	return brief.Build(in)
}

// commentsOf converts the rows of the comments of a task to the comments of a brief.
func commentsOf(rows []sqlcgen.ListRecentCommentsRow) []brief.Comment {
	comments := make([]brief.Comment, 0, len(rows))
	for _, r := range rows {
		c := brief.Comment{Kind: r.Kind, Body: r.Body, At: r.CreatedAt}
		if r.Code != nil {
			c.Code = *r.Code
		}
		if r.StepKey != nil {
			c.StepKey = *r.StepKey
		}
		if r.UserLogin != nil {
			c.User = *r.UserLogin
		}
		if r.StepName != nil {
			c.StepName = *r.StepName
		}
		if r.Outcome != nil {
			c.Outcome = *r.Outcome
		}
		comments = append(comments, c)
	}
	return comments
}

// outcomesOf lists the outcomes of a step with the place each one leads to.
func outcomesOf(steps []gen.Step, step gen.Step) []brief.Outcome {
	idx := 0
	for i, s := range steps {
		if s.Key == step.Key {
			idx = i
		}
	}
	out := make([]brief.Outcome, 0, len(step.Outcomes))
	for _, o := range step.Outcomes {
		leads := "the next step"
		switch o.To {
		case "next":
			if idx+1 < len(steps) {
				leads = "the step " + steps[idx+1].Name
			} else {
				leads = "done"
			}
		case "done":
			leads = "done"
		case "canceled":
			leads = "canceled"
		default:
			for _, s := range steps {
				if s.Key == o.To {
					leads = "the step " + s.Name
				}
			}
		}
		out = append(out, brief.Outcome{Key: o.Key, Leads: leads})
	}
	return out
}

// instructionOf returns the own instruction of an agent step, or "".
func instructionOf(step gen.Step) string {
	if step.Agent == nil || step.Agent.Instruction == nil {
		return ""
	}
	return strings.TrimSpace(*step.Agent.Instruction)
}

// resultSchemaOf returns the result schema of an agent step. A step that names
// none returns work.
func resultSchemaOf(step gen.Step) gen.ResultSchema {
	if step.Agent == nil || step.Agent.ResultSchema == nil {
		return gen.Work
	}
	return *step.Agent.ResultSchema
}
