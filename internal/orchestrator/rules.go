// SPDX-License-Identifier: Elastic-2.0

package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/auth"
	"github.com/ostendorf-cloud/windkraft/internal/brief"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
	"github.com/ostendorf-cloud/windkraft/internal/events"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
)

// The bounds of the rules of a person.
const (
	maxRules     = 100
	maxRuleChars = 500
)

// ruleValues are what a person decides on about a rule.
type ruleValues struct {
	Text      string     `json:"text"`
	ProjectID *uuid.UUID `json:"project_id"`
	Enabled   bool       `json:"enabled"`
}

type ruleResult struct {
	RuleID uuid.UUID `json:"rule_id"`
}

func ruleValuesOf(r sqlcgen.GetOrchestratorRuleRow) ruleValues {
	return ruleValues{Text: r.Text, ProjectID: r.ProjectID, Enabled: r.Enabled}
}

func ruleToAPI(r sqlcgen.GetOrchestratorRuleRow) gen.OrchestratorRule {
	return gen.OrchestratorRule{
		Id: r.ID, Text: r.Text, ProjectId: r.ProjectID, ProjectName: r.ProjectName, Enabled: r.Enabled,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func checkRuleText(text string) error {
	switch {
	case strings.TrimSpace(text) == "" || !utf8.ValidString(text):
		return problem.Invalid(problem.Field("text", gen.Required))
	case utf8.RuneCountInString(text) > maxRuleChars:
		return problem.Invalid(problem.Field("text", gen.TooLong))
	}
	return nil
}

func checkRuleProject(ctx context.Context, q *sqlcgen.Queries, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	if _, err := q.GetProject(ctx, *id); db.IsNoRows(err) {
		return problem.Invalid(problem.Field("project_id", gen.UnknownProject))
	} else if err != nil {
		return fmt.Errorf("read the project: %w", err)
	}
	return nil
}

// checkRuleSize refuses rules that would make the enabled ones exceed their part
// of the brief. skip is the rule the values replace.
func checkRuleSize(ctx context.Context, q *sqlcgen.Queries, skip uuid.UUID, vs ...ruleValues) error {
	var rules []brief.OwnerRule
	for _, v := range vs {
		if v.Enabled {
			rules = append(rules, brief.OwnerRule{Text: v.Text, ProjectID: v.ProjectID})
		}
	}
	// Rules that are off take no room.
	if len(rules) == 0 {
		return nil
	}
	rows, err := q.ListOrchestratorRules(ctx)
	if err != nil {
		return fmt.Errorf("list the rules: %w", err)
	}
	for _, r := range rows {
		if r.Enabled && r.ID != skip {
			rules = append(rules, brief.OwnerRule{Text: r.Text, ProjectID: r.ProjectID})
		}
	}
	if brief.RulesBytes(rules) > brief.MaxTurnRulesBytes {
		return problem.Conflict(fmt.Sprintf("The enabled rules would exceed %d bytes in the brief. Disable or shorten one first.", brief.MaxTurnRulesBytes))
	}
	return nil
}

// checkRules checks the text and project of every rule and names all that are
// wrong at once. field is the name of a field of the rule at an index.
func checkRules(ctx context.Context, q *sqlcgen.Queries, vs []ruleValues, field func(int, string) string) error {
	var fields []gen.FieldError
	for i, v := range vs {
		for _, err := range []error{checkRuleText(v.Text), checkRuleProject(ctx, q, v.ProjectID)} {
			if err == nil {
				continue
			}
			var wrong *problem.Error
			if !errors.As(err, &wrong) {
				return err
			}
			for _, f := range wrong.Fields {
				f.Field = field(i, f.Field)
				fields = append(fields, f)
			}
		}
	}
	if len(fields) > 0 {
		return problem.Invalid(fields...)
	}
	return nil
}

// oneRule keeps the field names of a request that holds a single rule.
func oneRule(_ int, name string) string { return name }

// addRules stores new rules in their order, under the lock of the rules: all of
// them or none. It returns their IDs.
func addRules(ctx context.Context, tx *engine.Tx, vs []ruleValues, field func(int, string) string) ([]uuid.UUID, error) {
	q := tx.Queries()
	if err := q.LockOrchestratorRules(ctx); err != nil {
		return nil, fmt.Errorf("lock the rules: %w", err)
	}
	if err := checkRules(ctx, q, vs, field); err != nil {
		return nil, err
	}
	rows, err := q.ListOrchestratorRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the rules: %w", err)
	}
	if len(rows) >= maxRules {
		return nil, problem.Conflict(fmt.Sprintf("There are %d rules already. Delete one first.", maxRules))
	}
	if len(rows)+len(vs) > maxRules {
		return nil, problem.Conflict(fmt.Sprintf("There would be more than %d rules. Delete some first.", maxRules))
	}
	if err := checkRuleSize(ctx, q, uuid.Nil, vs...); err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(vs))
	for _, v := range vs {
		id, err := q.InsertOrchestratorRule(ctx, sqlcgen.InsertOrchestratorRuleParams{Text: v.Text, ProjectID: v.ProjectID, Enabled: v.Enabled})
		if err != nil {
			return nil, fmt.Errorf("insert the rule: %w", err)
		}
		ids = append(ids, id)
	}
	tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: ids[0]})
	return ids, nil
}

