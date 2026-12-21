// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// unknownOutcomeDetail says which outcome a result named and which the step
// takes, so a person sees what went wrong without the result file. The outcome
// is text of an agent: it is quoted and cut.
func unknownOutcomeDetail(outcome string, step gen.Step) string {
	const limit = 40
	if r := []rune(outcome); len(r) > limit {
		outcome = string(r[:limit]) + "..."
	}
	keys := make([]string, 0, len(step.Outcomes)+1)
	for _, o := range step.Outcomes {
		keys = append(keys, o.Key)
	}
	keys = append(keys, workflow.BlockedOutcome)
	return fmt.Sprintf("The outcome %q is not an outcome of the step %q. It takes: %s.", outcome, step.Key, strings.Join(keys, ", "))
}

// checkResult checks a parsed result against the step and the project: the
// outcome must be an outcome of the step or blocked, and a pull request must
// be one of the repository of the project.
func checkResult(res gen.AgentResult, step gen.Step, task sqlcgen.Task, q *sqlcgen.Queries, ctx context.Context) error { //nolint:revive // The query comes with the context in this order for the caller.
	if res.Outcome != workflow.BlockedOutcome && !hasOutcome(step, res.Outcome) {
		return &errInvalidResult{unknownOutcomeDetail(res.Outcome, step)}
	}
	if res.Outcome == workflow.BlockedOutcome || res.PullRequestUrl == nil {
		return nil
	}
	project, err := q.GetProject(ctx, task.ProjectID)
	if err != nil {
		return fmt.Errorf("load project: %w", err)
	}
	if !PullRequestBelongs(*res.PullRequestUrl, project.RepositoryUrl) {
		return &errInvalidResult{"The pull request is not a pull request of the repository of the project."}
	}
	return nil
}

// applyResult applies a valid result of an agent step: the description, the
// kept questions and the pull request, the new tasks and the suggestions, and
// the move of the task. A blocked result carries only its comment.
func (r *ReportsHandler) applyResult(ctx context.Context, tx *Tx, row sqlcgen.Task, snap Task, steps []gen.Step, step gen.Step, runID uuid.UUID, res gen.AgentResult) error {
	q := tx.Queries()
	cmd := Command{Kind: CmdOutcome, Outcome: res.Outcome, Comment: res.Comment, RunID: &runID}

	if res.Outcome != workflow.BlockedOutcome {
		if res.PullRequestUrl != nil {
			// Stored in its canonical form, built from the parsed parts.
			if pr, err := ParsePullRequestURL(*res.PullRequestUrl); err == nil {
				u := pr.URL()
				cmd.PullRequestURL = &u
			}
		}
		if res.Questions != nil {
			cmd.Questions = *res.Questions
		}
		if res.Description != nil && *res.Description != "" {
			if err := q.UpdateTaskFields(ctx, sqlcgen.UpdateTaskFieldsParams{
				ID: row.ID, Title: row.Title, Description: *res.Description, Priority: row.Priority, AskLevel: row.AskLevel,
			}); err != nil {
				return fmt.Errorf("replace description: %w", err)
			}
		}
		if err := r.createWork(ctx, tx, row, step, res); err != nil {
			return err
		}
	}
	return r.move(ctx, tx, row, snap, steps, cmd)
}

