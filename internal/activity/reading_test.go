// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const tick = time.Second

func ptr(v float64) *float64 { return &v }

func keys(findings []gen.ActivityFinding) []gen.ActivityFindingKey {
	out := []gen.ActivityFindingKey{}
	for _, f := range findings {
		out = append(out, f.Key)
	}
	return out
}

// quiet is a range with enough history in which nothing stands out: the held
// time is split so that no share reaches a threshold.
func quiet() Numbers {
	return Numbers{
		Recorded: MinHistory, Use: ptr(LittleWorkUse + 0.1),
		Held: map[gen.TaskActivityKind]time.Duration{}, Reasons: map[string]time.Duration{},
		Hosts: []Host{{Name: "one", CPU: ptr(HostBusyCPU - 1), Memory: ptr(HostBusyMemory - 1)}},
	}
}

// held gives one kind the share of 100 held hours, and the rest to a kind that
// has no rule.
func held(kind gen.TaskActivityKind, share float64) Numbers {
	n := quiet()
	part := time.Duration(share * float64(100*time.Hour))
	n.Held[kind] = part
	n.Held[gen.TaskActivityKindOther] += 100*time.Hour - part
	return n
}

func reason(name string, share float64) Numbers {
	n := quiet()
	n.Held[gen.TaskActivityKindOther] = 100 * time.Hour
	n.Reasons[name] = time.Duration(share * float64(100*time.Hour))
	return n
}

// short is a range in which every slot rule holds.
func short() Numbers {
	n := quiet()
	n.Full = MoreSlotsFullShare
	n.Runner = Waits{Count: MoreSlotsMinWaits, Median: MoreSlotsMinWait}
	n.Held[gen.TaskActivityKindRunner] = 2 * MinHeld
	n.Reasons["no_slot"] = 2 * MinHeld
	return n
}

func TestReadThresholds(t *testing.T) {
	t.Parallel()
	const nothing = gen.ActivityFindingKeyNothingStandsOut
	one := func(k gen.ActivityFindingKey) []gen.ActivityFindingKey { return []gen.ActivityFindingKey{k} }
	change := func(f func(*Numbers)) Numbers { n := short(); f(&n); return n }
	const step = 0.001
	cases := map[string]struct {
		in   Numbers
		want []gen.ActivityFindingKey
	}{
		"too little history": {Numbers{Recorded: MinHistory - tick}, one(gen.ActivityFindingKeyTooLittleHistory)},
		"enough history":     {quiet(), one(nothing)},

		"more slots":           {short(), one(gen.ActivityFindingKeyMoreSlots)},
		"full a little less":   {change(func(n *Numbers) { n.Full -= step }), one(nothing)},
		"wait a little less":   {change(func(n *Numbers) { n.Runner.Median -= tick }), one(nothing)},
		"one wait too few":     {change(func(n *Numbers) { n.Runner.Count-- }), one(nothing)},
		"no_slot not largest":  {change(func(n *Numbers) { n.Reasons["runner_refused"] = 3 * MinHeld }), one(gen.ActivityFindingKeyRunnerMissing)},
		"busy cpu":             {change(func(n *Numbers) { n.Hosts[0].CPU = ptr(HostBusyCPU) }), one(gen.ActivityFindingKeySlotsFullHostBusy)},
		"busy memory":          {change(func(n *Numbers) { n.Hosts[0].Memory = ptr(HostBusyMemory) }), one(gen.ActivityFindingKeySlotsFullHostBusy)},
		"host without samples": {change(func(n *Numbers) { n.Hosts[0].CPU, n.Hosts[0].Memory = nil, nil }), one(gen.ActivityFindingKeySlotsFullHostUnknown)},

		"runner missing":       {reason("no_runner", RunnerMissingShare), one(gen.ActivityFindingKeyRunnerMissing)},
		"runner missing below": {reason("no_runner", RunnerMissingShare-step), one(nothing)},
		"limit":                {held(gen.TaskActivityKindLimit, LimitShare), one(gen.ActivityFindingKeyLimit)},
		"limit below":          {held(gen.TaskActivityKindLimit, LimitShare-step), one(nothing)},
		"owner":                {held(gen.TaskActivityKindPerson, PersonShare), one(gen.ActivityFindingKeyPerson)},
		"owner below":          {held(gen.TaskActivityKindPerson, PersonShare-step), one(nothing)},
		"operator":             {held(gen.TaskActivityKindOrchestrator, OrchestratorShare), one(gen.ActivityFindingKeyOrchestrator)},
		"operator below":       {held(gen.TaskActivityKindOrchestrator, OrchestratorShare-step), one(nothing)},
		"dependency":           {held(gen.TaskActivityKindDependency, DependencyShare), one(gen.ActivityFindingKeyDependency)},
		"dependency below":     {held(gen.TaskActivityKindDependency, DependencyShare-step), one(nothing)},
		"paused":               {reason("scheduler_paused", PausedShare), one(gen.ActivityFindingKeyPaused)},
		"paused below":         {reason("scheduler_paused", PausedShare-step), one(nothing)},
		"not recorded": {
			func() Numbers {
				n := reason("", 0)
				n.Unrecorded = time.Duration(NotRecordedShare * float64(100*time.Hour))
				return n
			}(),
			one(gen.ActivityFindingKeyNotRecorded),
		},
		"not recorded below": {func() Numbers {
			n := reason("", 0)
			n.Unrecorded = time.Duration((NotRecordedShare - step) * float64(100*time.Hour))
			return n
		}(), one(nothing)},
		"too little held time": {func() Numbers {
			n := quiet()
			n.Held[gen.TaskActivityKindPerson] = MinHeld - tick
			return n
		}(), one(nothing)},

		"little work": {func() Numbers {
			n := quiet()
			n.Use, n.Runner = ptr(LittleWorkUse), Waits{Count: 1, Median: LittleWorkWait - tick}
			return n
		}(), one(gen.ActivityFindingKeyLittleWork)},
		"little work, wait too long": {func() Numbers {
			n := quiet()
			n.Use, n.Runner = ptr(LittleWorkUse), Waits{Count: 1, Median: LittleWorkWait}
			return n
		}(), one(nothing)},
		"little work, use too high": {func() Numbers {
			n := quiet()
			n.Use, n.Runner = ptr(LittleWorkUse+step), Waits{Count: 1}
			return n
		}(), one(nothing)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(c.want, keys(Read(c.in))); diff != "" {
				t.Errorf("findings (-want +got):\n%s", diff)
			}
		})
	}
}

func TestReadOrdersByHeldTime(t *testing.T) {
	t.Parallel()
	n := quiet()
	n.Unrecorded = 80 * time.Hour
	n.Held[gen.TaskActivityKindOther] = 0
	n.Held[gen.TaskActivityKindDependency] = 30 * time.Hour
	n.Held[gen.TaskActivityKindPerson] = 50 * time.Hour
	n.Reasons["scheduler_paused"] = 10 * time.Hour
	want := []gen.ActivityFindingKey{
		gen.ActivityFindingKeyPerson, gen.ActivityFindingKeyDependency, gen.ActivityFindingKeyPaused, gen.ActivityFindingKeyNotRecorded,
	}
	if diff := cmp.Diff(want, keys(Read(n))); diff != "" {
		t.Errorf("order (-want +got):\n%s", diff)
	}
}
