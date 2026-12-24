// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// runRange is one range of the run reports.
type runRange struct {
	name, bucket string
	length, size time.Duration
}

// runRanges are the ranges of the run reports, with the bucket each one is read
// with. The web app uses the same, so both show the same numbers.
var runRanges = []runRange{
	{"24h", "15m", 24 * time.Hour, 15 * time.Minute},
	{"7d", "1h", 7 * 24 * time.Hour, time.Hour},
	{"30d", "6h", 30 * 24 * time.Hour, 6 * time.Hour},
	{"90d", "1d", 90 * 24 * time.Hour, 24 * time.Hour},
}

// DefaultRunRange is the range of a run report when the caller names none.
const DefaultRunRange = "24h"

// RunReport is what a person asks of a run report. Empty fields do not narrow.
type RunReport struct {
	// Range is 24h, 7d, 30d or 90d, empty for DefaultRunRange.
	Range string
	// Project is the name or the ID of a project, Runner of a runner.
	Project, Runner string
	Account         string
}

// ValidRunRange reports whether the reports take the range.
func ValidRunRange(name string) bool {
	return slices.Contains(RunRanges(), name)
}

// RunRanges lists the ranges of the run reports.
func RunRanges() []string {
	out := make([]string, len(runRanges))
	for i, r := range runRanges {
		out[i] = r.name
	}
	return out
}

// query turns a report into the query of the API. The range ends with the
// bucket that runs now.
func (c *Client) runQuery(ctx context.Context, r RunReport, now time.Time) (url.Values, error) {
	name := r.Range
	if name == "" {
		name = DefaultRunRange
	}
	i := slices.IndexFunc(runRanges, func(x runRange) bool { return x.name == name })
	if i < 0 {
		return nil, fmt.Errorf("the range %q is not one of %s", name, strings.Join(RunRanges(), ", "))
	}
	span := runRanges[i]
	to := now.UTC().Truncate(span.size).Add(span.size)
	q := url.Values{
		"from": {to.Add(-span.length).Format(time.RFC3339)}, "to": {to.Format(time.RFC3339)}, "bucket": {span.bucket},
	}
	if strings.TrimSpace(r.Project) != "" {
		p, err := c.FindAnyProject(ctx, r.Project)
		if err != nil {
			return nil, err
		}
		q.Set("project", p.Id.String())
	}
	if strings.TrimSpace(r.Runner) != "" {
		id, err := c.FindRunner(ctx, r.Runner)
		if err != nil {
			return nil, err
		}
		q.Set("runner", id.String())
	}
	if r.Account != "" {
		q.Set("account", r.Account)
	}
	return q, nil
}

// RunActivity reports how many runs were live over time, split by runner,
// account or step. An empty group is runner.
func (c *Client) RunActivity(ctx context.Context, r RunReport, by string, now time.Time) (gen.RunActivity, error) {
	var out gen.RunActivity
	q, err := c.runQuery(ctx, r, now)
	if err != nil {
		return out, err
	}
	if by != "" {
		q.Set("group_by", by)
	}
	err = c.do(ctx, http.MethodGet, "/runs/activity", q, nil, &out)
	return out, err
}

// RunEndings reports how runs ended over time.
func (c *Client) RunEndings(ctx context.Context, r RunReport, now time.Time) (gen.RunEndings, error) {
	var out gen.RunEndings
	q, err := c.runQuery(ctx, r, now)
	if err != nil {
		return out, err
	}
	err = c.do(ctx, http.MethodGet, "/runs/endings", q, nil, &out)
	return out, err
}

// WorkName is the name of a key of the group step: a step has its own name, a
// turn of an earlier chat, the sorting of a message and a run of an opinion round have no
// step.
func WorkName(key, label string) string {
	switch key {
	case "@chat":
		return "Earlier chat"
	case "@sort":
		return "Sorting"
	case "@opinion":
		return "Opinions"
	case "@usage_review":
		return "Usage reviews"
	}
	return label
}

