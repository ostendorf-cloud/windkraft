// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// MaxFallbacks is the most fallbacks the API takes on an agent step.
const MaxFallbacks = 3

func workflowPath(id uuid.UUID) string { return "/workflows/" + id.String() }

// GetWorkflow returns one workflow with its steps.
func (c *Client) GetWorkflow(ctx context.Context, id uuid.UUID) (gen.Workflow, error) {
	var out gen.Workflow
	err := c.do(ctx, http.MethodGet, workflowPath(id), nil, nil, &out)
	return out, err
}

// ResolveWorkflow returns the workflow a person names by ID or by name, with its steps. The name is compared as
// it is first, then without regard to case. It is an error when the name fits no workflow or more than one.
func (c *Client) ResolveWorkflow(ctx context.Context, ref string) (gen.Workflow, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return gen.Workflow{}, errors.New("the workflow is empty")
	}
	list, err := c.ListWorkflows(ctx)
	if err != nil {
		return gen.Workflow{}, err
	}
	if id, err := uuid.Parse(ref); err == nil {
		for _, w := range list {
			if w.Id == id {
				return c.GetWorkflow(ctx, id)
			}
		}
		return gen.Workflow{}, fmt.Errorf("no workflow with the ID %s", ref)
	}
	for _, same := range []func(string, string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		var found []gen.Workflow
		for _, w := range list {
			if same(w.Name, ref) {
				found = append(found, w)
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return c.GetWorkflow(ctx, found[0].Id)
		default:
			return gen.Workflow{}, fmt.Errorf("%d workflows are named %q: use the ID", len(found), ref)
		}
	}
	return gen.Workflow{}, fmt.Errorf("no workflow named %q", ref)
}

// ReplaceWorkflow writes the whole workflow. in.Version is the version that was read: the server answers
// conflict when the workflow changed since.
func (c *Client) ReplaceWorkflow(ctx context.Context, id uuid.UUID, in gen.WorkflowReplace) (gen.Workflow, error) {
	var out gen.Workflow
	err := c.do(ctx, http.MethodPut, workflowPath(id), nil, in, &out)
	return out, err
}

// changeStep reads a workflow, lets change edit the agent part of the step with the key, and writes the name,
// the version it read and all steps back. An unknown key and a step that is not an agent step are errors before
// any write. A conflict of the server is returned as it is: the workflow changed since the read.
func (c *Client) changeStep(ctx context.Context, ref, key string, change func(*gen.AgentStep) error) (gen.Workflow, error) {
	w, err := c.ResolveWorkflow(ctx, ref)
	if err != nil {
		return gen.Workflow{}, err
	}
	steps := append([]gen.Step(nil), w.Steps...)
	i := -1
	for n, s := range steps {
		if s.Key == key {
			i = n
		}
	}
	if i < 0 {
		return gen.Workflow{}, fmt.Errorf("the workflow %s has no step with the key %q", w.Name, key)
	}
	if steps[i].Agent == nil {
		return gen.Workflow{}, fmt.Errorf("the step %q of the workflow %s is not an agent step: only an agent step has a run choice and this time limit", key, w.Name)
	}
	agent := *steps[i].Agent
	if err := change(&agent); err != nil {
		return gen.Workflow{}, err
	}
	steps[i].Agent = &agent
	return c.ReplaceWorkflow(ctx, w.Id, gen.WorkflowReplace{Name: w.Name, Steps: steps, Version: w.Version})
}

// SetStepRun sets the run choice of an agent step. The fallbacks of the step stay.
func (c *Client) SetStepRun(ctx context.Context, ref, key string, run *gen.RunChoice) (gen.Workflow, error) {
	if run == nil || run.Provider == "" {
		return gen.Workflow{}, errors.New("a run choice needs a provider")
	}
	return c.changeStep(ctx, ref, key, func(a *gen.AgentStep) error {
		choice := *run
		a.Run = &choice
		return nil
	})
}