// addRule stores one new rule.
func addRule(ctx context.Context, tx *engine.Tx, v ruleValues) (uuid.UUID, error) {
	ids, err := addRules(ctx, tx, []ruleValues{v}, oneRule)
	if err != nil {
		return uuid.Nil, err
	}
	return ids[0], nil
}

// newRuleValues are the values of a rule a request creates. It is on unless the
// request says otherwise.
func newRuleValues(b gen.OrchestratorRuleCreate) ruleValues {
	return ruleValues{Text: b.Text, ProjectID: b.ProjectId, Enabled: b.Enabled == nil || *b.Enabled}
}

// changeRule applies the fields an update names, under the lock of the rules.
func changeRule(ctx context.Context, tx *engine.Tx, id uuid.UUID, b gen.OrchestratorRuleUpdate) error {
	q := tx.Queries()
	if err := q.LockOrchestratorRules(ctx); err != nil {
		return fmt.Errorf("lock the rules: %w", err)
	}
	row, err := q.GetOrchestratorRule(ctx, id)
	if db.IsNoRows(err) {
		return problem.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read the rule: %w", err)
	}
	v := ruleValuesOf(row)
	if b.Text != nil {
		v.Text = *b.Text
	}
	if b.ProjectId != nil {
		v.ProjectID = b.ProjectId
	}
	if b.AllProjects != nil && *b.AllProjects {
		if b.ProjectId != nil {
			return problem.Invalid(problem.FieldWithDetail("all_projects", gen.InvalidFormat, "Name a project or all of them."))
		}
		v.ProjectID = nil
	}
	if b.Enabled != nil {
		v.Enabled = *b.Enabled
	}
	return storeRule(ctx, tx, id, v)
}

func storeRule(ctx context.Context, tx *engine.Tx, id uuid.UUID, v ruleValues) error {
	q := tx.Queries()
	if err := checkRuleText(v.Text); err != nil {
		return err
	}
	if err := checkRuleProject(ctx, q, v.ProjectID); err != nil {
		return err
	}
	if err := checkRuleSize(ctx, q, id, v); err != nil {
		return err
	}
	if err := q.UpdateOrchestratorRule(ctx, sqlcgen.UpdateOrchestratorRuleParams{ID: id, Text: v.Text, ProjectID: v.ProjectID, Enabled: v.Enabled}); err != nil {
		return fmt.Errorf("update the rule: %w", err)
	}
	tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: id})
	return nil
}

// planCreateRule plans the proposal of a rule. Its key is fixed to ask, so it is
// performed only when a person accepts it.
func (g *Gate) planCreateRule(_ context.Context, _ *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.OrchestratorRuleCreate](a)
	if err != nil {
		return plan{}, err
	}
	if err := checkRuleText(body.Text); err != nil {
		return plan{}, err
	}
	v := newRuleValues(body)
	return plan{key: gen.KeyRules, perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
		id, err := addRule(ctx, tx, v)
		if err != nil {
			return performed{}, err
		}
		return performed{status: http.StatusCreated, result: ruleResult{RuleID: id}, ruleID: &id}, nil
	}}, nil
}

func (g *Gate) planUpdateRule(ctx context.Context, tx *engine.Tx, a Action) (plan, error) {
	body, err := bodyOf[gen.OrchestratorRuleUpdate](a)
	if err != nil {
		return plan{}, err
	}
	if a.RuleID == nil {
		return plan{}, problem.ErrNotFound
	}
	id := *a.RuleID
	row, err := tx.Queries().GetOrchestratorRule(ctx, id)
	if db.IsNoRows(err) {
		return plan{}, problem.ErrNotFound
	}
	if err != nil {
		return plan{}, fmt.Errorf("read the rule: %w", err)
	}
	return plan{key: gen.KeyRules, before: ruleValuesOf(row), perform: func(ctx context.Context, tx *engine.Tx, _ engine.Actor) (performed, error) {
		if err := changeRule(ctx, tx, id, body); err != nil {
			return performed{}, err
		}
		after, err := tx.Queries().GetOrchestratorRule(ctx, id)
		if err != nil {
			return performed{}, fmt.Errorf("read the rule: %w", err)
		}
		return performed{status: http.StatusOK, result: ruleValuesOf(after), ruleID: &id}, nil
	}}, nil
}

// disableRule takes back a rule a person accepted: it is turned off.
func disableRule(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
	if l.RuleID == nil {
		return nil, errChanged
	}
	off := false
	return nil, changeRule(ctx, tx, *l.RuleID, gen.OrchestratorRuleUpdate{Enabled: &off})
}

