// SPDX-License-Identifier: Elastic-2.0

package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

const (
	// plannedOutcome is the outcome with which a Plan step hands its plan over.
	plannedOutcome = "planned"
	// changesRequestedOutcome is the outcome with which a step that judges a
	// change sends it back.
	changesRequestedOutcome = "changes_requested"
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
	if res.Outcome == workflow.BlockedOutcome || (res.PullRequestUrl == nil && res.Branch == nil) {
		return nil
	}
	project, err := q.GetProject(ctx, task.ProjectID)
	if err != nil {
		return fmt.Errorf("load project: %w", err)
	}
	if res.Branch != nil {
		if detail := checkBranch(*res.Branch, project.DefaultBranch); detail != "" {
			return &errInvalidResult{detail}
		}
	}
	if res.PullRequestUrl != nil && !PullRequestBelongs(*res.PullRequestUrl, project.RepositoryUrl) {
		return &errInvalidResult{"The pull request is not a pull request of the repository of the project."}
	}
	return nil
}

// checkBranch says why a branch name of a result is not allowed, or returns an
// empty text. The name is text of an agent: it is quoted and cut.
func checkBranch(name, defaultBranch string) string {
	shown := name
	if r := []rune(shown); len(r) > 80 {
		shown = string(r[:80]) + "..."
	}
	switch {
	case strings.HasPrefix(name, "windkraft/"):
		return fmt.Sprintf("The branch %q is not allowed: the prefix windkraft/ belongs to the server.", shown)
	case name == defaultBranch:
		return fmt.Sprintf("The branch %q is the default branch of the project.", shown)
	case !wire.NamedTaskBranch(name):
		return fmt.Sprintf("The branch %q is not a name of the form <type>/<slug> with a type of %s, a slug of lower case letters, digits and single hyphens, and at most %d characters.",
			shown, strings.Join(wire.TaskBranchTypes, ", "), wire.MaxTaskBranch)
	}
	return ""
}

// checkPlanBranch refuses a plan that leaves the task without a speaking
// branch name: the outcome is planned, the result has no branch, the task still
// has a windkraft/ name and that branch is not pushed. raw is the result as the
// agent wrote it: a field that looks like a misspelled branch is named, never
// its value.
func checkPlanBranch(res gen.AgentResult, raw, branch string, pushed bool) error {
	if res.Outcome != plannedOutcome || res.Branch != nil || pushed || !strings.HasPrefix(branch, "windkraft/") {
		return nil
	}
	detail := "The outcome planned needs the field branch, a name for the branch of the task of the form <type>/<slug>, for example feat/cursor-pagination."
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err == nil {
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			if strings.Contains(strings.ToLower(name), "branch") {
				if r := []rune(name); len(r) > 40 {
					name = string(r[:40]) + "..."
				}
				detail += fmt.Sprintf(" The result has the field %q instead, which the server does not read.", name)
				break
			}
		}
	}
	return &errInvalidResult{detail + " Write the whole result again with it."}
}

// checkReturnReason refuses a changes_requested that sends the task back to an
// earlier step and names no return_reason. A result that only fills the file of
// a run that could not finish names none. It does not judge the comment.
func checkReturnReason(res gen.AgentResult, steps []gen.Step, step gen.Step) error {
	if res.Outcome != changesRequestedOutcome || res.ReturnReason != nil {
		return nil
	}
	if _, back := EarlierTarget(steps, step.Key, res.Outcome); !back {
		return nil
	}
	return &errInvalidResult{`The outcome changes_requested needs the field return_reason: "finding" when something must change, and the comment names it, ` +
		`or "conflict" when the return only asks for a rebase onto the default branch or for a conflict with it to be resolved. ` +
		`When the step could not finish and has no finding, end with blocked instead and say in the comment what is open. Write the whole result again.`}
}

// chooseBranch names the branch of a task after the proposal of an agent. When
// another task of the project has the name, it adds a dash and four random
// hexadecimal characters.
func chooseBranch(ctx context.Context, q *sqlcgen.Queries, task sqlcgen.Task, proposal string) (string, error) {
	project, err := q.GetProject(ctx, task.ProjectID)
	if err != nil {
		return "", fmt.Errorf("read project for branch: %w", err)
	}
	name := proposal
	for range 5 {
		taken, err := q.TaskBranchTaken(ctx, sqlcgen.TaskBranchTakenParams{ProjectID: task.ProjectID, Branch: name, ExceptID: task.ID})
		if err != nil {
			return "", fmt.Errorf("look up the branch name: %w", err)
		}
		if !taken && name != project.DefaultBranch && wire.NamedTaskBranch(name) {
			return name, nil
		}
		var b [2]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "", fmt.Errorf("random branch suffix: %w", err)
		}
		const suffix = 5 // a dash and four characters
		base := proposal
		if len(base) > wire.MaxTaskBranch-suffix {
			base = strings.TrimRight(base[:wire.MaxTaskBranch-suffix], "-")
		}
		name = base + "-" + hex.EncodeToString(b[:])
	}
	return "", errors.New("no free branch name found")
}

