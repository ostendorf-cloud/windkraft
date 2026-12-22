// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"cmp"
	"slices"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// interval is the time one run was live, cut to the range of the report.
type interval struct {
	key, label string
	from, to   time.Time
}

// grid is the buckets of a report: they start at from, have the size and end
// at end, which is the end of the range or now.
type grid struct {
	from, end time.Time
	size      time.Duration
}

// bucket is what one bucket holds of a set of runs.
type bucket struct {
	live time.Duration
	peak int
}

// sweep walks the starts and ends of the intervals in the order of time and
// adds, for every stretch with a constant number of live runs, their time to the
// buckets it touches and that number to the peak of each.
func sweep(intervals []interval, g grid) map[int]*bucket {
	type event struct {
		at    time.Time
		delta int
	}
	events := make([]event, 0, 2*len(intervals))
	for _, i := range intervals {
		events = append(events, event{i.from, 1}, event{i.to, -1})
	}
	// At the same moment a run ends before the next one starts.
	slices.SortFunc(events, func(a, b event) int { return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.delta, b.delta)) })
	out := map[int]*bucket{}
	live := 0
	for i, e := range events {
		live += e.delta
		if live == 0 || i+1 >= len(events) {
			continue
		}
		start, stop := e.at, events[i+1].at
		for n := int(start.Sub(g.from) / g.size); start.Before(stop); n++ {
			next := g.from.Add(time.Duration(n+1) * g.size)
			if next.After(stop) {
				next = stop
			}
			b := out[n]
			if b == nil {
				b = &bucket{}
				out[n] = b
			}
			b.live += time.Duration(live) * next.Sub(start)
			b.peak = max(b.peak, live)
			start = next
		}
	}
	return out
}

// loadOf turns a bucket into the contract. The average divides by the length of
// the bucket, and by the time that has passed for a bucket that is not over.
func (g grid) loadOf(n int, b *bucket) gen.RunLoad {
	start := g.from.Add(time.Duration(n) * g.size)
	length := min(g.size, g.end.Sub(start))
	return gen.RunLoad{Start: start, RunSeconds: b.live.Seconds(), Average: b.live.Seconds() / length.Seconds(), Peak: b.peak}
}

// load reports the buckets over all runs and by key, in the order of time and
// then of the label.
func load(intervals []interval, g grid) ([]gen.RunLoad, []gen.RunActivityPoint) {
	buckets := []gen.RunLoad{}
	all := sweep(intervals, g)
	for n, b := range all {
		buckets = append(buckets, g.loadOf(n, b))
	}
	slices.SortFunc(buckets, func(a, b gen.RunLoad) int { return a.Start.Compare(b.Start) })

	byKey := map[string][]interval{}
	labels := map[string]string{}
	for _, i := range intervals {
		byKey[i.key] = append(byKey[i.key], i)
		labels[i.key] = i.label
	}
	points := []gen.RunActivityPoint{}
	for key, own := range byKey {
		for n, b := range sweep(own, g) {
			l := g.loadOf(n, b)
			points = append(points, gen.RunActivityPoint{
				Start: l.Start, RunSeconds: l.RunSeconds, Average: l.Average, Peak: l.Peak, Key: key, Label: labels[key],
			})
		}
	}
	slices.SortFunc(points, func(a, b gen.RunActivityPoint) int {
		return cmp.Or(a.Start.Compare(b.Start), cmp.Compare(a.Label, b.Label), cmp.Compare(a.Key, b.Key))
	})
	return buckets, points
}
