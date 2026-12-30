// SPDX-License-Identifier: Elastic-2.0

// Package settings serves the settings of the instance.
package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Handlers implements the settings operations of the contract.
type Handlers struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// NewHandlers returns the handlers on a pool.
func NewHandlers(pool *pgxpool.Pool) *Handlers { return &Handlers{pool: pool, now: time.Now} }

func ptr[T any](v T) *T { return &v }

// rawChoice is a stored choice as the JSON of the answer: null when there is none.
func rawChoice(stored []byte) json.RawMessage {
	if len(stored) == 0 {
		return json.RawMessage("null")
	}
	return json.RawMessage(stored)
}

func toAPI(s sqlcgen.Setting) (gen.Settings, error) {
	out := gen.Settings{IndependentFamily: s.IndependentFamily}
	out.DefaultRun = rawChoice(s.DefaultRun)
	out.DecisionsProject = json.RawMessage("null")
	if s.DecisionsProjectID != nil {
		id, err := json.Marshal(*s.DecisionsProjectID)
		if err != nil {
			return gen.Settings{}, fmt.Errorf("write the setting decisions_project: %w", err)
		}
		out.DecisionsProject = id
	}
	// The column holds a list that was checked when it was written.
	runs, err := OpinionRuns(s.OpinionRuns)
	if err != nil {
		return gen.Settings{}, err
	}
	out.OpinionRuns = &runs
	out.SuggestionProjects.Tool = s.SuggestionProjectTool
	out.SuggestionProjects.Prompt = s.SuggestionProjectPrompt
	out.SuggestionProjects.Skill = s.SuggestionProjectSkill
	review := gen.UsageReviewSettings{Weekly: s.UsageReviewSince != nil}
	run, err := workflow.ChoiceFromJSON(s.UsageReviewRun)
	if err != nil {
		return gen.Settings{}, fmt.Errorf("read the setting usage_review_run: %w", err)
	}
	review.Run = run
	out.UsageReview = &review
	if s.CommandOutputChars != nil {
		n := int(*s.CommandOutputChars)
		out.CommandOutputChars = &n
	}
	out.RunWarningTokens, out.RunStopTokens = s.RunWarningTokens, s.RunStopTokens
	limits := usagestore.LimitsToAPI(usagestore.Limits{Tokens: s.TaskLimitTokens, CostMicros: s.TaskLimitCostMicros, Runs: s.TaskLimitRuns, RunSeconds: s.TaskLimitRunSeconds})
	out.TaskLimits = &limits
	return out, nil
}

// OpinionRuns reads the models of the setting opinion_runs. It is never nil.
func OpinionRuns(stored []byte) ([]gen.RunChoice, error) {
	runs := []gen.RunChoice{}
	if len(stored) == 0 {
		return runs, nil
	}
	if err := json.Unmarshal(stored, &runs); err != nil {
		return nil, fmt.Errorf("read the setting opinion_runs: %w", err)
	}
	return runs, nil
}

// ValidateModels checks the models of a round: 2 to 5 different choices, each
// checked like default_run. An empty list is valid: it names none.
func ValidateModels(ctx context.Context, q *sqlcgen.Queries, field string, runs []gen.RunChoice) ([]gen.FieldError, error) {
	switch {
	case len(runs) == 0:
		return nil, nil
	case len(runs) < engine.MinOpinionModels:
		return []gen.FieldError{problem.Field(field, gen.TooShort)}, nil
	case len(runs) > engine.MaxOpinionModels:
		return []gen.FieldError{problem.Field(field, gen.TooLong)}, nil
	}
	var fields []gen.FieldError
	seen := map[string]bool{}
	for i, choice := range runs {
		found, err := ValidateRun(ctx, q, fmt.Sprintf("%s[%d]", field, i), choice)
		if err != nil {
			return nil, err
		}
		fields = append(fields, found...)
		raw, err := workflow.ChoiceToJSON(&choice)
		if err != nil {
			return nil, err
		}
		if seen[string(raw)] {
			fields = append(fields, problem.Field(field, gen.NotUnique))
		}
		seen[string(raw)] = true
	}
	return fields, nil
}