// applyResult applies a valid result of an agent step: the description, the
// kept questions and the pull request, the new tasks and the suggestions, and
// the move of the task. A blocked result carries only its comment.
func (r *ReportsHandler) applyResult(ctx context.Context, tx *Tx, row sqlcgen.Task, snap Task, steps []gen.Step, step gen.Step, runID uuid.UUID, pushed bool, seen reviewedState, res gen.AgentResult, original *sqlcgen.Task) error {
	q := tx.Queries()
	cmd := Command{
		Kind: CmdOutcome, Outcome: res.Outcome, Comment: res.Comment, RunID: &runID,
		DiffIdentity: seen.identity, ChangeIdentity: seen.change, PushedCommit: seen.commit,
	}

	if res.Outcome != workflow.BlockedOutcome {
		if res.ReturnReason != nil {
			cmd.ReturnReason = string(*res.ReturnReason)
		}
		if res.Branch != nil && *res.Branch != row.Branch {
			if err := r.nameBranch(ctx, tx, row, step, pushed, *res.Branch); err != nil {
				return err
			}
		}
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
				LimitCostMicros: row.LimitCostMicros, LimitRuns: row.LimitRuns, LimitRunSeconds: row.LimitRunSeconds, LimitTokens: row.LimitTokens,
			}); err != nil {
				return fmt.Errorf("replace description: %w", err)
			}
		}
		var reports []gen.TaskReport
		if res.Reports != nil && resultSchemaOf(step) != gen.Judgment {
			reports = *res.Reports
		}
		if len(reports) > 0 {
			// Before the dependencies: the two locks keep one order.
			if err := q.LockReports(ctx); err != nil {
				return fmt.Errorf("lock the reports: %w", err)
			}
		}
		if err := r.createWork(ctx, tx, row, step, res); err != nil {
			return err
		}
		if err := r.reportAgain(ctx, tx, row, step, reports); err != nil {
			return err
		}
		if own := wantedByNumber(res.BlockedBy); len(own) > 0 {
			// Every result schema may link: a link is no new work.
			if err := r.linkOfAgent(ctx, tx, row, step, own); err != nil {
				return err
			}
			// The move of the task below must see the new links.
			open, err := q.ListOpenDependencies(ctx, row.ID)
			if err != nil {
				return fmt.Errorf("load dependencies: %w", err)
			}
			snap.Dependencies = nil
			for _, d := range open {
				snap.Dependencies = append(snap.Dependencies, Dependency{ID: d.ID, Number: d.Number, State: d.State})
			}
		}
		if original != nil {
			why, err := keptOpen(ctx, q, row, cmd.PullRequestURL, pushed)
			if err != nil {
				return err
			}
			if why != "" {
				cmd.FollowNext = true
				if err := r.note(ctx, tx, row, step, CodeDuplicateNotClosed, withFacts(reference(*original), why)); err != nil {
					return err
				}
			} else {
				cmd.CancelReason = string(gen.CancelReasonDuplicate)
				if err := r.closeAsDuplicate(ctx, tx, row, *original, step, factsOf(*res.DuplicateOf)); err != nil {
					return err
				}
			}
		}
	}
	return r.move(ctx, tx, row, snap, steps, cmd)
}

// nameBranch gives the task the branch an agent proposed, as long as the
// branch is not on the remote. Afterwards the proposal is ignored and a note on
// the task says so.
func (r *ReportsHandler) nameBranch(ctx context.Context, tx *Tx, row sqlcgen.Task, step gen.Step, pushed bool, proposal string) error {
	q := tx.Queries()
	if row.PushConfirmedRun != nil || row.PushConfirmedCommit != nil || row.PullRequestUrl != nil {
		return r.note(ctx, tx, row, step, CodeBranchKept, fmt.Sprintf("The branch %s has a pending push or a pull request. It keeps its name.", row.Branch))
	}
	if pushed {
		return r.note(ctx, tx, row, step, CodeBranchKept,
			fmt.Sprintf("The result proposed the branch %s. The branch %s is on the remote already, so it keeps its name.", proposal, row.Branch))
	}
	name, err := chooseBranch(ctx, q, row, proposal)
	if err != nil {
		return err
	}
	changed, err := q.SetTaskBranch(ctx, sqlcgen.SetTaskBranchParams{ID: row.ID, Branch: name})
	if err != nil {
		return fmt.Errorf("set the branch: %w", err)
	}
	if changed == 0 {
		return nil
	}
	pid, tid := row.ProjectID, row.ID
	tx.Publish(events.Event{Kind: events.KindTask, ID: tid, TaskID: &tid, ProjectID: &pid})
	return r.note(ctx, tx, row, step, CodeBranchNamed, name)
}

