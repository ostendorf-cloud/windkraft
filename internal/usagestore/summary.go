// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/problem"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

var providerKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,59}/[a-z0-9_-]+$`)

// GetUsageSummary returns the attributed costs and reading of runs.
func (h *Handlers) GetUsageSummary(ctx context.Context, req gen.GetUsageSummaryRequestObject) (gen.GetUsageSummaryResponseObject, error) {
	p := req.Params
	if _, err := filterOf(p.Project, p.Account); err != nil {
		return nil, err
	}
	if p.Provider != nil && (!providerKey.MatchString(*p.Provider) || len(*p.Provider) > 128) {
		return nil, problem.Invalid(problem.Field("provider", gen.InvalidFormat))
	}
	if p.Step != nil && (len(*p.Step) == 0 || len(*p.Step) > 200) {
		return nil, problem.Invalid(problem.Field("step", gen.InvalidFormat))
	}
	if !p.To.After(p.From) || p.To.Sub(p.From) > 366*24*time.Hour {
		return nil, problem.Invalid(problem.Field("from", gen.OutOfRange))
	}
	out, err := h.store.Summary(ctx, p, h.now())
	if err != nil {
		return nil, err
	}
	return gen.GetUsageSummary200JSONResponse(out), nil
}

type readings struct {
	groups map[string]gen.ReadingGroup
	names  map[gen.InventoryCount]int64
}

func (r readings) group(key string, c wire.CommandStats) {
	g := r.groups[key]
	g.Group = key
	g.Runs++
	g.Commands += c.Count
	g.Measured += c.Measured
	g.Bytes += c.Bytes
	g.Largest = max(g.Largest, c.Largest)
	if c.Partial {
		g.Partial++
	}
	r.groups[key] = g
}

func (r readings) inventory(kind, status string, names []string, partial bool) {
	if names == nil {
		return
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !seen[name] && wire.ValidIdentifiers([]string{name}) {
			seen[name] = true
			r.names[gen.InventoryCount{Kind: kind, Status: status, Name: name}]++
		}
	}
	if !partial {
		r.names[gen.InventoryCount{Kind: kind, Status: status}]++
	}
}

func (r readings) add(a sqlcgen.SummaryRunsRow, v wire.Reading) {
	if a.BriefBytes != nil {
		r.group("brief_total", wire.CommandStats{Measured: 1, Bytes: *a.BriefBytes, Largest: *a.BriefBytes})
	}
	for key, n := range v.Sections {
		r.group("section_"+key, wire.CommandStats{Measured: 1, Bytes: n, Largest: n})
	}
	if v.Commands != nil {
		var all wire.CommandStats
		for key, c := range v.Commands {
			r.group(key, c)
			all.Count += c.Count
			all.Measured += c.Measured
			all.Bytes += c.Bytes
			all.Largest = max(all.Largest, c.Largest)
			all.Partial = all.Partial || c.Partial
		}
		r.group("commands_total", all)
	}
	r.inventory("plugin", "expected", v.Expected, false)
	r.inventory("plugin", "available", v.Available, false)
	r.inventory("plugin", "missing", v.Missing, false)
	var plugins []wire.RunPlugin
	if json.Unmarshal(a.Plugins, &plugins) == nil && plugins != nil {
		names := []string{}
		for _, p := range plugins {
			names = append(names, p.ID)
		}
		r.inventory("plugin", "loaded", names, false)
	}
	for _, set := range []struct {
		status  string
		names   []string
		partial bool
	}{
		{"available", v.AvailableSkills, v.AvailablePartial}, {"expected", v.ExpectedSkills, v.ExpectedPartial}, {"missing", v.MissingSkills, false}, {"offered", v.Offered, v.OfferedPartial}, {"read", v.Read, v.OfferedPartial},
	} {
		r.inventory("skill", set.status, set.names, set.partial)
	}
	r.inventory("skill", "activated", a.Skills, false)
	for status, names := range map[string][]string{"read": v.Read, "activated": a.Skills} {
		if names == nil || len(v.Owners) == 0 {
			continue
		}
		used := []string{}
		for _, name := range names {
			prefix, skill, qualified := strings.Cut(name, ":")
			if !qualified {
				skill = name
			}
			owner := v.Owners[skill]
			plugin, _, _ := strings.Cut(owner, "@")
			if owner != "" && (!qualified || prefix == plugin || prefix == owner) {
				used = append(used, owner)
			}
		}
		r.inventory("plugin", status, used, false)
	}
}

// Summary selects outcomes by their cutoff and reading by the end of the run.
// The notice clock is independent of the displayed range.
func (s *Store) Summary(ctx context.Context, p gen.GetUsageSummaryParams, anchor time.Time) (gen.UsageSummary, error) {
	out := gen.UsageSummary{
		From: p.From.UTC(), To: p.To.UTC(), PreviousFrom: p.From.UTC().Add(p.From.Sub(p.To)),
		Largest: []gen.LargeOutput{}, Inventory: []gen.InventoryCount{}, Reading: []gen.ReadingGroup{},
	}
	end := anchor.UTC().Truncate(24 * time.Hour)
	weeks := comparisons{}
	q := sqlcgen.UsageOutcomesParams{
		ProjectID: p.Project, Workflow: p.Workflow, Step: p.Step, Provider: p.Provider, Account: p.Account,
		RangeStart: out.PreviousFrom, RangeEnd: out.To, WeekStart: end.Add(-2 * week), WeekEnd: end,
	}
	outcomes, err := s.q.UsageOutcomes(ctx, q)
	if err != nil {
		return out, fmt.Errorf("read usage outcomes: %w", err)
	}
	providers := map[*gen.OutcomeCost]string{}
	for _, a := range outcomes {
		if a.Kind != "unknown" {
			weeks.record(end, a.Cutoff, comparison{a.Kind, a.ProviderKey, a.WorkflowKey, a.StepKey, ""}, a.Fresh+a.GeneratedTokens+a.Cached+a.Written, a.Measured)
		}
		if a.Cutoff.Before(out.PreviousFrom) || !a.Cutoff.Before(out.To) {
			continue
		}
		cost := &out.Merges
		if a.Kind == "unknown" {
			if !a.Cutoff.Before(out.From) {
				out.Unidentified++
			}
			continue
		}
		if a.Kind == "task" {
			cost = &out.Tasks
		}
		c := &cost.Current
		if a.Cutoff.Before(out.From) {
			c = &cost.Previous
		}
		c.Eligible++
		if a.Measured {
			if prior, seen := providers[c]; seen && prior != a.ProviderKey {
				*c = gen.OutcomeCost{Eligible: c.Eligible}
				providers[c] = ""
				continue
			}
			providers[c] = a.ProviderKey
			c.Measured++
			c.Input += a.Fresh
			c.Output += a.GeneratedTokens
			c.CacheRead += a.Cached
			c.CacheWrite += a.Written
		}
	}
	for _, u := range []*gen.OutcomeUsage{&out.Tasks, &out.Merges} {
		for _, c := range []*gen.OutcomeCost{&u.Current, &u.Previous} {
			if c.Measured > 0 {
				mean := float64(c.Input+c.Output+c.CacheRead+c.CacheWrite) / float64(c.Measured)
				c.Average = &mean
			}
		}
		if providers[&u.Current] == providers[&u.Previous] && u.Previous.Average != nil && *u.Previous.Average > 0 && u.Current.Average != nil {
			change := 100 * (*u.Current.Average / *u.Previous.Average - 1)
			u.ChangePercent = &change
		}
	}
	q.RangeStart = out.From
	runs, err := s.q.SummaryRuns(ctx, sqlcgen.SummaryRunsParams(q))
	if err != nil {
		return out, fmt.Errorf("read ended runs: %w", err)
	}
	r := readings{map[string]gen.ReadingGroup{}, map[gen.InventoryCount]int64{}}
	for _, a := range runs {
		var v wire.Reading
		if len(a.ReadingStats) > 0 && (json.Unmarshal(a.ReadingStats, &v) != nil || !v.Valid(a.BriefBytes)) {
			v = wire.Reading{}
		}
		weeks.run(end, a, v)
		if a.EndedAt.Before(out.From) || !a.EndedAt.Before(out.To) {
			continue
		}
		out.Runs++
		r.add(a, v)
	}
	out.Notices = weeks.notices(end)
	for _, key := range slices.Sorted(maps.Keys(r.groups)) {
		out.Reading = append(out.Reading, r.groups[key])
	}
	for k, n := range r.names {
		k.Runs = n
		out.Inventory = append(out.Inventory, k)
	}
	slices.SortFunc(out.Inventory, func(a, b gen.InventoryCount) int {
		return cmp.Or(cmp.Compare(b.Runs, a.Runs), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Status, b.Status), cmp.Compare(a.Name, b.Name))
	})
	largest, err := s.q.LargestOutputs(ctx, sqlcgen.LargestOutputsParams{
		RangeStart: out.From, RangeEnd: out.To, ProjectID: p.Project, Workflow: p.Workflow,
		Account: p.Account, Step: p.Step, Provider: p.Provider,
	})
	if err != nil {
		return out, fmt.Errorf("read largest outputs: %w", err)
	}
	for _, row := range largest {
		out.Largest = append(out.Largest, gen.LargeOutput{RunId: row.RunID, SessionId: row.SessionID, Bytes: row.Amount, Group: row.GroupName})
	}
	return out, nil
}
