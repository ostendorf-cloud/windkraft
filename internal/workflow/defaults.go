// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// DefaultWorkflowName is the name of the workflow created at first start.
const DefaultWorkflowName = "Default"

// WaitForMergeWorkflowName is the name of the second workflow created at first
// start: the default, but a person merges the pull request.
const WaitForMergeWorkflowName = "Wait for merge"

// waitForMergeTimeoutSeconds is the longest wait a check allows, 7 days. A
// person takes longer than the default timeout of a check.
const waitForMergeTimeoutSeconds = 604800

// DefaultSteps returns the steps of the default workflow.
func DefaultSteps() ([]gen.Step, error) {
	return buildSteps(gen.Step{
		Key: "merge", Name: "Merge", Type: gen.StepTypeCheck, Check: &gen.CheckStep{Action: gen.MergePullRequest},
		Outcomes: []gen.Outcome{{Key: "ok", To: "next"}, {Key: "failed", To: "implement"}},
	})
}

// WaitForMergeSteps returns the steps of the workflow that waits for a person
// to merge the pull request. It is the default but for the last step. A pull
// request closed without a merge is a decision of the person, so it cancels
// the task.
func WaitForMergeSteps() ([]gen.Step, error) {
	timeout := waitForMergeTimeoutSeconds
	return buildSteps(gen.Step{
		Key: "wait_for_merge", Name: "Wait for merge", Type: gen.StepTypeCheck,
		Check:    &gen.CheckStep{Action: gen.WaitForMerge, TimeoutSeconds: &timeout},
		Outcomes: []gen.Outcome{{Key: "ok", To: "next"}, {Key: "failed", To: "canceled"}},
	})
}

// DefaultSkill returns the name of the skill that holds the rules of a default
// step: windkraft- and the key of the step, with a dash in place of an
// underscore.
func DefaultSkill(key string) gen.SkillName {
	return "windkraft-" + strings.ReplaceAll(key, "_", "-")
}

// buildSteps returns the steps that both built-in workflows share, then last.
func buildSteps(last gen.Step) ([]gen.Step, error) {
	yes := true
	visits := func(n int) *int { return &n }
	// The rules of a step are the skill of its name in the skills repository
	// of the installation. Reading the repositories of the other projects is
	// harmless, so every agent step but the one that opens the pull request
	// gets it.
	//
	// No step names a provider, an account or a model: the built-in workflows
	// run on whatever is signed in, and the default of the installation or a
	// choice of the step narrows that.
	agent := func(key, name string, outcomes ...gen.Outcome) gen.Step {
		skills := []gen.SkillName{DefaultSkill(key)}
		schema := gen.Work
		return gen.Step{Key: key, Name: name, Type: gen.StepTypeAgent, Outcomes: outcomes, Agent: &gen.AgentStep{
			Skills: &skills, ResultSchema: &schema, ReadOtherRepositories: &yes,
		}}
	}
	to := func(key, target string) gen.Outcome { return gen.Outcome{Key: key, To: target} }

	// The triage step cannot create work, so its result is a judgment.
	triage := agent("triage", "Triage", to("judged", "next"))
	judgment := gen.Judgment
	triage.Agent.ResultSchema = &judgment
	triage.SkipForUserTasks = &yes
	approval := gen.Step{
		Key: "triage_approval", Name: "Triage approval", Type: gen.StepTypeHuman, SkipForUserTasks: &yes,
		Human: &gen.HumanStep{
			Kind:        gen.Approval,
			Instruction: ptr("Read the judgment of the agent. Approve the task to let it run, or reject it with a reason to cancel it."),
		},
		Outcomes: []gen.Outcome{to("approve", "next"), to("reject", "canceled")},
	}

	review := agent("review", "Review", to("approved", "next"), to("changes_requested", "implement"))
	review.MaxVisits = visits(5)
	review.Agent.Independent = &yes
	security := agent("security", "Security", to("approved", "next"), to("changes_requested", "implement"))
	security.MaxVisits = visits(3)
	security.Agent.Independent = &yes

	// The step opens the pull request of its own branch and reads no other repository.
	openPR := agent("open_pr", "Open PR", to("opened", "next"), to("needs_work", "implement"))
	openPR.Agent.ReadOtherRepositories = nil

	all := []gen.Step{
		triage,
		approval,
		agent("research", "Research", to("questions", "answers"), to("no_questions", "plan")),
		{
			Key: "answers", Name: "Answers", Type: gen.StepTypeHuman,
			Human: &gen.HumanStep{
				Kind:                 gen.Answers,
				Instruction:          ptr("Answer the questions of the agent. The recommended answer is filled in or selected: change it where you disagree."),
				SkipWithoutQuestions: &yes,
			},
			Outcomes: []gen.Outcome{to("answered", "next")},
		},
		agent("plan", "Plan", to("planned", "next")),
		{
			Key: "plan_approval", Name: "Plan approval", Type: gen.StepTypeHuman,
			Human: &gen.HumanStep{
				Kind:        gen.Approval,
				Instruction: ptr("Read the plan in the description. Approve it to let the agent implement it, or reject it with a comment to get a new plan."),
			},
			Outcomes: []gen.Outcome{to("approve", "next"), to("reject", "plan")},
		},
		{Key: "ready", Name: "Ready", Type: gen.StepTypeQueue, Outcomes: []gen.Outcome{to("ready", "next")}},
		agent("implement", "Implement", to("implemented", "next")),
		review,
		security,
		openPR,
		{
			Key: "ci", Name: "CI", Type: gen.StepTypeCheck, Check: &gen.CheckStep{Action: gen.WaitForCi},
			Outcomes: []gen.Outcome{to("ok", "next"), to("failed", "implement")},
		},
		last,
	}
	return all, nil
}

func ptr[T any](v T) *T { return &v }

// EnsureDefaults creates the default workflows
// when no workflow exists. It runs at every start and changes nothing once a
// workflow exists, so a person can edit or delete the defaults.
func EnsureDefaults(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
	return db.InTx(ctx, pool, func(q *sqlcgen.Queries) error {
		// One start at a time creates the defaults.
		if err := q.LockDefaults(ctx); err != nil {
			return fmt.Errorf("lock the defaults: %w", err)
		}
		count, err := q.CountWorkflows(ctx)
		if err != nil {
			return fmt.Errorf("count workflows: %w", err)
		}
		if count > 0 {
			return nil
		}
		for _, w := range []struct {
			name  string
			steps func() ([]gen.Step, error)
		}{
			{DefaultWorkflowName, DefaultSteps},
			{WaitForMergeWorkflowName, WaitForMergeSteps},
		} {
			defaults, err := w.steps()
			if err != nil {
				return err
			}
			steps := Normalize(defaults)
			if err := check(ctx, q, steps); err != nil {
				return fmt.Errorf("the workflow %s is invalid: %w", w.name, err)
			}
			raw, err := Marshal(steps)
			if err != nil {
				return err
			}
			if _, err := q.CreateWorkflow(ctx, sqlcgen.CreateWorkflowParams{Name: w.name, Document: raw}); err != nil {
				return fmt.Errorf("create workflow %s: %w", w.name, err)
			}
		}
		logger.InfoContext(ctx, "created the default workflows")
		return nil
	})
}
