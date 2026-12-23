// SPDX-License-Identifier: Elastic-2.0

package activity

import (
	"cmp"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// The thresholds of the reading. They are first guesses: change them here after
// some days of real data, without touching a rule.
const (
	// MinHistory is how much of the range must be recorded before anything is said.
	MinHistory = 6 * time.Hour
	// MoreSlotsFullShare is the share of the recorded time with every slot taken from which slots are short.
	MoreSlotsFullShare = 0.5
	// MoreSlotsMinWait is the median wait for a runner from which slots are short.
	MoreSlotsMinWait = 5 * time.Minute
	// MoreSlotsMinWaits is how many waits the median of MoreSlotsMinWait needs.
	MoreSlotsMinWaits = 5
	// HostBusyCPU is the average CPU in percent from which a host is busy while the slots are full.
	HostBusyCPU = 80.0
	// HostBusyMemory is the average memory in percent from which a host is busy while the slots are full.
	HostBusyMemory = 90.0
	// MinHeld is the held time from which its shares say something.
	MinHeld = time.Hour
	// RunnerMissingShare is the share of the held time without a usable runner that is worth saying.
	RunnerMissingShare = 0.1
	// LimitShare is the share of the held time at a limit that is worth saying.
	LimitShare = 0.2
	// PersonShare is the share of the held time with a person that is worth saying.
	PersonShare = 0.4
	// OrchestratorShare is the share of the held time with the orchestrator that is worth saying.
	OrchestratorShare = 0.4
	// DependencyShare is the share of the held time on dependencies that is worth saying.
	DependencyShare = 0.3
	// PausedShare is the share of the held time under a paused scheduler that is worth saying.
	PausedShare = 0.1
	// LittleWorkUse is the average use of the slots up to which there was room for more work.
	LittleWorkUse = 0.25
	// LittleWorkWait is the median wait for a runner below which there was room for more work.
	LittleWorkWait = time.Minute
	// NotRecordedShare is the share of the held time without a recorded reason from which a cause can be missed.
	NotRecordedShare = 0.2
)

// Host is a runner that could take runs while every slot was taken. CPU and
// Memory are its averages of that time, nil without samples.
type Host struct {
	ID          uuid.UUID
	Name        string
	CPU, Memory *float64
}

// Waits are the ended waits of a kind.
type Waits struct {
	Count                int64
	Median, SlowestTenth time.Duration
}

// Quota is the least that was left of an account.
type Quota struct {
	Account, Window string
	Left            int
}

// Numbers is what the reading says something about.
type Numbers struct {
	// Recorded is how much of the range is recorded.
	Recorded time.Duration
	// Full is the share of Recorded in which the live runs were at least the enabled slots.
	Full float64
	// Use is the average use of the slots, nil while no slot was enabled.
	Use                          *float64
	Runner, Person, Orchestrator Waits
	// Held is the task time by kind: runner, limit, dependency, person, orchestrator and other.
	Held map[gen.TaskActivityKind]time.Duration
	// Reasons is the task time by waiting reason.
	Reasons map[string]time.Duration
	// Unrecorded is the held time of waits without a recorded reason.
	Unrecorded time.Duration
	Hosts      []Host
	Quota      *Quota
}

// Read says what the numbers show. The finding with the most held time comes
// first and not_recorded last.
func Read(n Numbers) []gen.ActivityFinding {
	if n.Recorded < MinHistory {
		return []gen.ActivityFinding{{Key: gen.ActivityFindingKeyTooLittleHistory, RecordedSeconds: seconds(n.Recorded)}}
	}
	var held time.Duration
	for _, d := range n.Held {
		held += d
	}
	share := func(d time.Duration) float64 {
		if held < MinHeld {
			return 0
		}
		return float64(d) / float64(held)
	}
	// about is a finding about a part of the held time.
	about := func(key gen.ActivityFindingKey, d time.Duration) gen.ActivityFinding {
		s := float64(0)
		if held > 0 {
			s = float64(d) / float64(held)
		}
		return gen.ActivityFinding{Key: key, HeldSeconds: seconds(d), Share: &s}
	}
	out := slotFindings(n, about)

	missing := n.Reasons["no_runner"] + n.Reasons["runner_not_ready"] + n.Reasons["runner_refused"]
	if share(missing) >= RunnerMissingShare {
		f := about(gen.ActivityFindingKeyRunnerMissing, missing)
		largest := "no_runner"
		for _, r := range []string{"runner_not_ready", "runner_refused"} {
			if n.Reasons[r] > n.Reasons[largest] {
				largest = r
			}
		}
		f.Reason = &largest
		out = append(out, f)
	}
	if d := n.Held[gen.TaskActivityKindLimit]; share(d) >= LimitShare {
		f := about(gen.ActivityFindingKeyLimit, d)
		if q := n.Quota; q != nil {
			f.Account, f.Window, f.LeftPercent = &q.Account, &q.Window, &q.Left
		}
		out = append(out, f)
	}
	person := func(key gen.ActivityFindingKey, kind gen.TaskActivityKind, threshold float64, w Waits) {
		d := n.Held[kind]
		if share(d) < threshold {
			return
		}
		f := about(key, d)
		f.Waits = &w.Count
		if w.Count > 0 {
			f.MedianSeconds, f.SlowestTenthSeconds = seconds(w.Median), seconds(w.SlowestTenth)
		}
		out = append(out, f)
	}
	person(gen.ActivityFindingKeyPerson, gen.TaskActivityKindPerson, PersonShare, n.Person)
	person(gen.ActivityFindingKeyOrchestrator, gen.TaskActivityKindOrchestrator, OrchestratorShare, n.Orchestrator)
	if d := n.Held[gen.TaskActivityKindDependency]; share(d) >= DependencyShare {
		out = append(out, about(gen.ActivityFindingKeyDependency, d))
	}
	if d := n.Reasons["scheduler_paused"]; share(d) >= PausedShare {
		out = append(out, about(gen.ActivityFindingKeyPaused, d))
	}
	use := func(key gen.ActivityFindingKey) gen.ActivityFinding {
		f := gen.ActivityFinding{Key: key, UseShare: n.Use, Waits: &n.Runner.Count}
		if n.Runner.Count > 0 {
			f.MedianSeconds = seconds(n.Runner.Median)
		}
		return f
	}
	if n.Use != nil && *n.Use <= LittleWorkUse && n.Runner.Count > 0 && n.Runner.Median < LittleWorkWait {
		out = append(out, use(gen.ActivityFindingKeyLittleWork))
	}
	slices.SortStableFunc(out, func(a, b gen.ActivityFinding) int { return cmp.Compare(value(b.HeldSeconds), value(a.HeldSeconds)) })
	if share(n.Unrecorded) >= NotRecordedShare {
		out = append(out, about(gen.ActivityFindingKeyNotRecorded, n.Unrecorded))
	}
	if len(out) == 0 {
		out = append(out, use(gen.ActivityFindingKeyNothingStandsOut))
	}
	return out
}

// slotFindings says whether slots are short, and whether the hosts have room.
func slotFindings(n Numbers, about func(gen.ActivityFindingKey, time.Duration) gen.ActivityFinding) []gen.ActivityFinding {
	if n.Full < MoreSlotsFullShare || n.Runner.Count < MoreSlotsMinWaits || n.Runner.Median < MoreSlotsMinWait {
		return nil
	}
	noSlot := n.Reasons["no_slot"]
	if noSlot <= 0 || noSlot < n.Reasons["no_runner"] || noSlot < n.Reasons["runner_not_ready"] || noSlot < n.Reasons["runner_refused"] {
		return nil
	}
	finding := func(key gen.ActivityFindingKey) gen.ActivityFinding {
		f := about(key, n.Held[gen.TaskActivityKindRunner])
		f.FullShare, f.Waits, f.MedianSeconds = &n.Full, &n.Runner.Count, seconds(n.Runner.Median)
		return f
	}
	var busy []gen.ActivityFinding
	unknown := false
	for _, h := range n.Hosts {
		if (h.CPU != nil && *h.CPU >= HostBusyCPU) || (h.Memory != nil && *h.Memory >= HostBusyMemory) {
			f := finding(gen.ActivityFindingKeySlotsFullHostBusy)
			f.RunnerId, f.RunnerName, f.CpuPercent, f.MemoryPercent = &h.ID, &h.Name, h.CPU, h.Memory
			busy = append(busy, f)
		} else if h.CPU == nil || h.Memory == nil {
			unknown = true
		}
	}
	switch {
	case len(busy) > 0:
		return busy
	case unknown || len(n.Hosts) == 0:
		return []gen.ActivityFinding{finding(gen.ActivityFindingKeySlotsFullHostUnknown)}
	}
	return []gen.ActivityFinding{finding(gen.ActivityFindingKeyMoreSlots)}
}

func seconds(d time.Duration) *float64 {
	v := d.Seconds()
	return &v
}

func value(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}
