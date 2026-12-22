// SPDX-License-Identifier: Elastic-2.0

// Package settings serves the settings of the instance.
package settings

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
	"github.com/ostendorf-cloud/windkraft/internal/usagestore"
	"github.com/ostendorf-cloud/windkraft/internal/workflow"
)

// Handlers implements the settings operations of the contract.
type Handlers struct {
	pool *pgxpool.Pool
}

// NewHandlers returns the handlers on a pool.
func NewHandlers(pool *pgxpool.Pool) *Handlers { return &Handlers{pool: pool} }

func toAPI(s sqlcgen.Setting) (gen.Settings, error) {
	turns := s.InitiativeTurns
	out := gen.Settings{IndependentFamily: s.IndependentFamily, InitiativeTurns: &turns}
	var err error
	if out.DefaultRun, err = workflow.ChoiceFromJSON(s.DefaultRun); err != nil {
		return gen.Settings{}, err
	}
	if out.InitiativeRun, err = workflow.ChoiceFromJSON(s.InitiativeRun); err != nil {
		return gen.Settings{}, err
	}
	out.SuggestionProjects.Tool = s.SuggestionProjectTool
	out.SuggestionProjects.Prompt = s.SuggestionProjectPrompt
	out.SuggestionProjects.Skill = s.SuggestionProjectSkill
	limits := usagestore.LimitsToAPI(usagestore.Limits{CostMicros: s.TaskLimitCostMicros, Runs: s.TaskLimitRuns, RunSeconds: s.TaskLimitRunSeconds})
	out.TaskLimits = &limits
	out.Skills.RepositoryUrl = s.SkillsRepositoryUrl
	out.Skills.Ref = s.SkillsRef
	return out, nil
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

// ReplaceSettings replaces the settings. Every project named must exist and
// must not be archived.
func (h *Handlers) ReplaceSettings(ctx context.Context, req gen.ReplaceSettingsRequestObject) (gen.ReplaceSettingsResponseObject, error) {
	sp := req.Body.SuggestionProjects
	named := []struct {
		field string
		id    *uuid.UUID
	}{
		{"suggestion_projects.tool", sp.Tool},
		{"suggestion_projects.prompt", sp.Prompt},
		{"suggestion_projects.skill", sp.Skill},
	}
	skills := req.Body.Skills
	if fields := validateSkills(skills.RepositoryUrl, skills.Ref); len(fields) > 0 {
		return nil, problem.Invalid(fields...)
	}
	var out sqlcgen.Setting
	err := db.InTx(ctx, h.pool, func(q *sqlcgen.Queries) error {
		var ids []uuid.UUID
		for _, n := range named {
			if n.id != nil {
				ids = append(ids, *n.id)
			}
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
		limits := usagestore.Limits{CostMicros: current.TaskLimitCostMicros, Runs: current.TaskLimitRuns, RunSeconds: current.TaskLimitRunSeconds}
		if req.Body.TaskLimits != nil {
			if fields := usagestore.ValidateLimits("task_limits", *req.Body.TaskLimits); len(fields) > 0 {
				return problem.Invalid(fields...)
			}
			limits = usagestore.LimitsFromAPI(*req.Body.TaskLimits)
		}
		// A choice is set as sent: a missing or null one is none. The turns switch keeps its value when it is missing.
		params := sqlcgen.UpdateSettingsParams{
			Tool: sp.Tool, Prompt: sp.Prompt, Skill: sp.Skill,
			LimitCostMicros: limits.CostMicros, LimitRuns: limits.Runs, LimitRunSeconds: limits.RunSeconds,
			IndependentFamily:   req.Body.IndependentFamily,
			SkillsRepositoryUrl: skills.RepositoryUrl, SkillsRef: skills.Ref,
			InitiativeTurns: req.Body.InitiativeTurns,
		}
		var accountErrs []gen.FieldError
		for _, c := range []struct {
			field  string
			choice *gen.RunChoice
			dest   *[]byte
		}{
			{"default_run", req.Body.DefaultRun, &params.DefaultRun},
			{"initiative_run", req.Body.InitiativeRun, &params.InitiativeRun},
		} {
			if c.choice == nil {
				continue
			}
			if fields := workflow.ValidateChoice(c.field, *c.choice); len(fields) > 0 {
				return problem.Invalid(fields...)
			}
			if c.choice.Account != nil {
				row, err := q.GetProviderAccount(ctx, *c.choice.Account)
				switch {
				case db.IsNoRows(err):
					accountErrs = append(accountErrs, problem.FieldWithDetail(c.field+".account", gen.UnknownProviderAccount, *c.choice.Account))
				case err != nil:
					return fmt.Errorf("look up the provider account: %w", err)
				default:
					accountErrs = append(accountErrs, workflow.ValidateChoiceAccount(c.field, *c.choice, map[string]string{row.Name: row.Family})...)
				}
			}
			raw, err := workflow.ChoiceToJSON(c.choice)
			if err != nil {
				return err
			}
			*c.dest = raw
		}
		if len(accountErrs) > 0 {
			return problem.Invalid(accountErrs...)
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
	res, err := toAPI(out)
	if err != nil {
		return nil, err
	}
	return gen.ReplaceSettings200JSONResponse(res), nil
}

// validateSkills checks the skills repository and the pin. Both are empty or
// both are set. The address is an HTTPS or SSH address and the pin is a full
// commit or a tag name. A branch cannot be told from a tag by its name: the
// runner fetches tags only, so a branch fails when the run starts.
func validateSkills(url, ref string) []gen.FieldError {
	var fields []gen.FieldError
	if url != "" && !wire.ValidSkillsURL(url) {
		fields = append(fields, problem.Field("skills.repository_url", gen.InvalidRepositoryUrl))
	}
	if ref != "" && !wire.ValidSkillsRef(ref) {
		fields = append(fields, problem.Field("skills.ref", gen.InvalidRef))
	}
	switch {
	case url != "" && ref == "":
		fields = append(fields, problem.Field("skills.ref", gen.SkillsIncomplete))
	case url == "" && ref != "":
		fields = append(fields, problem.Field("skills.repository_url", gen.SkillsIncomplete))
	}
	return fields
}
