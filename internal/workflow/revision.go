// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// RunSetting is what is set per installation for one agent step: what runs it
// and its time limit. It is stored beside the revisions, so a change of it
// makes no revision and reaches a running task.
type RunSetting struct {
	CommandOutputChars *int   `json:"command_output_chars,omitempty"`
	RunWarningTokens   *int64 `json:"run_warning_tokens,omitempty"`
	RunStopTokens      *int64 `json:"run_stop_tokens,omitempty"`
	TaskLimitTokens    *int64 `json:"task_limit_tokens,omitempty"`

	Run            *gen.RunChoice   `json:"run,omitempty"`
	Fallbacks      *[]gen.RunChoice `json:"fallbacks,omitempty"`
	TimeoutSeconds *int             `json:"timeout_seconds,omitempty"`
}

func (s RunSetting) empty() bool {
	return s.CommandOutputChars == nil && s.RunWarningTokens == nil && s.RunStopTokens == nil && s.TaskLimitTokens == nil && s.Run == nil && s.Fallbacks == nil && s.TimeoutSeconds == nil
}

// RunSettings are the run settings of a workflow by step key.
type RunSettings map[string]RunSetting

func parseRunSettings(raw []byte) (RunSettings, error) {
	out := RunSettings{}
	if len(raw) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("read the run settings: %w", err)
	}
	return out, nil
}

func (s RunSettings) encode() ([]byte, error) {
	if s == nil {
		s = RunSettings{}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, fmt.Errorf("encode the run settings: %w", err)
	}
	return raw, nil
}

// replace returns the settings with those of the agent steps of a saved text
// taken from own. The settings of a step the text no longer has stay, for the
// tasks that are pinned to a revision with that step.
func (s RunSettings) replace(steps []gen.Step, own RunSettings) RunSettings {
	out := maps.Clone(s)
	if out == nil {
		out = RunSettings{}
	}
	for _, step := range steps {
		if step.Agent == nil {
			continue
		}
		delete(out, step.Key)
		if v, ok := own[step.Key]; ok {
			out[step.Key] = v
		}
	}
	return out
}

// splitSteps separates normalized steps into the text a revision holds and the
// run settings. release is nil for a workflow of a person: its time limits are
// always run settings. For a built-in workflow it holds the limits of the
// release, which stay in the text: only a limit that differs is a setting.
func splitSteps(steps []gen.Step, release map[string]int) ([]gen.Step, RunSettings) {
	text := make([]gen.Step, len(steps))
	own := RunSettings{}
	for i, s := range steps {
		if s.Agent != nil {
			a := *s.Agent
			setting := RunSetting{Run: a.Run, Fallbacks: a.Fallbacks}
			setting.CommandOutputChars = override[int](a.CommandOutputChars)
			a.CommandOutputChars = nil
			setting.RunWarningTokens = override[int64](a.RunWarningTokens)
			a.RunWarningTokens = nil
			setting.RunStopTokens = override[int64](a.RunStopTokens)
			a.RunStopTokens = nil
			setting.TaskLimitTokens = override[int64](a.TaskLimitTokens)
			a.TaskLimitTokens = nil
			limit := a.TimeoutSeconds
			a.Run, a.Fallbacks, a.TimeoutSeconds = nil, nil, nil
			if release != nil {
				base, ok := release[s.Key]
				if !ok {
					base = defaultAgentTimeout
				}
				a.TimeoutSeconds = &base
				if limit != nil && *limit == base {
					limit = nil
				}
			}
			setting.TimeoutSeconds = limit
			if a.Independent != nil && !*a.Independent {
				a.Independent = nil
			}
			if !setting.empty() {
				own[s.Key] = setting
			}
			s.Agent = &a
		}
		text[i] = s
	}
	return text, own
}

// mergeSteps puts the run settings on the steps of a revision. A step without a
// stored time limit keeps the one of the revision, then takes the default.
func mergeSteps(text []gen.Step, settings RunSettings) []gen.Step {
	out := make([]gen.Step, len(text))
	for i, s := range text {
		if v, ok := settings[s.Key]; ok && s.Agent != nil {
			a := *s.Agent
			a.CommandOutputChars = encoded(v.CommandOutputChars)
			a.RunWarningTokens = encoded(v.RunWarningTokens)
			a.RunStopTokens = encoded(v.RunStopTokens)
			a.TaskLimitTokens = encoded(v.TaskLimitTokens)
			a.Run, a.Fallbacks = v.Run, v.Fallbacks
			if v.TimeoutSeconds != nil {
				a.TimeoutSeconds = v.TimeoutSeconds
			}
			s.Agent = &a
		}
		out[i] = s
	}
	return Normalize(out)
}

// textDocument returns the document a revision of these rules and steps would
// hold, its steps and the run settings the steps carry.
func textDocument(rules string, steps []gen.Step, release map[string]int) ([]byte, []gen.Step, RunSettings, error) {
	text, own := splitSteps(Normalize(steps), release)
	raw, err := Marshal(rules, text)
	if err != nil {
		return nil, nil, nil, err
	}
	return raw, text, own, nil
}

