// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Install brings the stored workflows to this release, in one transaction. It
// runs at every start and changes nothing when there is nothing to change:
//
//  1. Every document of an older release is converted to the current shape and
//     becomes the first revision and the run settings of its workflow.
//  2. A workflow that a release created as a default, and whose structure
//     nobody changed, becomes the built-in workflow in place.
//  3. Every other workflow stays the person's own. One with the name of a
//     built-in workflow is renamed.
//  4. The built-in workflows get a new revision when the release has a new text.
//     What runs a step and a time limit a person set stay.
//  5. Every open task that already has a run is pinned to the newest revision.
func Install(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger, release string) error {
	releases, err := Builtins()
	if err != nil {
		return err
	}
	return db.InTx(ctx, pool, func(q *sqlcgen.Queries) error {
		// One start at a time.
		if err := q.LockDefaults(ctx); err != nil {
			return fmt.Errorf("lock the workflows: %w", err)
		}
		rows, err := q.ListWorkflowsForUpdate(ctx)
		if err != nil {
			return fmt.Errorf("list workflows: %w", err)
		}
		in := install{q: q, logger: logger, release: release, rows: make([]*workflowRow, 0, len(rows))}
		for _, w := range rows {
			row, err := readRow(w)
			if err != nil {
				return err
			}
			for _, what := range row.doc.leftOut {
				logger.WarnContext(ctx, "left a part out of a converted instruction, it is too long", "workflow", w.Name, "left_out", what)
			}
			in.rows = append(in.rows, row)
		}
		for _, b := range releases {
			if err := in.adopt(ctx, b); err != nil {
				return err
			}
		}
		if err := in.keep(ctx, releases); err != nil {
			return err
		}
		for _, b := range releases {
			if err := in.sync(ctx, b); err != nil {
				return err
			}
		}
		pinned, err := q.PinStartedTasks(ctx)
		if err != nil {
			return fmt.Errorf("pin the started tasks: %w", err)
		}
		if pinned > 0 {
			logger.InfoContext(ctx, "pinned started tasks to the newest revision of their workflow", "tasks", pinned)
		}
		return nil
	})
}

type workflowRow struct {
	sqlcgen.ListWorkflowsForUpdateRow
	// older is a row of an older release, which still has a document.
	older bool
	// doc is the document of an older release, or else the newest revision.
	doc      stored
	settings RunSettings
}

func readRow(w sqlcgen.ListWorkflowsForUpdateRow) (*workflowRow, error) {
	older := w.Document != nil
	raw := []byte(w.Document)
	if !older {
		raw = w.RevisionDocument
	}
	doc, err := load(raw)
	if err != nil {
		return nil, fmt.Errorf("convert workflow %s: %w", w.Name, err)
	}
	settings, err := parseRunSettings(w.RunSettings)
	if err != nil {
		return nil, fmt.Errorf("convert workflow %s: %w", w.Name, err)
	}
	return &workflowRow{ListWorkflowsForUpdateRow: w, older: older, doc: doc, settings: settings}, nil
}

type install struct {
	q       *sqlcgen.Queries
	logger  *slog.Logger
	release string
	rows    []*workflowRow
}

func (in *install) builtin(key string) *workflowRow {
	for _, r := range in.rows {
		if r.Builtin != nil && *r.Builtin == key {
			return r
		}
	}
	return nil
}

// adopt makes the oldest workflow that a release created as this built-in one
// the built-in one.
func (in *install) adopt(ctx context.Context, b Builtin) error {
	if in.builtin(b.Key) != nil {
		return nil
	}
	var found *workflowRow
	for _, r := range in.rows {
		if r.Builtin != nil || r.Name != b.Name || r.doc.shape >= CurrentShape || !legacyStructureSet()[b.Key+" "+structureHash(r.doc.steps)] {
			continue
		}
		if found == nil || r.CreatedAt.Before(found.CreatedAt) {
			found = r
		}
	}
	if found == nil {
		return nil
	}
	if len(found.doc.own) > 0 {
		name := unusedName(b.Name, "previous", in.names())
		raw, _, own, err := textDocument(found.doc.rules, found.doc.steps, nil)
		if err != nil {
			return err
		}
		if _, err := insertWorkflow(ctx, in.q, newWorkflow{name: name, document: raw, settings: own}); err != nil {
			return fmt.Errorf("keep the previous version of %s: %w", b.Name, err)
		}
		// It is stored, so keep needs only its name.
		in.rows = append(in.rows, &workflowRow{ListWorkflowsForUpdateRow: sqlcgen.ListWorkflowsForUpdateRow{Name: name}, doc: stored{shape: CurrentShape}})
		in.logger.WarnContext(ctx, "the built-in workflow replaces texts or skills of its own, the old version is kept",
			"workflow", b.Name, "kept_as", name, "steps", strings.Join(found.doc.own, ", "))
	}
	if err := in.q.SetWorkflowBuiltin(ctx, sqlcgen.SetWorkflowBuiltinParams{ID: found.ID, Builtin: &b.Key}); err != nil {
		return fmt.Errorf("adopt workflow %s: %w", b.Name, err)
	}
	found.Builtin = &b.Key
	in.logger.InfoContext(ctx, "a workflow is the built-in workflow now", "workflow", b.Name)
	return nil
}

