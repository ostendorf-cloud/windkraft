// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

type (
	opinionRunsSetIn struct {
		Models *[]runChoiceIn `json:"models" jsonschema:"2 to 5 different models; required: an empty list removes them"`
	}
	runChoiceIn struct {
		Provider string `json:"provider" jsonschema:"the agent program: claude, codex, antigravity or opencode"`
		Account  string `json:"account,omitempty" jsonschema:"the provider account; without it any account of the provider"`
		Model    string `json:"model,omitempty" jsonschema:"the model; without it the program's own default"`
		Thinking string `json:"thinking,omitempty" jsonschema:"the thinking level, such as low, medium or high; the server checks it for the provider"`
	}
	workflowRefIn struct {
		Ref string `json:"ref" jsonschema:"the ID or the name of the workflow"`
	}
	workflowSetRunIn struct {
		why
		Workflow string `json:"workflow" jsonschema:"the ID or the name of the workflow"`
		Step     string `json:"step" jsonschema:"the key of an agent step"`
		runChoiceIn
	}
	workflowSetFallbacksIn struct {
		why
		Workflow  string         `json:"workflow" jsonschema:"the ID or the name of the workflow"`
		Step      string         `json:"step" jsonschema:"the key of an agent step"`
		Fallbacks *[]runChoiceIn `json:"fallbacks" jsonschema:"the fallbacks in the order they are tried, at most 3; required: an empty list removes them all"`
	}
	workflowStepIn struct {
		why
		Workflow string `json:"workflow" jsonschema:"the ID or the name of the workflow"`
		Step     string `json:"step" jsonschema:"the key of an agent step"`
	}
	workflowCopyIn struct {
		Workflow string `json:"workflow" jsonschema:"the ID or the name of the workflow to copy"`
		Name     string `json:"name,omitempty" jsonschema:"the name of the copy; without it the name of the workflow with (own)"`
	}
	workflowReplaceIn struct {
		why
		Workflow string           `json:"workflow" jsonschema:"the ID or the name of a workflow of your own"`
		Name     string           `json:"name" jsonschema:"the name, also when it stays"`
		Version  int              `json:"version" jsonschema:"the version workflow_show returned; the server refuses when the workflow changed since"`
		Rules    *string          `json:"rules,omitempty" jsonschema:"the rules of every agent step; without it they stay"`
		Steps    []map[string]any `json:"steps" jsonschema:"all steps in order, in the form workflow_show returns them"`
	}
	workflowTimeoutIn struct {
		why
		Workflow string `json:"workflow" jsonschema:"the ID or the name of the workflow"`
		Step     string `json:"step" jsonschema:"the key of an agent step"`
		Duration string `json:"duration" jsonschema:"the time limit of a run of the step, such as 45m or 2h, from 1m to 24h"`
	}
	defaultRunSetIn struct {
		runChoiceIn
	}
	stepLimitsIn struct {
		workflowStepIn
		cli.TokenChange
	}
	defaultLimitsIn struct {
		why
		cli.TokenChange
	}
)

