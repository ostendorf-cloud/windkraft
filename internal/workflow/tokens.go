// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// TokenLimits is the resolved snapshot for a single dispatch. Zero disables a control.
type TokenLimits struct {
	CommandOutputChars                               int
	RunWarningTokens, RunStopTokens, TaskLimitTokens int64
}

func inherited[T any](step, instance *T, shipped T) T {
	if step != nil {
		return *step
	}
	if instance != nil {
		return *instance
	}
	return shipped
}

// An absent field survives a replacement by an older client. An explicit
// null removes the override. Only validated nonnegative integers are stored.
func override[T int | int64](raw json.RawMessage) *T {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		n = -1
	}
	value := T(n)
	return &value
}

func encoded[T int | int64](n *T) json.RawMessage {
	if n == nil {
		return nil
	}
	return json.RawMessage(strconv.FormatInt(int64(*n), 10))
}

func preserveLimits(steps []gen.Step, settings RunSettings) {
	for _, step := range steps {
		a := step.Agent
		if a == nil {
			continue
		}
		v := settings[step.Key]
		if len(a.CommandOutputChars) == 0 {
			a.CommandOutputChars = encoded(v.CommandOutputChars)
		}
		if len(a.RunWarningTokens) == 0 {
			a.RunWarningTokens = encoded(v.RunWarningTokens)
		}
		if len(a.RunStopTokens) == 0 {
			a.RunStopTokens = encoded(v.RunStopTokens)
		}
		if len(a.TaskLimitTokens) == 0 {
			a.TaskLimitTokens = encoded(v.TaskLimitTokens)
		}

	}
}

// ResolveTokens applies the task, step, installation and shipped values in order.
func ResolveTokens(key string, a *gen.AgentStep, s sqlcgen.Setting, task *int64) TokenLimits {
	if a == nil {
		a = &gen.AgentStep{}
	}
	warn, stop := int64(1200000), int64(2900000)
	switch key {
	case "review", "plan":
		warn, stop = 500000, 1000000
	case "open_pr", "triage":
		warn, stop = 150000, 300000
	case "security":
		warn, stop = 300000, 600000
	case "research":
		warn, stop = 525000, 1050000
	}
	total := inherited(override[int64](a.TaskLimitTokens), s.TaskLimitTokens, 9000000)
	if task != nil {
		total = *task
	}
	return TokenLimits{
		CommandOutputChars: inherited(override[int](a.CommandOutputChars), nil, int(inherited(nil, s.CommandOutputChars, 30000))),
		RunWarningTokens:   inherited(override[int64](a.RunWarningTokens), s.RunWarningTokens, warn),
		RunStopTokens:      inherited(override[int64](a.RunStopTokens), s.RunStopTokens, stop),
		TaskLimitTokens:    total,
	}
}

func (l TokenLimits) validate(prefix string) error {
	var fields []gen.FieldError
	if l.CommandOutputChars != 0 && (l.CommandOutputChars < 4000 || l.CommandOutputChars > 128000) {
		fields = append(fields, problem.Field(prefix+"command_output_chars", gen.OutOfRange))
	}
	if l.RunWarningTokens < 0 || l.RunStopTokens > 0 && l.RunWarningTokens >= l.RunStopTokens {
		fields = append(fields, problem.Field(prefix+"run_warning_tokens", gen.OutOfRange))
	}
	if l.RunStopTokens < 0 {
		fields = append(fields, problem.Field(prefix+"run_stop_tokens", gen.OutOfRange))
	}
	if l.TaskLimitTokens < 0 {
		fields = append(fields, problem.Field(prefix+"task_limit_tokens", gen.OutOfRange))
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}

// ValidateTokenDefaults checks every shipped pair and overrides retained for pinned tasks.
func ValidateTokenDefaults(ctx context.Context, q *sqlcgen.Queries, s sqlcgen.Setting) error {
	for _, key := range []string{"", "review", "open_pr", "security", "research"} {
		if err := ResolveTokens(key, nil, s, nil).validate(""); err != nil {
			return err
		}
	}
	rows, err := q.TokenOverrideSettings(ctx)
	if err != nil {
		return fmt.Errorf("read step limits: %w", err)
	}
	for _, row := range rows {
		settings, err := parseRunSettings(row)
		if err != nil {
			return err
		}
		for key, v := range settings {
			a := gen.AgentStep{RunWarningTokens: encoded(v.RunWarningTokens), RunStopTokens: encoded(v.RunStopTokens)}
			if err := ResolveTokens(key, &a, s, nil).validate(""); err != nil {
				return err
			}
		}
	}
	return nil
}

// TaskAllowance reads the allowance of the current step, including pinned revisions.
func TaskAllowance(ctx context.Context, q *sqlcgen.Queries, t sqlcgen.Task, s sqlcgen.Setting) (*int64, error) {
	if t.LimitTokens != nil {
		return t.LimitTokens, nil
	}
	l := ResolveTokens("", nil, s, nil)
	if t.StepKey != nil {
		project, err := q.GetProject(ctx, t.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("read project for allowance: %w", err)
		}
		v, err := OfTask(ctx, q, t.WorkflowRevisionID, t.WorkflowID, project.WorkflowID)
		if err != nil {
			return nil, err
		}
		for _, step := range v.Steps {
			if step.Key == *t.StepKey {
				l = ResolveTokens(step.Key, step.Agent, s, nil)
				break
			}
		}
	}
	return &l.TaskLimitTokens, nil
}