// SetStepFallbacks replaces the fallbacks of an agent step, in the order given. An empty list removes them.
// The run choice of the step stays.
func (c *Client) SetStepFallbacks(ctx context.Context, ref, key string, fallbacks []gen.RunChoice) (gen.Workflow, error) {
	if len(fallbacks) > MaxFallbacks {
		return gen.Workflow{}, fmt.Errorf("a step takes at most %d fallbacks, not %d", MaxFallbacks, len(fallbacks))
	}
	for _, f := range fallbacks {
		if f.Provider == "" {
			return gen.Workflow{}, errors.New("a fallback needs a provider")
		}
	}
	return c.changeStep(ctx, ref, key, func(a *gen.AgentStep) error {
		if len(fallbacks) == 0 {
			a.Fallbacks = nil
			return nil
		}
		list := append([]gen.RunChoice(nil), fallbacks...)
		a.Fallbacks = &list
		return nil
	})
}

// ClearStepRun removes the run choice of an agent step, so it takes the default. The fallbacks stay.
func (c *Client) ClearStepRun(ctx context.Context, ref, key string) (gen.Workflow, error) {
	return c.changeStep(ctx, ref, key, func(a *gen.AgentStep) error {
		a.Run = nil
		return nil
	})
}

// SetStepTimeout sets the time limit of an agent step. It works on built-in workflows too.
func (c *Client) SetStepTimeout(ctx context.Context, ref, key string, limit time.Duration) (gen.Workflow, error) {
	if limit <= 0 || limit%time.Second != 0 {
		return gen.Workflow{}, fmt.Errorf("the time limit %s is not a whole number of seconds above zero", limit)
	}
	seconds := int(limit / time.Second)
	return c.changeStep(ctx, ref, key, func(a *gen.AgentStep) error {
		a.TimeoutSeconds = &seconds
		return nil
	})
}

// CopyWorkflow creates a workflow of your own from another one. Without a name the server chooses one.
func (c *Client) CopyWorkflow(ctx context.Context, ref, name string) (gen.Workflow, error) {
	w, err := c.ResolveWorkflow(ctx, ref)
	if err != nil {
		return gen.Workflow{}, err
	}
	in := gen.WorkflowCopy{}
	if name != "" {
		in.Name = &name
	}
	var out gen.Workflow
	err = c.do(ctx, http.MethodPost, workflowPath(w.Id)+"/copy", nil, in, &out)
	return out, err
}

// ExportWorkflow returns a workflow as YAML.
func (c *Client) ExportWorkflow(ctx context.Context, ref string) ([]byte, error) {
	w, err := c.ResolveWorkflow(ctx, ref)
	if err != nil {
		return nil, err
	}
	data, _, err := c.send(ctx, http.MethodGet, workflowPath(w.Id)+"/export", nil, nil, maxResponse)
	return data, err
}

// ImportWorkflow creates a workflow from YAML.
func (c *Client) ImportWorkflow(ctx context.Context, data []byte) (gen.Workflow, error) {
	var out gen.Workflow
	err := c.do(ctx, http.MethodPost, "/workflows/import", nil, yamlBody(data), &out)
	return out, err
}

// ParseWorkflowYAML reads the YAML of a workflow for a replace. An unknown field is an error, so a typo
// removes nothing. The server checks the rest.
func ParseWorkflowYAML(data []byte) (gen.WorkflowWrite, error) {
	var value any
	if err := yaml.Unmarshal(data, &value); err != nil {
		return gen.WorkflowWrite{}, fmt.Errorf("the file is not valid YAML: %w", err)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return gen.WorkflowWrite{}, fmt.Errorf("the file is not a workflow: %w", err)
	}
	var out gen.WorkflowWrite
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return gen.WorkflowWrite{}, fmt.Errorf("the file is not a workflow: %w", err)
	}
	if out.Name == "" || len(out.Steps) == 0 {
		return gen.WorkflowWrite{}, errors.New("the file is not a workflow: it needs a name and steps")
	}
	return out, nil
}

// ReplaceWorkflowYAML saves the YAML as the new name, rules and steps of a workflow. A version of 0 takes the
// one read just before the write.
func (c *Client) ReplaceWorkflowYAML(ctx context.Context, ref string, data []byte, version int) (gen.Workflow, error) {
	in, err := ParseWorkflowYAML(data)
	if err != nil {
		return gen.Workflow{}, err
	}
	w, err := c.ResolveWorkflow(ctx, ref)
	if err != nil {
		return gen.Workflow{}, err
	}
	if version == 0 {
		version = w.Version
	}
	return c.ReplaceWorkflow(ctx, w.Id, gen.WorkflowReplace{Name: in.Name, Rules: in.Rules, Steps: in.Steps, Version: version})
}