func (s *Server) addWorkflowTools(readOnly, writes, destructive mcp.ToolAnnotations) {
	add(s, "workflows_list", "List the workflows with ID, name, version, the number of steps and, for a built-in workflow, the release it comes with.", readOnly, s.workflowsList)
	add(s, "workflow_show", "Show a workflow with its rules and steps. An agent step shows its instruction, its run choice (provider, account, model, thinking level) and its fallbacks; a step without a run choice takes default_run.", readOnly, s.workflowShow)
	add(s, "workflow_set_run", "Choose what runs an agent step: provider, and optionally account, model and thinking level. The fallbacks stay. It works on built-in workflows too. It reads the workflow and writes it back: a change made at the same moment answers conflict.", writes, s.workflowSetRun)
	add(s, "workflow_set_fallbacks", "Replace the fallbacks of an agent step, at most 3, in the order they are tried. An empty list removes them. The run choice stays.", writes, s.workflowSetFallbacks)
	add(s, "workflow_clear_run", "Remove the run choice of an agent step, so it takes default_run. The fallbacks stay.", destructive, s.workflowClearRun)
	add(s, "workflow_set_limits", "Set step limits as integer strings, off or reset to inherit.", writes, s.workflowSetLimits)
	add(s, "default_limits_set", "Set instance limits as integer strings, off or reset to inherit.", writes, s.defaultLimitsSet)
	add(s, "workflow_set_timeout", "Set the time limit of an agent step. It works on built-in workflows too and reaches a running task at its next run.", writes, s.workflowSetTimeout)
	add(s, "workflow_copy", "Copy a workflow, so that it can be changed. The copy of a built-in workflow records it and can be compared with it.", writes, s.workflowCopy)
	add(s, "workflow_replace", "Save the name, rules and all steps of a workflow of your own. A changed text is a new revision: tasks that already ran keep theirs. Read the workflow with workflow_show first and send its version.", writes, s.workflowReplace)
	add(s, "workflow_compare", "Show how a copy differs from the current text of the built-in workflow it came from, section by section and line by line.", readOnly, s.workflowCompare)
	add(s, "workflow_delete", "Delete a workflow of your own that no project names and no open task is pinned to. The error names what still uses it.", destructive, s.workflowDelete)
	add(s, "default_run_show", "Show default_run and opinion_runs (the models task_ask_models asks without its own).", readOnly, s.defaultRunShow)
	add(s, "default_run_set", "Set default_run, what runs a step without a run choice of its own.", writes, s.defaultRunSet)
	add(s, "default_run_clear", "Clear default_run. A step without a run choice then takes any signed-in account.", destructive, s.defaultRunClear)
	add(s, "opinion_runs_set", "Replace opinion_runs, the models that are asked about a task when a request names none: 2 to 5, or an empty list to remove them. With models set, a round also starts by itself on each new text of a concept before the person decides on it, with 3 models up to 8 runs for each text. Every round costs several runs, so ask the person first.", writes, s.opinionRunsSet)
}

func (s *Server) opinionRunsSet(ctx context.Context, in opinionRunsSetIn) (any, error) {
	if in.Models == nil {
		return nil, errors.New("give models: 2 to 5, or an empty list to remove them")
	}
	models, err := choices(*in.Models)
	if err != nil {
		return nil, err
	}
	if len(models) > 0 {
		if err := checkModelCount(len(models)); err != nil {
			return nil, err
		}
	}
	st, err := s.c.SetOpinionRuns(ctx, models)
	if err != nil {
		return nil, err
	}
	return defaultRunsOf(st)
}

func (r runChoiceIn) choice() (gen.RunChoice, error) {
	return cli.RunChoiceOf(strings.TrimSpace(r.Provider), r.Account, r.Model, r.Thinking)
}

func (s *Server) workflowsList(ctx context.Context, _ noInput) (any, error) {
	list, err := s.c.ListWorkflows(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(list))
	for _, w := range list {
		out = append(out, map[string]any{"id": w.Id, "name": w.Name, "version": w.Version, "steps": len(w.Steps), "built_in": w.BuiltIn, "release": w.Release})
	}
	return out, nil
}

func (s *Server) workflowShow(ctx context.Context, in workflowRefIn) (any, error) {
	return s.c.ResolveWorkflow(ctx, in.Ref)
}

func (s *Server) workflowSetRun(ctx context.Context, in workflowSetRunIn) (any, error) {
	run, err := in.choice()
	if err != nil {
		return nil, err
	}
	return s.c.SetStepRun(ctx, in.Workflow, in.Step, &run)
}