// createWork creates the tasks and the suggestions of a result. A step with
// the result schema judgment creates none.
func (r *ReportsHandler) createWork(ctx context.Context, tx *Tx, parent sqlcgen.Task, step gen.Step, res gen.AgentResult) error {
	newTasks, suggestions, reports := 0, 0, 0
	if res.Reports != nil {
		reports = len(*res.Reports)
	}
	if res.NewTasks != nil {
		newTasks = len(*res.NewTasks)
	}
	if res.Suggestions != nil {
		suggestions = len(*res.Suggestions)
	}
	q := tx.Queries()
	if resultSchemaOf(step) == gen.Judgment {
		if newTasks+suggestions+reports == 0 {
			return nil
		}
		return r.note(ctx, tx, parent, step, CodeWorkIgnored, "The result named new tasks, suggestions or reports. A step with the result schema judgment cannot create work, so they were ignored.")
	}
	if newTasks+suggestions == 0 {
		return nil
	}

	// The tasks of this result are not compared with each other: the parts of a
	// split have similar titles.
	var made []uuid.UUID
	if outcomeTo(step, res.Outcome) == "done" {
		// The parent ends with this result, so it is no open duplicate of its parts.
		made = append(made, parent.ID)
	}
	create := func(project uuid.UUID, title, description, priority string, target *string) (sqlcgen.Task, error) {
		like, err := LikelyDuplicate(ctx, q, title, project, made...)
		if err != nil {
			return sqlcgen.Task{}, err
		}
		created, err := r.createAgentTask(ctx, tx, project, parent.ID, title, description, priority, target)
		if err != nil {
			return sqlcgen.Task{}, err
		}
		made = append(made, created.ID)
		if like != nil {
			// The run has ended and gets no answer, so the person reads it on the new task.
			if err := r.note(ctx, tx, created, step, CodeLikelyDuplicate, fmt.Sprintf("#%d: %s", like.Number, like.Title)); err != nil {
				return sqlcgen.Task{}, err
			}
		}
		return created, nil
	}

	if res.NewTasks != nil {
		var all []sqlcgen.Task
		for _, n := range *res.NewTasks {
			priority := string(gen.PriorityNormal)
			if n.Priority != nil {
				priority = string(*n.Priority)
			}
			desc := ""
			if n.Description != nil {
				desc = *n.Description
			}
			projectID, label := parent.ProjectID, ""
			if n.Project != nil && strings.TrimSpace(*n.Project) != "" {
				url := strings.TrimSpace(*n.Project)
				project, err := q.GetProjectByRepositoryURL(ctx, sqlcgen.GetProjectByRepositoryURLParams{Url: url, Own: parent.ProjectID})
				if err != nil {
					if !db.IsNoRows(err) {
						return fmt.Errorf("find project of new task: %w", err)
					}
					body := fmt.Sprintf("%s: %s\n\n%s", url, n.Title, desc)
					if err := r.note(ctx, tx, parent, step, CodeTaskNotCreated, body); err != nil {
						return err
					}
					// The empty entry keeps the positions of blocked_by_new.
					all = append(all, sqlcgen.Task{})
					continue
				}
				if project.ID != parent.ProjectID {
					projectID, label = project.ID, " in "+project.Name
				}
			}
			created, err := create(projectID, n.Title, desc, priority, nil)
			if err != nil {
				return err
			}
			if err := r.note(ctx, tx, parent, step, CodeTaskCreated, fmt.Sprintf("#%d%s: %s", created.Number, label, n.Title)); err != nil {
				return err
			}
			all = append(all, created)
		}
		if err := r.linkNewTasks(ctx, tx, step, *res.NewTasks, all); err != nil {
			return err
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
				created, err := create(project.ID, sg.Title, sg.Description, string(gen.PriorityNormal), &target)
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
	// The task is new, so it takes the newest revision.
	version, err := workflow.Newest(ctx, q, p.WorkflowID)
	if err != nil {
		return sqlcgen.Task{}, err
	}
	steps := version.Steps
	row, err := q.InsertTask(ctx, sqlcgen.InsertTaskParams{
		ProjectID: project, Title: title, Description: description, Priority: priority,
		State: InitialState(CreatorAgent, "", steps), CreatedBy: CreatorAgent,
		ParentTaskID: &parent, SuggestionTarget: target,
	})
	if err != nil {
		return sqlcgen.Task{}, fmt.Errorf("insert task: %w", err)
	}
	if err := tx.RecordStay(ctx, row.ID); err != nil {
		return sqlcgen.Task{}, err
	}
	tx.TaskCreated(row)
	return row, nil
}

// checkPublicationURL handles an agent's opened result without a URL. An
// invalidated approval returns to review before a pull request is needed.
func checkPublicationURL(task Task, steps []gen.Step, step gen.Step, identity string) error {
	d := decision{t: task, steps: steps, c: Command{DiffIdentity: identity}}
	if i, ok := d.currentStep(); ok {
		if _, again := d.outdatedApproval(i, outcomeTo(step, "opened")); again {
			return nil
		}
	}
	return &errInvalidResult{"An agent must return the URL of the opened pull request."}
}
