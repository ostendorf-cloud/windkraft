// SPDX-License-Identifier: Elastic-2.0

package workflow

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// Install brings the stored workflows to this release, in one transaction. It
// runs at every start and changes nothing when there is nothing to change:
//
//  1. Every document of an older shape is converted.
//  2. A workflow that a release created as a default, and whose structure
//     nobody changed, becomes the built-in workflow in place.
//  3. Every other workflow stays the person's own. One with the name of a
//     built-in workflow is renamed.
//  4. The built-in workflows get the rules and steps of this release. What runs
//     a step and a time limit a person set stay.
func Install(ctx context.Context, pool *pgxpool.Pool, logger *slog.Logger) error {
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
		in := install{q: q, logger: logger, rows: make([]*workflowRow, 0, len(rows))}
		for _, w := range rows {
			doc, err := load(w.Document)
			if err != nil {
				return fmt.Errorf("convert workflow %s: %w", w.Name, err)
			}
			for _, what := range doc.leftOut {
				logger.WarnContext(ctx, "left a part out of a converted instruction, it is too long", "workflow", w.Name, "left_out", what)
			}
			in.rows = append(in.rows, &workflowRow{Workflow: w, doc: doc})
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
		return nil
	})
}

type workflowRow struct {
	sqlcgen.Workflow
	doc stored
}

type install struct {
	q      *sqlcgen.Queries
	logger *slog.Logger
	rows   []*workflowRow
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
		raw, err := Marshal(found.doc.rules, Normalize(found.doc.steps))
		if err != nil {
			return err
		}
		previous, err := in.q.CreateWorkflow(ctx, sqlcgen.CreateWorkflowParams{Name: name, Document: raw})
		if err != nil {
			return fmt.Errorf("keep the previous version of %s: %w", b.Name, err)
		}
		// It has the current shape, so keep leaves it alone.
		in.rows = append(in.rows, &workflowRow{Workflow: previous, doc: stored{shape: CurrentShape}})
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
		names = append(names, r.Name)
	}
	return names
}

// keep stores the workflows of people that were converted or that have the name
// of a built-in workflow.
func (in *install) keep(ctx context.Context, releases []Builtin) error {
	for _, r := range in.rows {
		if r.Builtin != nil {
			continue
		}
		name := r.Name
		if slices.ContainsFunc(releases, func(b Builtin) bool { return b.Name == name }) {
			name = unusedName(name, "own", in.names())
		}
		if name == r.Name && r.doc.shape >= CurrentShape {
			continue
		}
		raw := r.Document
		if r.doc.shape < CurrentShape {
			var err error
			if raw, err = Marshal(r.doc.rules, Normalize(r.doc.steps)); err != nil {
				return err
			}
		}
		if _, err := in.q.UpdateWorkflow(ctx, sqlcgen.UpdateWorkflowParams{ID: r.ID, Name: name, Document: raw}); err != nil {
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
	row := in.builtin(b.Key)
	if row == nil {
		raw, err := marshal(b.Rules, b.Steps, agentTimeouts(b.Steps))
		if err != nil {
			return err
		}
		if _, err := in.q.CreateWorkflow(ctx, sqlcgen.CreateWorkflowParams{Name: b.Name, Document: raw, Builtin: &b.Key}); err != nil {
			return fmt.Errorf("create workflow %s: %w", b.Name, err)
		}
		in.logger.InfoContext(ctx, "created a built-in workflow", "workflow", b.Name)
		return nil
	}
	steps, gone := withRunSettingsOf(b.Steps, row.doc.steps, row.doc.releaseTimeouts)
	for _, key := range gone {
		in.logger.WarnContext(ctx, "the release has no step of this key any more, what was set to run it is dropped", "workflow", b.Name, "step", key)
	}
	want, err := marshal(b.Rules, steps, agentTimeouts(b.Steps))
	if err != nil {
		return err
	}
	have, err := marshal(row.doc.rules, Normalize(row.doc.steps), row.doc.releaseTimeouts)
	if err != nil {
		return err
	}
	if row.doc.shape == CurrentShape && row.Name == b.Name && bytes.Equal(want, have) {
		return nil
	}
	if _, err := in.q.UpdateWorkflow(ctx, sqlcgen.UpdateWorkflowParams{ID: row.ID, Name: b.Name, Document: want}); err != nil {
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

// withRunSettingsOf returns the steps of a release with the run settings a
// person chose on the stored steps, by key: run, fallbacks and a time limit
// that differs from the one the stored row got from its release. A release up
// to 0.8 gave every agent step the default of the contract. It also returns the
// keys of the stored steps with a setting that the release has no agent step for.
func withRunSettingsOf(release, have []gen.Step, shipped map[string]int) ([]gen.Step, []string) {
	out := slices.Clone(release)
	var gone []string
	for _, s := range have {
		if s.Agent == nil {
			continue
		}
		base, ok := shipped[s.Key]
		if !ok {
			base = defaultAgentTimeout
		}
		ownLimit := s.Agent.TimeoutSeconds != nil && *s.Agent.TimeoutSeconds != base
		if s.Agent.Run == nil && s.Agent.Fallbacks == nil && !ownLimit {
			continue
		}
		i := slices.IndexFunc(out, func(o gen.Step) bool { return o.Key == s.Key && o.Agent != nil })
		if i < 0 {
			gone = append(gone, s.Key)
			continue
		}
		a := *out[i].Agent
		a.Run, a.Fallbacks = s.Agent.Run, s.Agent.Fallbacks
		if ownLimit {
			a.TimeoutSeconds = s.Agent.TimeoutSeconds
		}
		out[i].Agent = &a
	}
	return out, gone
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
