// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// GetSettings returns the settings of the instance.
func (c *Client) GetSettings(ctx context.Context) (gen.Settings, error) {
	var out gen.Settings
	err := c.do(ctx, http.MethodGet, "/settings", nil, nil, &out)
	return out, err
}

// RunChange is a change of a run choice of the settings: Set sets it, Clear removes it. It is a change only
// when one of them is set.
type RunChange struct {
	Set   *gen.RunChoice
	Clear bool
}

func (r RunChange) active() bool { return r.Set != nil || r.Clear }

// raw returns the JSON of the change: the choice, or null to clear.
func (r RunChange) raw() (json.RawMessage, error) {
	if r.Set == nil {
		return json.RawMessage("null"), nil
	}
	b, err := json.Marshal(r.Set)
	if err != nil {
		return nil, fmt.Errorf("encode the run choice: %w", err)
	}
	return b, nil
}

// settingsRuns is the body of the replace. gen.Settings cannot be used: it writes a run that is not set as
// null, and null clears the run. Here a run that is not set is left out, so the server keeps it, and so is
// initiative_turns.
type settingsRuns struct {
	DefaultRun         json.RawMessage `json:"default_run,omitempty"`
	InitiativeRun      json.RawMessage `json:"initiative_run,omitempty"`
	IndependentFamily  bool            `json:"independent_family"`
	Skills             any             `json:"skills"`
	SuggestionProjects any             `json:"suggestion_projects"`
	TaskLimits         *gen.TaskLimits `json:"task_limits,omitempty"`
}

// SetRuns changes default_run and initiative_run. It reads the settings, passes on the fields the API
// requires and task_limits as read, and sends a run only when it changes: the other one and initiative_turns
// are left out, so the server keeps them. It returns the settings as the server has them after the write.
func (c *Client) SetRuns(ctx context.Context, defaultRun, initiativeRun RunChange) (gen.Settings, error) {
	if !defaultRun.active() && !initiativeRun.active() {
		return gen.Settings{}, fmt.Errorf("no change: give a run choice or clear one")
	}
	cur, err := c.GetSettings(ctx)
	if err != nil {
		return gen.Settings{}, err
	}
	in := settingsRuns{
		SuggestionProjects: cur.SuggestionProjects,
		IndependentFamily:  cur.IndependentFamily,
		Skills:             cur.Skills,
		TaskLimits:         cur.TaskLimits,
	}
	if defaultRun.active() {
		if in.DefaultRun, err = defaultRun.raw(); err != nil {
			return gen.Settings{}, err
		}
	}
	if initiativeRun.active() {
		if in.InitiativeRun, err = initiativeRun.raw(); err != nil {
			return gen.Settings{}, err
		}
	}
	var out gen.Settings
	err = c.do(ctx, http.MethodPut, "/settings", nil, in, &out)
	return out, err
}

// RunOf decodes a run choice of the settings. It returns nil for null and for a missing field.
func RunOf(raw json.RawMessage) (*gen.RunChoice, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var r gen.RunChoice
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("read the run choice: %w", err)
	}
	return &r, nil
}
