// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// TokenChange uses empty strings for untouched fields and reset for inheritance.
type TokenChange struct {
	Command string `json:"command_output_chars,omitempty"`
	Warning string `json:"run_warning_tokens,omitempty"`
	Stop    string `json:"run_stop_tokens,omitempty"`
	Task    string `json:"task_limit_tokens,omitempty"`
}

func limitNumber(text string) (*int64, error) {
	switch text {
	case "reset":
		return nil, nil
	case "off":
		text = "0"
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n < 0 {
		return nil, fmt.Errorf("give a nonnegative integer, off or reset")
	}
	return &n, nil
}

// TaskTokens preserves the other limits of the task.
func TaskTokens(current *gen.TaskLimits, text string) (*gen.TaskLimits, error) {
	n, err := limitNumber(text)
	if err != nil {
		return nil, err
	}
	var out gen.TaskLimits
	if current != nil {
		out = *current
	}
	out.Tokens, _ = json.Marshal(n)
	return &out, nil
}

func (v TokenChange) apply(a *gen.AgentStep) error {
	if v == (TokenChange{}) {
		return fmt.Errorf("give at least one limit")
	}
	if v.Command != "" {
		n, err := limitNumber(v.Command)
		if err != nil || n != nil && *n != 0 && (*n < 4000 || *n > 128000) {
			return fmt.Errorf("give 4000 to 128000 characters, off or reset")
		}
		a.CommandOutputChars = nil
		if n != nil {
			i := int(*n)
			a.CommandOutputChars = &i
		}
	}
	for dst, text := range map[**int64]string{&a.RunWarningTokens: v.Warning, &a.RunStopTokens: v.Stop, &a.TaskLimitTokens: v.Task} {
		if text != "" {
			n, err := limitNumber(text)
			if err != nil {
				return err
			}
			*dst = n
		}
	}
	return nil
}

// SetStepLimits updates only the selected run settings.
func (c *Client) SetStepLimits(ctx context.Context, ref, key string, v TokenChange) (gen.Workflow, error) {
	return c.changeStep(ctx, ref, key, v.apply)
}

// SetDefaultLimits updates only the selected installation defaults.
func (c *Client) SetDefaultLimits(ctx context.Context, v TokenChange) (gen.Settings, error) {
	var a gen.AgentStep
	var out gen.Settings
	if err := v.apply(&a); err != nil {
		return out, err
	}
	body := map[string]any{}
	if v.Command != "" {
		body["command_output_chars"] = a.CommandOutputChars
	}
	if v.Warning != "" {
		body["run_warning_tokens"] = a.RunWarningTokens
	}
	if v.Stop != "" {
		body["run_stop_tokens"] = a.RunStopTokens
	}
	if v.Task != "" {
		current, err := c.GetSettings(ctx)
		if err != nil {
			return out, err
		}
		body["task_limits"], err = TaskTokens(current.TaskLimits, v.Task)
		if err != nil {
			return out, err
		}
	}
	err := c.do(ctx, http.MethodPut, "/settings", nil, body, &out)
	return out, err
}