func (s *Server) workflowSetFallbacks(ctx context.Context, in workflowSetFallbacksIn) (any, error) {
	if in.Fallbacks == nil {
		return nil, errors.New("give fallbacks: a list of at most 3, or an empty list to remove them all")
	}
	if len(*in.Fallbacks) > cli.MaxFallbacks {
		return nil, fmt.Errorf("a step takes at most %d fallbacks, not %d", cli.MaxFallbacks, len(*in.Fallbacks))
	}
	list := make([]gen.RunChoice, 0, len(*in.Fallbacks))
	for _, f := range *in.Fallbacks {
		c, err := f.choice()
		if err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return s.c.SetStepFallbacks(ctx, in.Workflow, in.Step, list)
}

func (s *Server) workflowClearRun(ctx context.Context, in workflowStepIn) (any, error) {
	return s.c.ClearStepRun(ctx, in.Workflow, in.Step)
}

func (s *Server) workflowSetTimeout(ctx context.Context, in workflowTimeoutIn) (any, error) {
	limit, err := time.ParseDuration(in.Duration)
	if err != nil {
		return nil, fmt.Errorf("%q is no time limit: give a duration such as 45m or 2h", in.Duration)
	}
	return s.c.SetStepTimeout(ctx, in.Workflow, in.Step, limit)
}

func (s *Server) workflowCopy(ctx context.Context, in workflowCopyIn) (any, error) {
	return s.c.CopyWorkflow(ctx, in.Workflow, in.Name)
}

func (s *Server) workflowReplace(ctx context.Context, in workflowReplaceIn) (any, error) {
	if in.Version < 1 {
		return nil, errors.New("give version: the one workflow_show returned")
	}
	raw, err := json.Marshal(in.Steps)
	if err != nil {
		return nil, fmt.Errorf("read the steps: %w", err)
	}
	var steps []gen.Step
	dec := json.NewDecoder(bytes.NewReader(raw))
	// A typo must not remove a field without a word.
	dec.DisallowUnknownFields()
	if err := dec.Decode(&steps); err != nil {
		return nil, fmt.Errorf("read the steps: %w", err)
	}
	if len(steps) == 0 {
		return nil, errors.New("give steps: all of them, in order")
	}
	w, err := s.c.ResolveWorkflow(ctx, in.Workflow)
	if err != nil {
		return nil, err
	}
	return s.c.ReplaceWorkflow(ctx, w.Id, gen.WorkflowReplace{Name: in.Name, Version: in.Version, Rules: in.Rules, Steps: steps})
}

func (s *Server) workflowCompare(ctx context.Context, in workflowRefIn) (any, error) {
	return s.c.CompareWorkflow(ctx, in.Ref)
}

func (s *Server) workflowDelete(ctx context.Context, in workflowRefIn) (any, error) {
	w, err := s.c.DeleteWorkflow(ctx, in.Ref)
	if err != nil {
		return nil, err
	}
	return map[string]any{"deleted": w.Id, "name": w.Name}, nil
}

func defaultRunsOf(st gen.Settings) (any, error) {
	def, err := cli.RunOf(st.DefaultRun)
	if err != nil {
		return nil, err
	}
	opinions := []gen.RunChoice{}
	if st.OpinionRuns != nil {
		opinions = *st.OpinionRuns
	}
	return map[string]any{"default_run": def, "opinion_runs": opinions, "command_output_chars": st.CommandOutputChars, "run_warning_tokens": st.RunWarningTokens, "run_stop_tokens": st.RunStopTokens, "task_limits": st.TaskLimits}, nil
}

func (s *Server) defaultRunShow(ctx context.Context, _ noInput) (any, error) {
	st, err := s.c.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	return defaultRunsOf(st)
}

func (s *Server) changeRuns(ctx context.Context, change cli.RunChange) (any, error) {
	st, err := s.c.SetDefaultRun(ctx, change)
	if err != nil {
		return nil, err
	}
	return defaultRunsOf(st)
}

func (s *Server) defaultRunSet(ctx context.Context, in defaultRunSetIn) (any, error) {
	run, err := in.choice()
	if err != nil {
		return nil, err
	}
	return s.changeRuns(ctx, cli.RunChange{Set: &run})
}

func (s *Server) defaultRunClear(ctx context.Context, _ noInput) (any, error) {
	return s.changeRuns(ctx, cli.RunChange{Clear: true})
}

func (s *Server) workflowSetLimits(ctx context.Context, in stepLimitsIn) (any, error) {
	return s.c.SetStepLimits(ctx, in.Workflow, in.Step, in.TokenChange)
}

func (s *Server) defaultLimitsSet(ctx context.Context, in defaultLimitsIn) (any, error) {
	st, err := s.c.SetDefaultLimits(ctx, in.TokenChange)
	if err != nil {
		return nil, err
	}
	return defaultRunsOf(st)
}