// createWork creates the tasks and the suggestions of a result. A step with
// the result schema judgment creates none.
func (r *ReportsHandler) createWork(ctx context.Context, tx *Tx, parent sqlcgen.Task, step gen.Step, res gen.AgentResult) error {
	newTasks, suggestions := 0, 0
	if res.NewTasks != nil {
		newTasks = len(*res.NewTasks)
	}
	if res.Suggestions != nil {
		suggestions = len(*res.Suggestions)
	}
	if newTasks+suggestions == 0 {
		return nil
	}
	q := tx.Queries()
	if resultSchemaOf(step) == gen.Judgment {
		return r.note(ctx, tx, parent, step, CodeWorkIgnored, "The result named new tasks or suggestions. A step with the result schema judgment cannot create work, so they were ignored.")
	}

	if res.NewTasks != nil {
		for _, n := range *res.NewTasks {
			priority := string(gen.Normal)
			if n.Priority != nil {
				priority = string(*n.Priority)
			}
			desc := ""
			if n.Description != nil {
				desc = *n.Description
			}
			created, err := r.createAgentTask(ctx, tx, parent.ProjectID, parent.ID, n.Title, desc, priority, nil)
			if err != nil {
				return err
			}
			if err := r.note(ctx, tx, parent, step, CodeTaskCreated, fmt.Sprintf("#%d: %s", created.Number, n.Title)); err != nil {
				return err
			}
		}
	}

	if res.Suggestions == nil {
		return nil
	}
	settings, err := q.GetSettingsRow(ctx)
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}
	for _, sg := range *res.Suggestions {
		target := string(sg.Target)
		var projectID *uuid.UUID
		switch sg.Target {
		case gen.Tool:
			projectID = settings.SuggestionProjectTool
		case gen.Prompt:
			projectID = settings.SuggestionProjectPrompt
		case gen.Skill:
			projectID = settings.SuggestionProjectSkill
		}
		if projectID != nil {
			project, err := q.GetProject(ctx, *projectID)
			if err != nil && !db.IsNoRows(err) {
				return fmt.Errorf("load suggestion project: %w", err)
			}
			if err == nil && !project.Archived {
				created, err := r.createAgentTask(ctx, tx, project.ID, parent.ID, sg.Title, sg.Description, string(gen.Normal), &target)
				if err != nil {
					return err
				}
				if err := r.note(ctx, tx, parent, step, CodeSuggestionTask, fmt.Sprintf("%s: #%d in %s: %s", target, created.Number, project.Name, sg.Title)); err != nil {
					return err
				}
				continue
			}
		}
		// Without a project for the target the suggestion stays a comment.
		body := fmt.Sprintf("%s: %s\n\n%s", target, sg.Title, sg.Description)
		if err := r.note(ctx, tx, parent, step, CodeSuggestionNote, body); err != nil {
			return err
		}
	}
	return nil
}

// note writes a system comment on a task.
func (r *ReportsHandler) note(ctx context.Context, tx *Tx, task sqlcgen.Task, step gen.Step, code, body string) error {
	key, name := step.Key, step.Name
	c, err := tx.Queries().InsertComment(ctx, sqlcgen.InsertCommentParams{
		TaskID: task.ID, Kind: "system", Code: &code, StepKey: &key, StepName: &name, Body: bound(strings.TrimSpace(body)),
	})
	if err != nil {
		return fmt.Errorf("insert note: %w", err)
	}
	pid, tid := task.ProjectID, task.ID
	tx.Publish(events.Event{Kind: events.KindComment, ID: c.ID, TaskID: &tid, ProjectID: &pid})
	return nil
}

// createAgentTask creates a task of an agent in a project. It starts in the
// backlog unless the workflow of the project has a triage approval.
func (r *ReportsHandler) createAgentTask(ctx context.Context, tx *Tx, project, parent uuid.UUID, title, description, priority string, target *string) (sqlcgen.Task, error) {
	q := tx.Queries()
	// The share lock keeps the project from being archived while the task is made.
	if _, err := q.GetProjectForShareTask(ctx, project); err != nil {
		return sqlcgen.Task{}, fmt.Errorf("lock project: %w", err)
	}
	p, err := q.GetProject(ctx, project)
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("load project: %w", err)
	}
	wf, err := q.GetWorkflow(ctx, p.WorkflowID)
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("load workflow: %w", err)
	}
	steps, err := workflow.Load(wf.Document)
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("load workflow %s: %w", wf.ID, err)
	}
	row, err := q.InsertTask(ctx, sqlcgen.InsertTaskParams{
		ProjectID: project, Title: title, Description: description, Priority: priority,
		State: InitialState(CreatorAgent, "", steps), CreatedBy: CreatorAgent,
		ParentTaskID: &parent, SuggestionTarget: target,
	})
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("insert task: %w", err)
	}
	tx.TaskCreated(row)
	return row, nil
}