// ActivityToday counts the open tasks and the ones closed today. An empty
// project does not narrow and an empty time zone is UTC.
func (c *Client) ActivityToday(ctx context.Context, project, timeZone string) (gen.ActivityToday, error) {
	var out gen.ActivityToday
	q := url.Values{"time_zone": {zoneName(timeZone)}}
	if strings.TrimSpace(project) != "" {
		p, err := c.FindAnyProject(ctx, project)
		if err != nil {
			return out, err
		}
		q.Set("project", p.Id.String())
	}
	err := c.do(ctx, http.MethodGet, "/activity/today", q, nil, &out)
	return out, err
}

// TaskActivity reports the open tasks by state and the waiting times. The
// report takes the range and the project.
func (c *Client) TaskActivity(ctx context.Context, r RunReport, timeZone string, now time.Time) (gen.TaskActivity, error) {
	var out gen.TaskActivity
	q, err := c.runQuery(ctx, RunReport{Range: r.Range, Project: r.Project}, now)
	if err != nil {
		return out, err
	}
	q.Set("time_zone", zoneName(timeZone))
	err = c.do(ctx, http.MethodGet, "/activity/tasks", q, nil, &out)
	return out, err
}

// ResourceActivity reports the load of the hosts, the slots and the quota. The
// report takes the range, the runner and the account.
func (c *Client) ResourceActivity(ctx context.Context, r RunReport, now time.Time) (gen.ResourceActivity, error) {
	var out gen.ResourceActivity
	q, err := c.runQuery(ctx, RunReport{Range: r.Range, Runner: r.Runner, Account: r.Account}, now)
	if err != nil {
		return out, err
	}
	err = c.do(ctx, http.MethodGet, "/activity/resources", q, nil, &out)
	return out, err
}

// LimitActivity reports what was left of each limit of the accounts over time.
// The report takes the range and the account. An empty window is every limit.
func (c *Client) LimitActivity(ctx context.Context, r RunReport, window string, now time.Time) (gen.LimitActivity, error) {
	var out gen.LimitActivity
	q, err := c.runQuery(ctx, RunReport{Range: r.Range, Account: r.Account}, now)
	if err != nil {
		return out, err
	}
	q.Del("bucket")
	if window != "" {
		q.Set("window", window)
	}
	err = c.do(ctx, http.MethodGet, "/activity/limits", q, nil, &out)
	return out, err
}

// ActivityReading says what holds the work up in the range.
func (c *Client) ActivityReading(ctx context.Context, rangeName string, now time.Time) (gen.ActivityReading, error) {
	var out gen.ActivityReading
	q, err := c.runQuery(ctx, RunReport{Range: rangeName}, now)
	if err != nil {
		return out, err
	}
	q.Del("bucket")
	err = c.do(ctx, http.MethodGet, "/activity/reading", q, nil, &out)
	return out, err
}

// OrchestratorActivity reports the turns of the orchestrator, its decisions and
// the time a person took to answer. The report takes the range.
func (c *Client) OrchestratorActivity(ctx context.Context, rangeName string, now time.Time) (gen.OrchestratorActivity, error) {
	var out gen.OrchestratorActivity
	q, err := c.runQuery(ctx, RunReport{Range: rangeName}, now)
	if err != nil {
		return out, err
	}
	q.Del("bucket")
	err = c.do(ctx, http.MethodGet, "/activity/orchestrator", q, nil, &out)
	return out, err
}

func zoneName(zone string) string {
	if strings.TrimSpace(zone) == "" {
		return "UTC"
	}
	return zone
}

