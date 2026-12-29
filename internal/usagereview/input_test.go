// SPDX-License-Identifier: Elastic-2.0

package usagereview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/activity"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/engine"
)

// Full lists with the longest names fit the bound, and the signals left out are
// the smallest ones, with their number stated.
func TestTheInputStaysWithinItsBound(t *testing.T) {
	t.Parallel()
	// Four bytes each, cut to 80.
	long := strings.Repeat("𝔸", 200)
	review := activity.Review{Signals: map[string]*activity.Signal{}, Tasks: map[uuid.UUID]activity.ReviewTask{}, Returns: map[string]int64{}, Checks: map[string]*activity.CheckTotals{}}
	accounts := map[string]int64{}
	tasks := map[uuid.UUID]int64{}
	for i := range 3 {
		id := uuid.New()
		accounts[fmt.Sprint(i)+long] = 1
		tasks[id] = 1
		review.Tasks[id] = activity.ReviewTask{ID: id, Number: int64(i), Title: long}
	}
	for i := range 40 {
		review.Signals[fmt.Sprintf("failed:%02d", i)] = &activity.Signal{Runs: 1, Tokens: activity.Tokens{Input: int64(1000 - i)}, Accounts: accounts, Tasks: tasks}
	}
	for i := range 15 {
		review.Checks[fmt.Sprintf("%02d%s", i, long)] = &activity.CheckTotals{Failed: 1}
	}
	n := gen.UsageReviewNumbers{Totals: gen.UsageReviewRow{Id: "totals"}, Counts: counts(review)}
	n.Signals, n.MissingSignals = signals(review, 100000, nil)
	if len(n.Signals) != maxSignals || n.MissingSignals != 10 || n.Signals[0].Id != "failed:00" {
		t.Fatalf("%d signals, %d missing", len(n.Signals), n.MissingSignals)
	}
	full := make([]gen.UsageReviewRow, maxSteps)
	for i := range full {
		full[i] = gen.UsageReviewRow{Id: fmt.Sprintf("step:%d", i), Name: ptr(cut(long)), TotalTokens: ptr(int64(1e12))}
	}
	n.Accounts, n.Steps, n.Projects, n.Tasks = full[:maxAccounts], full, full[:maxProjects], full[:maxTasks]
	waits := []activity.DoneWait{{ID: uuid.New(), Number: 100, Title: long}}
	for i := range maxTasks + 2 {
		waits = append(waits, activity.DoneWait{ID: uuid.New(), Number: int64(i), Title: long, Seconds: 1e9, Known: true})
	}
	waited := personWait(waits)
	if len(waited.Tasks) != maxTasks || waited.UnknownTasks != 1 || waited.DoneTasks != int64(len(waits)) ||
		waited.Tasks[0].TaskNumber != 0 || waited.Tasks[1].TaskNumber != 1 || len([]rune(waited.Tasks[0].Name)) != maxName {
		t.Fatalf("person wait = %+v", waited)
	}
	n.PersonWait = &waited
	// Every number of a step, and every list of plugin sets and skills full.
	big := ptr(int64(1e12))
	for i := range full {
		full[i].Runs, full[i].InputTokens, full[i].OutputTokens, full[i].CacheReadTokens, full[i].CacheCreationTokens = big, big, big, big, big
		full[i].Tasks, full[i].TokensPerTask, full[i].BriefRuns, full[i].AverageBriefBytes, full[i].LargestBriefBytes = big, big, big, big, big
	}
	ids := make([]string, maxSetPlugins)
	for i := range ids {
		ids[i] = cut(long)
	}
	sets, skills := []gen.UsageReviewRow{}, []gen.UsageReviewRow{}
	for _, id := range []string{"1", "2", "3", "4", "5", "none", "unknown"} {
		r := runRow("plugins:"+id, 1e9, 1e12)
		r.Plugins, r.FurtherPlugins = &ids, big
		sets = append(sets, r)
	}
	for i := range maxSkills + 2 {
		id := fmt.Sprintf("skill:%02d%s", i, cut(long))
		if i == maxSkills {
			id = "skills:none"
		} else if i > maxSkills {
			id = "skills:unknown"
		}
		r := runRow(id, 1e9, 1e12)
		r.Name = ptr(cut(long))
		skills = append(skills, r)
	}
	n.Plugins, n.Skills = &sets, &skills
	if err := bound(&n); err != nil {
		t.Fatal(err)
	}
	raw, err := engine.EncodeUsageNumbers(n)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > MaxInputBytes {
		t.Errorf("%d bytes", len(raw))
	}
	t.Logf("%d bytes, %d signals", len(raw), len(n.Signals))
	if n.MissingSignals != 40-len(n.Signals) || (len(n.Signals) > 0 && n.Signals[0].Id != "failed:00") {
		t.Errorf("%d signals, %d missing", len(n.Signals), n.MissingSignals)
	}
	// With every list full the signals are gone, then the skills and then the
	// smallest plugin sets. The rows for none and unknown stay.
	ids2 := func(rows []gen.UsageReviewRow) (out []string) {
		for _, r := range rows {
			out = append(out, r.Id)
		}
		return out
	}
	if diff := cmp.Diff([]string{"skills:none", "skills:unknown"}, ids2(*n.Skills)); diff != "" {
		t.Errorf("skills (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"plugins:1", "plugins:2", "plugins:3", "plugins:none", "plugins:unknown"}, ids2(*n.Plugins)); diff != "" {
		t.Errorf("plugin sets (-want +got):\n%s", diff)
	}
	checks := 0
	for _, r := range n.Counts {
		if strings.HasPrefix(r.Id, "check:") {
			checks++
		}
	}
	if checks > maxChecks {
		t.Errorf("%d checks", checks)
	}
}

func TestTheWaitOfARange(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		waits []activity.DoneWait
		want  *float64
	}{
		"no done task":    {nil, ptr(0.0)},
		"all unknown":     {[]activity.DoneWait{{Seconds: 60}}, nil},
		"known and waits": {[]activity.DoneWait{{Seconds: 60}, {Seconds: 90, Known: true}, {Known: true}}, ptr(90.0)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := personWait(c.waits)
			if diff := cmp.Diff(c.want, got.Seconds); diff != "" {
				t.Errorf("seconds (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBoundRetainsNotices(t *testing.T) {
	t.Parallel()
	n := gen.UsageReviewNumbers{Summary: &gen.UsageSummary{Notices: []gen.UsageNotice{{Cause: "missing", Samples: 10, Affected: 5}}}}
	for range 500 {
		n.Summary.Inventory = append(n.Summary.Inventory, gen.InventoryCount{Name: strings.Repeat("x", 100)})
	}
	if err := bound(&n); err != nil {
		t.Fatal(err)
	}
	raw, err := engine.EncodeUsageNumbers(n)
	if err != nil || len(raw) > MaxInputBytes || !strings.HasPrefix(string(raw), `{"summary":`) || !strings.Contains(string(raw), `"affected":5`) {
		t.Errorf("bounded review %d bytes, %v", len(raw), err)
	}
}