// restoreRule puts the values from before an accepted change back.
func restoreRule(ctx context.Context, tx *engine.Tx, l sqlcgen.OrchestratorLog, _ takeBackRequest) (map[string]any, error) {
	before, err := decode[ruleValues](l.Before)
	if err != nil {
		return nil, err
	}
	after, err := decode[ruleValues](l.Result)
	if err != nil {
		return nil, err
	}
	if l.RuleID == nil {
		return nil, errChanged
	}
	q := tx.Queries()
	if err := q.LockOrchestratorRules(ctx); err != nil {
		return nil, fmt.Errorf("lock the rules: %w", err)
	}
	row, err := q.GetOrchestratorRule(ctx, *l.RuleID)
	if db.IsNoRows(err) {
		return nil, errChanged
	}
	if err != nil {
		return nil, fmt.Errorf("read the rule: %w", err)
	}
	now, err := jsonOf(ruleValuesOf(row))
	if err != nil {
		return nil, err
	}
	want, err := jsonOf(after)
	if err != nil {
		return nil, err
	}
	if same, err := sameJSON(now, want); err != nil {
		return nil, err
	} else if !same {
		return nil, errChanged
	}
	return nil, storeRule(ctx, tx, *l.RuleID, before)
}

// ListOrchestratorRules returns the rules.
func (h *Handlers) ListOrchestratorRules(ctx context.Context, _ gen.ListOrchestratorRulesRequestObject) (gen.ListOrchestratorRulesResponseObject, error) {
	rows, err := sqlcgen.New(h.gate.svc.Pool()).ListOrchestratorRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the rules: %w", err)
	}
	items := make([]gen.OrchestratorRule, 0, len(rows))
	for _, r := range rows {
		items = append(items, ruleToAPI(sqlcgen.GetOrchestratorRuleRow(r)))
	}
	return gen.ListOrchestratorRules200JSONResponse{Items: items}, nil
}

// CreateOrchestratorRule adds a rule of a person.
func (h *Handlers) CreateOrchestratorRule(ctx context.Context, req gen.CreateOrchestratorRuleRequestObject) (gen.CreateOrchestratorRuleResponseObject, error) {
	if _, err := auth.SessionUser(ctx); err != nil {
		return nil, err
	}
	v := newRuleValues(*req.Body)
	var out gen.OrchestratorRule
	err := h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		id, err := addRule(ctx, tx, v)
		if err != nil {
			return err
		}
		row, err := tx.Queries().GetOrchestratorRule(ctx, id)
		out = ruleToAPI(row)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.CreateOrchestratorRule201JSONResponse(out), nil
}

// ImportOrchestratorRules adds several rules of a person, all of them or none.
func (h *Handlers) ImportOrchestratorRules(ctx context.Context, req gen.ImportOrchestratorRulesRequestObject) (gen.ImportOrchestratorRulesResponseObject, error) {
	if _, err := auth.SessionUser(ctx); err != nil {
		return nil, err
	}
	vs := make([]ruleValues, 0, len(req.Body.Rules))
	for _, b := range req.Body.Rules {
		vs = append(vs, newRuleValues(b))
	}
	items := make([]gen.OrchestratorRule, 0, len(vs))
	err := h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		items = items[:0]
		ids, err := addRules(ctx, tx, vs, func(i int, name string) string { return fmt.Sprintf("rules[%d].%s", i, name) })
		if err != nil {
			return err
		}
		for _, id := range ids {
			row, err := tx.Queries().GetOrchestratorRule(ctx, id)
			if err != nil {
				return fmt.Errorf("read the rule: %w", err)
			}
			items = append(items, ruleToAPI(row))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.ImportOrchestratorRules201JSONResponse{Items: items}, nil
}

// UpdateOrchestratorRule changes a rule.
func (h *Handlers) UpdateOrchestratorRule(ctx context.Context, req gen.UpdateOrchestratorRuleRequestObject) (gen.UpdateOrchestratorRuleResponseObject, error) {
	if _, err := auth.SessionUser(ctx); err != nil {
		return nil, err
	}
	var out gen.OrchestratorRule
	err := h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		if err := changeRule(ctx, tx, req.RuleId, *req.Body); err != nil {
			return err
		}
		row, err := tx.Queries().GetOrchestratorRule(ctx, req.RuleId)
		out = ruleToAPI(row)
		return err
	})
	if err != nil {
		return nil, err
	}
	return gen.UpdateOrchestratorRule200JSONResponse(out), nil
}

// DeleteOrchestratorRule deletes a rule.
func (h *Handlers) DeleteOrchestratorRule(ctx context.Context, req gen.DeleteOrchestratorRuleRequestObject) (gen.DeleteOrchestratorRuleResponseObject, error) {
	if _, err := auth.SessionUser(ctx); err != nil {
		return nil, err
	}
	err := h.gate.svc.Do(ctx, func(tx *engine.Tx) error {
		n, err := tx.Queries().DeleteOrchestratorRule(ctx, req.RuleId)
		if err != nil {
			return fmt.Errorf("delete the rule: %w", err)
		}
		if n == 0 {
			return problem.ErrNotFound
		}
		tx.Publish(events.Event{Kind: events.KindOrchestrator, ID: req.RuleId})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return gen.DeleteOrchestratorRule204Response{}, nil
}