// ValidateRun checks a choice and, when it names an account, that the account
// exists and fits the provider.
func ValidateRun(ctx context.Context, q *sqlcgen.Queries, field string, choice gen.RunChoice) ([]gen.FieldError, error) {
	if fields := workflow.ValidateChoice(field, choice); len(fields) > 0 || choice.Account == nil {
		return fields, nil
	}
	row, err := q.GetProviderAccount(ctx, *choice.Account)
	switch {
	case db.IsNoRows(err):
		return []gen.FieldError{problem.FieldWithDetail(field+".account", gen.UnknownProviderAccount, *choice.Account)}, nil
	case err != nil:
		return nil, fmt.Errorf("look up the provider account: %w", err)
	}
	return workflow.ValidateChoiceAccount(field, choice, map[string]string{row.Name: row.Family}), nil
}

// GetSettings returns the settings.
func (h *Handlers) GetSettings(ctx context.Context, _ gen.GetSettingsRequestObject) (gen.GetSettingsResponseObject, error) {
	row, err := sqlcgen.New(h.pool).GetSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("get settings: %w", err)
	}
	out, err := toAPI(row)
	if err != nil {
		return nil, err
	}
	return gen.GetSettings200JSONResponse(out), nil
}

// ReplaceSettings writes the settings. A field the body does not have keeps its value. Every project
// named must exist and must not be archived.
func (h *Handlers) ReplaceSettings(ctx context.Context, req gen.ReplaceSettingsRequestObject) (gen.ReplaceSettingsResponseObject, error) {
	// Only the projects the body names are checked: a kept one can be archived by now.
	var sp gen.SuggestionProjects
	if req.Body.SuggestionProjects != nil {
		sp = *req.Body.SuggestionProjects
	}
	named := []struct {
		field string
		id    *uuid.UUID
	}{
		{"suggestion_projects.tool", sp.Tool},
		{"suggestion_projects.prompt", sp.Prompt},
		{"suggestion_projects.skill", sp.Skill},
	}
	// A missing field keeps the current project and null clears it.
	var records *uuid.UUID
	raw := bytes.TrimSpace(req.Body.DecisionsProject)
	if len(raw) > 0 && string(raw) != "null" {
		var id uuid.UUID
		if err := json.Unmarshal(raw, &id); err != nil {
			return nil, problem.Invalid(problem.Field("decisions_project", gen.InvalidFormat))
		}
		records = &id
		named = append(named, struct {
			field string
			id    *uuid.UUID
		}{"decisions_project", records})
	}
	var out sqlcgen.Setting
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		var ids []uuid.UUID
		for _, n := range named {
			if n.id != nil {
				ids = append(ids, *n.id)
			}
		}
		// A rename of an account waits, so that no old name is stored.
		if err := q.LockProviderAccounts(ctx); err != nil {
			return fmt.Errorf("lock provider accounts: %w", err)
		}
		current, err := q.GetSettingsForShare(ctx)
		if err != nil {
			return fmt.Errorf("read settings: %w", err)
		}
		states, err := q.ListProjectStates(ctx, ids)
		if err != nil {
			return fmt.Errorf("look up projects: %w", err)
		}
		archived := make(map[uuid.UUID]bool, len(states))
		for _, s := range states {
			archived[s.ID] = s.Archived
		}
		var fields []gen.FieldError
		for _, n := range named {
			if n.id == nil {
				continue
			}
			switch isArchived, exists := archived[*n.id]; {
			case !exists:
				fields = append(fields, problem.Field(n.field, gen.UnknownProject))
			case isArchived:
				fields = append(fields, problem.Field(n.field, gen.ArchivedProject))
			}
		}
		if len(fields) > 0 {
			return problem.Invalid(fields...)
		}
		// A body without task_limits keeps the current limits.
		limits := usagestore.Limits{Tokens: current.TaskLimitTokens, CostMicros: current.TaskLimitCostMicros, Runs: current.TaskLimitRuns, RunSeconds: current.TaskLimitRunSeconds}
		if req.Body.TaskLimits != nil {
			if fields := usagestore.ValidateLimits("task_limits", *req.Body.TaskLimits); len(fields) > 0 {
				return problem.Invalid(fields...)
			}
			limits = usagestore.LimitsFromAPI(*req.Body.TaskLimits)
			if len(req.Body.TaskLimits.Tokens) == 0 {
				limits.Tokens = current.TaskLimitTokens
			}
		}
		// A missing choice keeps its current value and null clears it.
		if raw := req.Body.CommandOutputChars; len(raw) > 0 && json.Unmarshal(raw, &current.CommandOutputChars) != nil {
			return problem.Invalid(problem.Field("command_output_chars", gen.OutOfRange))
		}
		if raw := req.Body.RunWarningTokens; len(raw) > 0 && json.Unmarshal(raw, &current.RunWarningTokens) != nil {
			return problem.Invalid(problem.Field("run_warning_tokens", gen.OutOfRange))
		}
		if raw := req.Body.RunStopTokens; len(raw) > 0 && json.Unmarshal(raw, &current.RunStopTokens) != nil {
			return problem.Invalid(problem.Field("run_stop_tokens", gen.OutOfRange))
		}
		if err := workflow.ValidateTokenDefaults(ctx, q, current); err != nil {
			return err
		}
		params := sqlcgen.UpdateSettingsParams{
			CommandOutputChars: current.CommandOutputChars, RunWarningTokens: current.RunWarningTokens, RunStopTokens: current.RunStopTokens, TaskLimitTokens: limits.Tokens,
			Tool: current.SuggestionProjectTool, Prompt: current.SuggestionProjectPrompt, Skill: current.SuggestionProjectSkill,
			LimitCostMicros: limits.CostMicros, LimitRuns: limits.Runs, LimitRunSeconds: limits.RunSeconds,
			IndependentFamily:  current.IndependentFamily,
			DecisionsProjectID: current.DecisionsProjectID,
		}
		if len(raw) > 0 {
			params.DecisionsProjectID = records
		}
		if req.Body.SuggestionProjects != nil {
			params.Tool, params.Prompt, params.Skill = sp.Tool, sp.Prompt, sp.Skill
		}
		if req.Body.IndependentFamily != nil {
			params.IndependentFamily = *req.Body.IndependentFamily
		}
		var accountErrs []gen.FieldError
		for _, c := range []struct {
			field   string
			body    json.RawMessage
			current []byte
			dest    *[]byte
		}{
			{"default_run", req.Body.DefaultRun, current.DefaultRun, &params.DefaultRun},
		} {
			trimmed := bytes.TrimSpace(c.body)
			switch {
			case len(trimmed) == 0:
				// A missing field keeps the current choice.
				*c.dest = c.current
				continue
			case string(trimmed) == "null":
				*c.dest = nil
				continue
			}
			var choice gen.RunChoice
			dec := json.NewDecoder(bytes.NewReader(trimmed))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&choice); err != nil {
				return problem.Invalid(problem.Field(c.field, gen.InvalidFormat))
			}
			fields, err := ValidateRun(ctx, q, c.field, choice)
			if err != nil {
				return err
			}
			accountErrs = append(accountErrs, fields...)
			raw, err := workflow.ChoiceToJSON(&choice)
			if err != nil {
				return err
			}
			*c.dest = raw
		}
		// A missing list keeps the current one, and an empty one turns the setting off.
		params.OpinionRuns = current.OpinionRuns
		if req.Body.OpinionRuns != nil {
			fields, err := ValidateModels(ctx, q, "opinion_runs", *req.Body.OpinionRuns)
			if err != nil {
				return err
			}
			accountErrs = append(accountErrs, fields...)
			raw, err := json.Marshal(*req.Body.OpinionRuns)
			if err != nil {
				return fmt.Errorf("write the setting opinion_runs: %w", err)
			}
			params.OpinionRuns = raw
		}
		// A missing object keeps the usage review as it is.
		review := sqlcgen.SetUsageReviewSettingsParams{Since: current.UsageReviewSince, Run: current.UsageReviewRun}
		if wanted := req.Body.UsageReview; wanted != nil {
			switch {
			case !wanted.Weekly:
				review.Since = nil
			case review.Since == nil:
				// Saving again while it is on keeps the moment it was switched on.
				review.Since = ptr(h.now())
			}
			review.Run = nil
			if wanted.Run != nil {
				fields, err := ValidateRun(ctx, q, "usage_review.run", *wanted.Run)
				if err != nil {
					return err
				}
				accountErrs = append(accountErrs, fields...)
				if review.Run, err = workflow.ChoiceToJSON(wanted.Run); err != nil {
					return err
				}
			}
		}
		if len(accountErrs) > 0 {
			return problem.Invalid(accountErrs...)
		}
		if req.Body.UsageReview != nil {
			if err := q.SetUsageReviewSettings(ctx, review); err != nil {
				return fmt.Errorf("update the usage review setting: %w", err)
			}
		}
		out, err = q.UpdateSettings(ctx, params)
		if err != nil {
			return fmt.Errorf("update settings: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	body, err := toAPI(out)
	if err != nil {
		return nil, err
	}
	return gen.ReplaceSettings200JSONResponse(body), nil
}
