// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"context"
	"embed"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// The prompts of the default workflow are Markdown files, so a person can
// read them. A prompt is the file of its step plus the shared sections.
//
//go:embed defaults/*.md
var promptFiles embed.FS

// DefaultWorkflowName is the name of the workflow created at first start.
const DefaultWorkflowName = "Default"

// WaitForMergeWorkflowName is the name of the second workflow created at first
// start: the default, but a person merges the pull request.
const WaitForMergeWorkflowName = "Wait for merge"

// waitForMergeTimeoutSeconds is the longest wait a check allows, 7 days. A
// person takes longer than the default timeout of a check.
const waitForMergeTimeoutSeconds = 604800

// DefaultProfiles are the agent profiles created at first start.
var DefaultProfiles = []gen.AgentProfileWrite{
	{Name: "claude-sonnet", AgentType: gen.Claude, Model: "sonnet"},
	{Name: "claude-opus", AgentType: gen.Claude, Model: "opus"},
}

func prompt(file string, extra ...string) (string, error) {
	var parts []string
	for _, name := range append([]string{file}, extra...) {
		data, err := promptFiles.ReadFile("defaults/" + name + ".md")
		if err != nil {
			return "", fmt.Errorf("read prompt %s: %w", name, err)
		}
		parts = append(parts, strings.TrimSpace(string(data))+"\n")
	}
	return strings.TrimSpace(strings.Join(parts, "\n")), nil
}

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

// buildSteps returns the steps that both built-in workflows share, then last.
func buildSteps(last gen.Step) ([]gen.Step, error) {
	yes := true
	visits := func(n int) *int { return &n }
	var promptErr error
	text := func(file string, extra ...string) string {
		t, err := prompt(file, extra...)
		if err != nil && promptErr == nil {
			promptErr = err
		}
		return t
	}
	// Reading the repositories of the other projects is harmless, so every
	// agent step but the one that opens the pull request gets it.
	agent := func(key, name, profile, prompt string, outcomes ...gen.Outcome) gen.Step {
		return gen.Step{Key: key, Name: name, Type: gen.StepTypeAgent, Outcomes: outcomes, Agent: &gen.AgentStep{
			AgentProfile: profile, Prompt: prompt, ReadOtherRepositories: &yes,
		}}
	}
	to := func(key, target string) gen.Outcome { return gen.Outcome{Key: key, To: target} }

	// The triage steps cannot create work, so their prompts name no tasks and no suggestions.
	triage := agent("triage", "Triage", "claude-sonnet", text("triage", "common"), to("judged", "next"))
	triage.SkipForUserTasks = &yes
	approval := gen.Step{
		Key: "triage_approval", Name: "Triage approval", Type: gen.StepTypeHuman, SkipForUserTasks: &yes,
		Human: &gen.HumanStep{
			Kind:        gen.Approval,
			Instruction: ptr("Read the judgment of the agent. Approve the task to let it run, or reject it with a reason to cancel it."),
		},
		Outcomes: []gen.Outcome{to("approve", "next"), to("reject", "canceled")},
	}

	work := func(file string, extra ...string) string {
		return text(file, append([]string{"common", "suggestions"}, extra...)...)
	}
	// The steps that change the repository or its pull request write: one live
	// run of such a step runs per repository.
	writes := func(s gen.Step) gen.Step {
		s.Agent.Writes = &yes
		return s
	}
	implement := writes(agent("implement", "Implement", "claude-sonnet", work("implement", "conventions"), to("implemented", "next")))
	review := agent("review", "Review", "claude-opus", work("review", "conventions"), to("approved", "next"), to("changes_requested", "implement"))
	review = writes(review)
	review.MaxVisits = visits(5)
	review.Agent.Independent = &yes
	security := agent("security", "Security", "claude-opus", work("security", "conventions"), to("approved", "next"), to("changes_requested", "implement"))
	security = writes(security)
	security.MaxVisits = visits(3)
	security.Agent.Independent = &yes

	// The step opens the pull request of its own branch and reads no other repository.
	openPR := agent("open_pr", "Open PR", "claude-sonnet", work("open_pr"), to("opened", "next"), to("needs_work", "implement"))
	openPR.Agent.ReadOtherRepositories = nil
	openPR = writes(openPR)

	all := []gen.Step{
		triage,
		approval,
		agent("research", "Research", "claude-sonnet", work("research"), to("questions", "answers"), to("no_questions", "plan")),
		{
			Key: "answers", Name: "Answers", Type: gen.StepTypeHuman,
			Human: &gen.HumanStep{
				Kind:                 gen.Answers,
				Instruction:          ptr("Answer the questions of the agent. The recommended answer is filled in or selected: change it where you disagree."),
				SkipWithoutQuestions: &yes,
			},
			Outcomes: []gen.Outcome{to("answered", "next")},
		},
		agent("plan", "Plan", "claude-opus", work("plan"), to("planned", "next")),
		{
			Key: "plan_approval", Name: "Plan approval", Type: gen.StepTypeHuman,
			Human: &gen.HumanStep{
				Kind:        gen.Approval,
				Instruction: ptr("Read the plan in the description. Approve it to let the agent implement it, or reject it with a comment to get a new plan."),
			},
			Outcomes: []gen.Outcome{to("approve", "next"), to("reject", "plan")},
		},
		{Key: "ready", Name: "Ready", Type: gen.StepTypeQueue, Outcomes: []gen.Outcome{to("ready", "next")}},
		implement,
		review,
		security,
		openPR,
		{
			Key: "ci", Name: "CI", Type: gen.StepTypeCheck, Check: &gen.CheckStep{Action: gen.WaitForCi},
			Outcomes: []gen.Outcome{to("ok", "next"), to("failed", "implement")},
		},
		last,
	}
	return all, promptErr
}

func ptr[T any](v T) *T { return &v }

// IndependentProfile is the profile the review and the security check list
// after claude-opus, so another model family can take them.
const IndependentProfile = "codex"

// listIndependentProfiles gives the independent steps the list
// [claude-opus, codex], keeping only the profiles that exist. With one profile
// left the step keeps the single field.
func listIndependentProfiles(steps []gen.Step, exists func(string) bool) []gen.Step {
	out := slices.Clone(steps)
	for i := range out {
		a := out[i].Agent
		if out[i].Type != gen.StepTypeAgent || a == nil || a.Independent == nil || !*a.Independent {
			continue
		}
		var list []string
		for _, name := range []string{a.AgentProfile, IndependentProfile} {
			if exists(name) {
				list = append(list, name)
			}
		}
		if len(list) < 2 || list[0] != a.AgentProfile {
			continue
		}
		copied := *a
		copied.AgentProfiles = &list
		out[i].Agent = &copied
	}
	return out
}

// EnsureDefaults creates the default agent profiles and the default workflows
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
		for _, p := range DefaultProfiles {
			if err := q.CreateAgentProfileIfAbsent(ctx, sqlcgen.CreateAgentProfileIfAbsentParams{
				Name: p.Name, AgentType: string(p.AgentType), Model: p.Model, Arguments: []string{},
			}); err != nil {
				return fmt.Errorf("create agent profile %s: %w", p.Name, err)
			}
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
			existing, err := q.ExistingAgentProfileNames(ctx, []string{IndependentProfile, "claude-opus"})
			if err != nil {
				return fmt.Errorf("look up agent profiles: %w", err)
			}
			steps := Normalize(listIndependentProfiles(defaults, func(name string) bool { return slices.Contains(existing, name) }))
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
		logger.InfoContext(ctx, "created the default workflows and agent profiles")
		return nil
	})
}