// Version is one revision of a workflow with the run settings of today.
type Version struct {
	WorkflowID uuid.UUID
	Name       string
	// Builtin is the key of a built-in workflow, nil for one of a person.
	Builtin    *string
	RevisionID uuid.UUID
	Number     int
	Rules      string
	// Steps carry the run settings and the defaults.
	Steps []gen.Step

	text     []gen.Step
	settings RunSettings
}

// sameText reports whether rules and steps give the text of the version, and
// returns the document they would be stored as.
func (v Version) sameText(rules string, steps []gen.Step, release map[string]int) (bool, []byte, []gen.Step, RunSettings, error) {
	want, text, own, err := textDocument(rules, steps, release)
	if err != nil {
		return false, nil, nil, nil, err
	}
	var limits map[string]int
	if release != nil {
		limits = agentTimeouts(v.text)
	}
	have, _, _, err := textDocument(v.Rules, v.text, limits)
	if err != nil {
		return false, nil, nil, nil, err
	}
	return bytes.Equal(want, have), want, text, own, nil
}

func versionOf(r sqlcgen.GetRevisionRow) (Version, error) {
	rules, text, err := Load(r.Document)
	if err != nil {
		return Version{}, fmt.Errorf("load workflow %s revision %d: %w", r.WorkflowID, r.Revision, err)
	}
	settings, err := parseRunSettings(r.RunSettings)
	if err != nil {
		return Version{}, fmt.Errorf("load workflow %s: %w", r.WorkflowID, err)
	}
	return Version{
		WorkflowID: r.WorkflowID, Name: r.Name, Builtin: r.Builtin, RevisionID: r.RevisionID, Number: int(r.Revision),
		Rules: rules, Steps: mergeSteps(text, settings), text: text, settings: settings,
	}, nil
}

// OfTask returns what a task walks: the revision it is pinned to, or else the
// newest one of the workflow it named, or else of the workflow of its project.
// Every reader of the steps of a task uses it.
func OfTask(ctx context.Context, q *sqlcgen.Queries, pinned, own *uuid.UUID, projectWorkflow uuid.UUID) (Version, error) {
	if pinned != nil {
		return ByRevision(ctx, q, *pinned)
	}
	if own != nil {
		return Newest(ctx, q, *own)
	}
	return Newest(ctx, q, projectWorkflow)
}

// Newest returns the newest revision of a workflow, which a new task takes.
func Newest(ctx context.Context, q *sqlcgen.Queries, workflowID uuid.UUID) (Version, error) {
	row, err := q.GetNewestRevision(ctx, workflowID)
	if err != nil {
		return Version{}, fmt.Errorf("load workflow %s: %w", workflowID, err)
	}
	return versionOf(sqlcgen.GetRevisionRow(row))
}

// ByRevision returns one revision.
func ByRevision(ctx context.Context, q *sqlcgen.Queries, revisionID uuid.UUID) (Version, error) {
	row, err := q.GetRevision(ctx, revisionID)
	if err != nil {
		return Version{}, fmt.Errorf("load revision %s: %w", revisionID, err)
	}
	return versionOf(row)
}

// addRevision stores a new revision and makes nothing the newest one.
func addRevision(ctx context.Context, q *sqlcgen.Queries, workflowID uuid.UUID, document []byte, release *string) (uuid.UUID, error) {
	id, err := q.InsertWorkflowRevision(ctx, sqlcgen.InsertWorkflowRevisionParams{WorkflowID: workflowID, Document: document, Release: release})
	if err != nil {
		return uuid.Nil, fmt.Errorf("store a revision of workflow %s: %w", workflowID, err)
	}
	return id, nil
}

type newWorkflow struct {
	name     string
	builtin  *string
	release  *string
	document []byte
	settings RunSettings
	origin   *uuid.UUID
}

// insertWorkflow creates a workflow with its first revision.
func insertWorkflow(ctx context.Context, q *sqlcgen.Queries, w newWorkflow) (uuid.UUID, error) {
	settings, err := w.settings.encode()
	if err != nil {
		return uuid.Nil, err
	}
	id, err := q.CreateWorkflow(ctx, sqlcgen.CreateWorkflowParams{Name: w.name, Builtin: w.builtin, RunSettings: settings, OriginRevisionID: w.origin})
	if err != nil {
		return uuid.Nil, fmt.Errorf("create workflow: %w", err)
	}
	revision, err := addRevision(ctx, q, id, w.document, w.release)
	if err != nil {
		return uuid.Nil, err
	}
	if err := q.SetWorkflowRevision(ctx, sqlcgen.SetWorkflowRevisionParams{ID: id, RevisionID: &revision}); err != nil {
		return uuid.Nil, fmt.Errorf("set the revision of workflow %s: %w", id, err)
	}
	return id, nil
}

// updateWorkflow writes name and run settings, and the newest revision when
// revision names one.
func updateWorkflow(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID, name string, settings RunSettings, revision *uuid.UUID) error {
	raw, err := settings.encode()
	if err != nil {
		return err
	}
	if err := q.UpdateWorkflow(ctx, sqlcgen.UpdateWorkflowParams{ID: id, Name: name, RunSettings: raw, RevisionID: revision}); err != nil {
		return fmt.Errorf("update workflow %s: %w", id, err)
	}
	return nil
}
