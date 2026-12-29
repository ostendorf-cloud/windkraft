// SPDX-License-Identifier: Elastic-2.0

package usagestore

import (
	"cmp"
	"slices"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
	"github.com/ostendorf-cloud/windkraft/internal/runner/wire"
)

type (
	comparison struct{ cause, provider, workflow, step, name string }
	sample     struct {
		sum, n     int64
		incomplete bool
	}
)
type comparisons map[comparison][2]sample

const week = 7 * 24 * time.Hour

func (m comparisons) record(end, at time.Time, key comparison, value int64, known bool) {
	if at.Before(end.Add(-2*week)) || !at.Before(end) || key.provider == "" {
		return
	}
	i := 1
	if at.Before(end.Add(-week)) {
		i = 0
	}
	pair := m[key]
	pair[i].incomplete = pair[i].incomplete || !known
	pair[i].sum += value
	pair[i].n++
	m[key] = pair
}

func (m comparisons) run(end time.Time, a sqlcgen.SummaryRunsRow, v wire.Reading) {
	add := func(cause, name string, value int64, known bool) {
		m.record(end, *a.EndedAt, comparison{cause, a.Provider, a.WorkflowKey, a.Step, name}, value, known)
	}
	var tokens int64
	complete := true
	for _, n := range []*int64{a.UsageInputTokens, a.UsageOutputTokens, a.UsageCacheReadTokens, a.UsageCacheCreationTokens} {
		if n == nil {
			complete = false
		} else {
			tokens += *n
		}
	}
	add("step", "", tokens, complete)
	var brief int64
	if a.BriefBytes != nil {
		brief = *a.BriefBytes
	}
	add("brief", "", brief, a.BriefBytes != nil)
	var bytes int64
	known := v.Commands != nil
	for _, c := range v.Commands {
		bytes += c.Bytes
		known = known && !c.Partial
	}
	add("commands", "", bytes, known)
	if v.Missing != nil {
		for _, name := range v.Expected {
			var missing int64
			if slices.Contains(v.Missing, name) {
				missing = 1
			}
			add("missing", name, missing, true)
		}
	}
}

func (m comparisons) notices(end time.Time) []gen.UsageNotice {
	out := []gen.UsageNotice{}
	for key, pair := range m {
		before, now := pair[0], pair[1]
		if now.n < 10 || now.incomplete {
			continue
		}
		n := gen.UsageNotice{
			Cause: key.cause, Step: key.step, Provider: key.provider, Workflow: key.workflow, Name: key.name,
			From: end.Add(-week), To: end, PreviousFrom: end.Add(-2 * week),
			Samples: now.n, Affected: now.n, PreviousSamples: before.n, Current: float64(now.sum) / float64(now.n),
		}
		if before.n >= 10 && !before.incomplete {
			avg := float64(before.sum) / float64(before.n)
			n.Previous = &avg
		}
		if key.cause == "missing" {
			if now.sum < 5 || n.Current < 0.25 {
				continue
			}
			n.Affected = now.sum
		} else {
			floor, ratio := 10000.0, 1.5
			if key.cause == "step" {
				ratio = 2
			}
			if key.cause == "brief" || key.cause == "commands" {
				floor = 16384
			}
			if n.Previous == nil || *n.Previous <= 0 || n.Current < ratio*(*n.Previous) || n.Current-*n.Previous < floor {
				continue
			}
		}
		out = append(out, n)
	}
	change := func(n gen.UsageNotice) float64 {
		if n.Previous == nil || *n.Previous == 0 {
			return 0
		}
		return n.Current / *n.Previous - 1
	}
	slices.SortFunc(out, func(a, b gen.UsageNotice) int {
		return cmp.Or(
			cmp.Compare(b.Affected, a.Affected), cmp.Compare(change(b), change(a)),
			cmp.Compare(a.Cause, b.Cause), cmp.Compare(a.Provider, b.Provider),
			cmp.Compare(a.Workflow, b.Workflow), cmp.Compare(a.Step, b.Step), cmp.Compare(a.Name, b.Name),
		)
	})
	return out[:min(len(out), 5)]
}