// CompareWorkflow returns how a copy differs from its built-in workflow.
func (c *Client) CompareWorkflow(ctx context.Context, ref string) (gen.WorkflowComparison, error) {
	var out gen.WorkflowComparison
	w, err := c.ResolveWorkflow(ctx, ref)
	if err != nil {
		return out, err
	}
	if w.Origin == nil {
		return out, fmt.Errorf("the workflow %s is no copy of a built-in workflow, so there is nothing to compare it with", w.Name)
	}
	err = c.do(ctx, http.MethodGet, workflowPath(w.Id)+"/compare", nil, nil, &out)
	return out, err
}

// DeleteWorkflow deletes a workflow that nothing uses and returns it as it was.
func (c *Client) DeleteWorkflow(ctx context.Context, ref string) (gen.Workflow, error) {
	w, err := c.ResolveWorkflow(ctx, ref)
	if err != nil {
		return gen.Workflow{}, err
	}
	return w, c.do(ctx, http.MethodDelete, workflowPath(w.Id), nil, nil, nil)
}

// ParseRunChoice reads a run choice from "key=value" pairs divided by commas: provider (required), account,
// model and thinking, for example "provider=claude,account=simon-max,model=opus,thinking=high". A model name
// may hold colons. An unknown key, a key given twice, a part without "=" and an unknown provider are errors.
// The thinking level is checked by the server.
func ParseRunChoice(text string) (gen.RunChoice, error) {
	var out gen.RunChoice
	seen := map[string]bool{}
	for _, part := range strings.Split(text, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return gen.RunChoice{}, fmt.Errorf("%q is not key=value: use provider=…, account=…, model=… and thinking=…", strings.TrimSpace(part))
		}
		if seen[key] {
			return gen.RunChoice{}, fmt.Errorf("the key %q is given twice", key)
		}
		seen[key] = true
		if value == "" {
			return gen.RunChoice{}, fmt.Errorf("the key %q has no value", key)
		}
		switch key {
		case "provider":
			if _, err := FamilyOf(value); err != nil {
				return gen.RunChoice{}, err
			}
			out.Provider = gen.AgentType(value)
		case "account":
			out.Account = &value
		case "model":
			out.Model = &value
		case "thinking":
			level := gen.ThinkingLevel(value)
			out.Thinking = &level
		default:
			return gen.RunChoice{}, fmt.Errorf("the key %q is unknown: use provider, account, model or thinking", key)
		}
	}
	if out.Provider == "" {
		return gen.RunChoice{}, errors.New("a run choice needs provider=…")
	}
	return out, nil
}

// RunChoiceOf builds a run choice from separate fields. Empty fields stay unset. The provider is required and
// checked against Programs.
func RunChoiceOf(provider, account, model, thinking string) (gen.RunChoice, error) {
	if provider == "" {
		return gen.RunChoice{}, errors.New("a run choice needs a provider")
	}
	if _, err := FamilyOf(provider); err != nil {
		return gen.RunChoice{}, err
	}
	out := gen.RunChoice{Provider: gen.AgentType(provider)}
	if account != "" {
		out.Account = &account
	}
	if model != "" {
		out.Model = &model
	}
	if thinking != "" {
		level := gen.ThinkingLevel(thinking)
		out.Thinking = &level
	}
	return out, nil
}

// FormatRunChoice writes a run choice in the form ParseRunChoice reads.
func FormatRunChoice(r gen.RunChoice) string {
	parts := []string{"provider=" + string(r.Provider)}
	if r.Account != nil {
		parts = append(parts, "account="+*r.Account)
	}
	if r.Model != nil {
		parts = append(parts, "model="+*r.Model)
	}
	if r.Thinking != nil {
		parts = append(parts, "thinking="+string(*r.Thinking))
	}
	return strings.Join(parts, ",")
}