// FindingSentences are the findings of a reading in English. A key this build
// does not know is left out.
func FindingSentences(findings []gen.ActivityFinding) []string {
	out := []string{}
	for _, f := range findings {
		if s := findingSentence(f); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func findingSentence(f gen.ActivityFinding) string {
	held := Duration(f.HeldSeconds)
	share := Percent(f.Share)
	full := fmt.Sprintf("All slots were taken %s of the time and tasks waited %s for a runner.", Percent(f.FullShare), Duration(f.MedianSeconds))
	person := func(who string) string {
		s := fmt.Sprintf("Tasks waited %s for %s (%s of the held time).", held, who, share)
		if f.MedianSeconds == nil {
			return s + " No such wait has ended in this range."
		}
		return s + fmt.Sprintf(" The median wait was %s and the slowest tenth %s.", Duration(f.MedianSeconds), Duration(f.SlowestTenthSeconds))
	}
	switch f.Key {
	case gen.ActivityFindingKeyTooLittleHistory:
		return fmt.Sprintf("Only %s of this range is recorded: too little for a reading.", Duration(f.RecordedSeconds))
	case gen.ActivityFindingKeyMoreSlots:
		return full + " The hosts have room: more slots help."
	case gen.ActivityFindingKeySlotsFullHostBusy:
		return full + fmt.Sprintf(" Runner %s was busy meanwhile: CPU %s, memory %s.", deref(f.RunnerName), points(f.CpuPercent), points(f.MemoryPercent))
	case gen.ActivityFindingKeySlotsFullHostUnknown:
		return full + " The load of the hosts is not known."
	case gen.ActivityFindingKeyRunnerMissing:
		why := map[string]string{
			"no_runner": "no runner could take the run", "runner_not_ready": "the runner was not ready",
			"runner_refused": "the runner refused the run",
		}[deref(f.Reason)]
		return fmt.Sprintf("Tasks waited %s without a usable runner (%s of the held time), mostly because %s.", held, share, why)
	case gen.ActivityFindingKeyLimit:
		s := fmt.Sprintf("Tasks waited %s at a limit (%s of the held time).", held, share)
		if f.Account != nil && f.LeftPercent != nil {
			s += fmt.Sprintf(" The lowest quota was %d%% left on the account %s.", *f.LeftPercent, *f.Account)
		}
		return s
	case gen.ActivityFindingKeyPerson:
		return person("a person")
	case gen.ActivityFindingKeyOrchestrator:
		return person("the orchestrator")
	case gen.ActivityFindingKeyDependency:
		return fmt.Sprintf("Tasks waited %s for other tasks (%s of the held time).", held, share)
	case gen.ActivityFindingKeyPaused:
		return fmt.Sprintf("Tasks waited %s while the scheduler was paused (%s of the held time).", held, share)
	case gen.ActivityFindingKeyLittleWork:
		return fmt.Sprintf("Slot use was %s and the median wait for a runner %s. There was room for more work.", Percent(f.UseShare), Duration(f.MedianSeconds))
	case gen.ActivityFindingKeyNotRecorded:
		return fmt.Sprintf("%s of the held time has no recorded reason, so this reading can miss a cause.", share)
	case gen.ActivityFindingKeyNothingStandsOut:
		return fmt.Sprintf("Nothing stands out. Slot use was %s and the median wait for a runner %s.", Percent(f.UseShare), Duration(f.MedianSeconds))
	}
	return ""
}

// Duration writes a number of seconds as seconds, minutes or hours, and "not
// known" for none.
func Duration(seconds *float64) string {
	if seconds == nil {
		return "not known"
	}
	switch v := *seconds; {
	case v < 60:
		return fmt.Sprintf("%.0f s", v)
	case v < 3600:
		return fmt.Sprintf("%.0f min", v/60)
	default:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", v/3600), ".0") + " h"
	}
}

// Percent writes a share between 0 and 1, and "not known" for none.
func Percent(share *float64) string {
	if share == nil {
		return "not known"
	}
	return fmt.Sprintf("%.0f%%", *share*100)
}

// points writes a value that is in percent already.
func points(v *float64) string {
	if v == nil {
		return "not known"
	}
	return fmt.Sprintf("%.0f%%", *v)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