func (in *install) names() []string {
	names := make([]string, 0, len(in.rows))
	for _, r := range in.rows {
		if r.DeletedAt == nil {
			names = append(names, r.Name)
		}
	}
	return names
}

// keep stores the workflows of people that come from an older release or that
// have the name of a built-in workflow.
func (in *install) keep(ctx context.Context, releases []Builtin) error {
	for _, r := range in.rows {
		if r.Builtin != nil || r.DeletedAt != nil {
			continue
		}
		name := r.Name
		if slices.ContainsFunc(releases, func(b Builtin) bool { return b.Name == name }) {
			name = unusedName(name, "own", in.names())
		}
		if name == r.Name && !r.older {
			continue
		}
		settings, revision := r.settings, (*uuid.UUID)(nil)
		if r.older {
			raw, _, own, err := textDocument(r.doc.rules, r.doc.steps, nil)
			if err != nil {
				return err
			}
			id, err := addRevision(ctx, in.q, r.ID, raw, nil)
			if err != nil {
				return err
			}
			settings, revision = own, &id
		}
		if err := updateWorkflow(ctx, in.q, r.ID, name, settings, revision); err != nil {
			return fmt.Errorf("store workflow %s: %w", r.Name, err)
		}
		in.logger.InfoContext(ctx, "updated a workflow of a person", "workflow", r.Name, "name", name, "from_shape", r.doc.shape)
		r.Name = name
	}
	return nil
}

// sync creates a built-in workflow that is missing and brings an existing one
// to the release. It does not check the accounts the choices name: an account
// that was removed must not stop the server.
func (in *install) sync(ctx context.Context, b Builtin) error {
	limits := agentTimeouts(b.Steps)
	want, _, _, err := textDocument(b.Rules, b.Steps, limits)
	if err != nil {
		return err
	}
	row := in.builtin(b.Key)
	if row == nil {
		if _, err := insertWorkflow(ctx, in.q, newWorkflow{name: b.Name, builtin: &b.Key, release: &in.release, document: want}); err != nil {
			return fmt.Errorf("create workflow %s: %w", b.Name, err)
		}
		in.logger.InfoContext(ctx, "created a built-in workflow", "workflow", b.Name)
		return nil
	}
	settings, same := row.settings, false
	if row.older {
		settings = ownRunSettings(row.doc.steps, row.doc.releaseTimeouts)
	} else {
		have, _, _, err := textDocument(row.doc.rules, row.doc.steps, agentTimeouts(row.doc.steps))
		if err != nil {
			return err
		}
		same = bytes.Equal(want, have)
		if same && row.Name == b.Name {
			return nil
		}
	}
	var revision *uuid.UUID
	if !same {
		id, err := addRevision(ctx, in.q, row.ID, want, &in.release)
		if err != nil {
			return err
		}
		revision = &id
	}
	if err := updateWorkflow(ctx, in.q, row.ID, b.Name, settings, revision); err != nil {
		return fmt.Errorf("update workflow %s: %w", b.Name, err)
	}
	in.logger.InfoContext(ctx, "updated a built-in workflow to this release", "workflow", b.Name)
	return nil
}

// agentTimeouts returns the time limit of each agent step by key.
func agentTimeouts(steps []gen.Step) map[string]int {
	out := map[string]int{}
	for _, s := range steps {
		if s.Agent != nil && s.Agent.TimeoutSeconds != nil {
			out[s.Key] = *s.Agent.TimeoutSeconds
		}
	}
	return out
}

// ownRunSettings returns the run settings a person chose in the document of a
// built-in workflow of an older release: run, fallbacks and a time limit that
// differs from the one the row got from its release. A release up to 0.8 gave
// every agent step the default of the contract.
func ownRunSettings(steps []gen.Step, shipped map[string]int) RunSettings {
	out := RunSettings{}
	for _, s := range steps {
		if s.Agent == nil {
			continue
		}
		base, ok := shipped[s.Key]
		if !ok {
			base = defaultAgentTimeout
		}
		setting := RunSetting{Run: s.Agent.Run, Fallbacks: s.Agent.Fallbacks}
		if s.Agent.TimeoutSeconds != nil && *s.Agent.TimeoutSeconds != base {
			setting.TimeoutSeconds = s.Agent.TimeoutSeconds
		}
		if !setting.empty() {
			out[s.Key] = setting
		}
	}
	return out
}

// unusedName returns "name (label)", with a number when a workflow has that
// name already.
func unusedName(name, label string, taken []string) string {
	// The limit of a name in the contract and the database is 100 characters.
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	out := fmt.Sprintf("%s (%s)", name, label)
	for n := 2; slices.Contains(taken, out); n++ {
		out = fmt.Sprintf("%s (%s %d)", name, label, n)
	}
	return out
}
