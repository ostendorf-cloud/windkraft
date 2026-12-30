// SPDX-License-Identifier: Elastic-2.0

package usage_test

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

func TestReportAddSumsAndSortsTheModels(t *testing.T) {
	t.Parallel()
	var r usage.Report
	for _, e := range []usage.Event{
		{RequestID: "a", Model: "opus", InputTokens: 1, OutputTokens: 2, CacheReadTokens: 3, CacheCreationTokens: 4, CostMicros: ptr(10)},
		{RequestID: "b", Model: "haiku", InputTokens: 10},
		{RequestID: "c", Model: "opus", CostMicros: ptr(5)},
	} {
		r.Add(e)
	}
	want := usage.Report{
		Requests: 3, CostedRequests: 2, InputTokens: 11, OutputTokens: 2, CacheReadTokens: 3, CacheCreationTokens: 4,
		CostMicros: 15, Models: []string{"haiku", "opus"},
	}
	if diff := cmp.Diff(want, r); diff != "" {
		t.Errorf("report mismatch (-want +got):\n%s", diff)
	}
}

func TestReportAddCountsARequestWithoutAModel(t *testing.T) {
	t.Parallel()
	var r usage.Report
	r.Add(usage.Event{RequestID: "a", InputTokens: 1, OutputTokens: 2})
	if r.Requests != 1 || r.InputTokens != 1 || r.OutputTokens != 2 || len(r.Models) != 0 {
		t.Errorf("report %+v", r)
	}
	r.Add(usage.Event{RequestID: "b", Model: "m", InputTokens: 10})
	r.Add(usage.Event{RequestID: "c", InputTokens: 100})
	if diff := cmp.Diff([]string{"m"}, r.Models); diff != "" || r.Requests != 3 || r.InputTokens != 111 || !r.Valid() {
		t.Errorf("report %+v, valid %v", r, r.Valid())
	}
}

func TestReportAddStopsAtTheModelLimitAndDoesNotOverflow(t *testing.T) {
	t.Parallel()
	var r usage.Report
	for i := range usage.MaxModels + 5 {
		r.Add(usage.Event{RequestID: "r", Model: string(rune('A'+i/26)) + string(rune('a'+i%26))})
	}
	if len(r.Models) != usage.MaxModels || r.Requests != usage.MaxModels+5 || !r.Valid() {
		t.Errorf("models %d, requests %d, valid %v", len(r.Models), r.Requests, r.Valid())
	}
	var big usage.Report
	const top = int64(1<<63 - 1)
	big.Add(usage.Event{RequestID: "a", Model: "m", InputTokens: top})
	big.Add(usage.Event{RequestID: "b", Model: "m", InputTokens: 5})
	if big.InputTokens != top {
		t.Errorf("the sum overflowed: %d", big.InputTokens)
	}
}

func TestReportValid(t *testing.T) {
	t.Parallel()
	ok := usage.Event{RequestID: "a", Model: "m", OccurredAt: time.Now()}
	neg := int64(-1)
	for name, tt := range map[string]struct {
		r    usage.Report
		want bool
	}{
		"empty":               {usage.Report{}, true},
		"a good report":       {usage.Report{Requests: 1, CostedRequests: 1, Models: []string{"m"}, Events: []usage.Event{ok}}, true},
		"fewer events":        {usage.Report{Requests: 5, Events: []usage.Event{ok}}, true},
		"event of no model":   {usage.Report{Requests: 1, Events: []usage.Event{{RequestID: "a"}}}, true},
		"negative sum":        {usage.Report{CacheReadTokens: -1}, false},
		"costed above all":    {usage.Report{Requests: 1, CostedRequests: 2}, false},
		"events above all":    {usage.Report{Requests: 0, Events: []usage.Event{ok}}, false},
		"empty model":         {usage.Report{Models: []string{""}}, false},
		"long model":          {usage.Report{Models: []string{strings.Repeat("m", usage.MaxModelLength+1)}}, false},
		"long request id":     {usage.Report{Requests: 1, Events: []usage.Event{{RequestID: strings.Repeat("r", usage.MaxIDLength+1), Model: "m"}}}, false},
		"negative event cost": {usage.Report{Requests: 1, Events: []usage.Event{{RequestID: "a", Model: "m", CostMicros: &neg}}}, false},
		"negative duration":   {usage.Report{Requests: 1, Events: []usage.Event{{RequestID: "a", Model: "m", DurationMS: &neg}}}, false},
		"negative event":      {usage.Report{Requests: 1, Events: []usage.Event{{RequestID: "a", Model: "m", OutputTokens: -2}}}, false},
	} {
		if got := tt.r.Valid(); got != tt.want {
			t.Errorf("%s: Valid = %v, want %v", name, got, tt.want)
		}
	}
}

func TestWeightedTokens(t *testing.T) {
	t.Parallel()
	const maximum = 1<<63 - 1
	for _, tc := range []struct {
		report usage.Report
		want   int64
	}{
		{usage.Report{CacheReadTokens: 9}, 0},
		{usage.Report{CacheReadTokens: 10}, 1},
		{usage.Report{CacheReadTokens: 5, CacheCreationTokens: 1, InputTokens: 1, OutputTokens: 2}, 13},
		{usage.Report{CacheReadTokens: maximum}, maximum / 20},
		{usage.Report{OutputTokens: maximum}, maximum},
		{usage.Report{CacheCreationTokens: maximum}, maximum},
	} {
		if got := tc.report.WeightedTokens(); got != tc.want {
			t.Errorf("%+v weighted %d, want %d", tc.report, got, tc.want)
		}
	}
}

func TestCleanTextKeepsRequestIdentity(t *testing.T) {
	t.Parallel()
	r := usage.Report{Models: []string{"\xff", "ok"}, Requests: 3, Events: []usage.Event{
		{RequestID: "r\xff", Model: "\xff", Speed: "\xff", QuerySource: "\xff"},
		{RequestID: "r\xff"},
		{RequestID: "r\xfe"},
	}}
	r.CleanText()
	a, b, c := r.Events[0], r.Events[1], r.Events[2]
	if !r.Valid() || a.RequestID != b.RequestID || a.RequestID == c.RequestID || !utf8.ValidString(a.RequestID) || !utf8.ValidString(c.RequestID) {
		t.Fatalf("request IDs after cleaning: %+v", r.Events)
	}
	if a.Model != "" || a.Speed != "" || a.QuerySource != "" || len(r.Models) != 1 || r.Models[0] != "ok" {
		t.Fatalf("cleaned report: %+v", r)
	}
}
