// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestUsageQuery(t *testing.T) {
	t.Parallel()
	const project = "0192f0a0-0000-7000-8000-0000000000f1"
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/projects" {
			_, _ = io.WriteString(w, `{"items":[{"id":"`+project+`","name":"shop"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Config{Server: srv.URL, Token: "t"}, "test")

	if _, err := c.Usage(t.Context(), UsageQuery{}); err != nil || !slices.Equal(calls, []string{"/v1/usage?"}) {
		t.Errorf("no filter: %v %v", calls, err)
	}
	calls = nil
	_, err := c.Usage(t.Context(), UsageQuery{From: "2026-12-01", To: "2026-12-07", By: "model", Project: "shop", Account: "team"})
	want := "/v1/usage?account=team&from=2026-12-01&group_by=model&project=" + project + "&to=2026-12-07"
	if err != nil || len(calls) != 2 || calls[1] != want {
		t.Errorf("every filter: %v %v", calls, err)
	}
	calls = nil
	for _, q := range []UsageQuery{{By: "runner"}, {From: "yesterday"}, {To: "2026-13-01"}} {
		if _, err := c.Usage(t.Context(), q); err == nil {
			t.Errorf("%+v: no error", q)
		}
	}
	if len(calls) != 0 {
		t.Errorf("a refused query calls the server: %v", calls)
	}
}

func TestUsageByGroup(t *testing.T) {
	t.Parallel()
	row := func(key string, input, cache int64, cost float64, merged *int64) gen.UsageReportRow {
		label := "name " + key
		return gen.UsageReportRow{
			Key: &key, Label: &label, Runs: 1, RunSeconds: 2, InputTokens: input, OutputTokens: 1, CacheReadTokens: cache,
			CacheCreationTokens: 1, CostUsd: cost, Requests: 2, CostedRequests: 1, EstimatedRequests: 1, MergedPullRequests: merged,
		}
	}
	got := UsageByGroup(gen.UsageReport{Rows: []gen.UsageReportRow{
		row("claude", 10, 0, 3, new(int64(1))), row("codex", 5, 100, 0, nil),
		row("claude", 20, 0, 4, new(int64(2))), row("codex", 5, 100, 0, nil),
	}})
	if len(got) != 2 || got[0].Key != "codex" || got[1].Key != "claude" {
		t.Fatalf("order by tokens: %+v", got)
	}
	want := gen.UsageSums{
		Runs: 2, RunSeconds: 4, InputTokens: 30, OutputTokens: 2, CacheCreationTokens: 2, CostUsd: 7, Requests: 4, CostedRequests: 2, EstimatedRequests: 2,
	}
	if got[1].Sums != want || got[1].Label != "name claude" || got[1].Merged == nil || *got[1].Merged != 3 {
		t.Errorf("claude: %+v", got[1])
	}
	if got[0].Sums.CacheReadTokens != 200 || got[0].Sums.CostUsd != 0 || got[0].Merged != nil {
		t.Errorf("codex: %+v", got[0])
	}
}

func TestUsageSeriesQuery(t *testing.T) {
	t.Parallel()
	const project = "0192f0a0-0000-7000-8000-0000000000f1"
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path+"?"+r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/projects" {
			_, _ = io.WriteString(w, `{"items":[{"id":"`+project+`","name":"shop"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(Config{Server: srv.URL, Token: "t"}, "test")
	// The zone of now does not matter: the client sends UTC.
	now := time.Date(2026, 12, 2, 11, 30, 0, 0, time.FixedZone("", 3600))

	for name, tt := range map[string]struct {
		query UsageSeriesQuery
		want  string
	}{
		"no filter": {UsageSeriesQuery{}, "from=2026-12-01T11%3A00%3A00Z&to=2026-12-02T11%3A00%3A00Z"},
		"only from": {UsageSeriesQuery{From: "2026-12-01T00:00:00Z"}, "from=2026-12-01T00%3A00%3A00Z&to=2026-12-02T11%3A00%3A00Z"},
		"only to":   {UsageSeriesQuery{To: "2026-11-05T01:00:00+01:00"}, "from=2026-11-04T00%3A00%3A00Z&to=2026-11-05T00%3A00%3A00Z"},
		"every filter": {
			UsageSeriesQuery{From: "2026-12-01T00:00:00Z", To: "2026-12-02T00:00:00Z", Bucket: "6h", By: "model", Project: "shop", Account: "team"},
			"account=team&bucket=6h&from=2026-12-01T00%3A00%3A00Z&group_by=model&project=" + project + "&to=2026-12-02T00%3A00%3A00Z",
		},
	} {
		calls = nil
		if _, err := c.UsageSeries(t.Context(), tt.query, now); err != nil || len(calls) == 0 || calls[len(calls)-1] != "/v1/usage/series?"+tt.want {
			t.Errorf("%s: %v %v", name, calls, err)
		}
	}

	calls = nil
	for _, q := range []UsageSeriesQuery{{By: "runner"}, {Bucket: "2h"}, {From: "2026-12-01"}, {To: "now"}, {Project: "shop", Bucket: "1w"}} {
		if _, err := c.UsageSeries(t.Context(), q, now); err == nil {
			t.Errorf("%+v: no error", q)
		}
	}
	if len(calls) != 0 {
		t.Errorf("a refused query calls the server: %v", calls)
	}

	id := uuid.MustParse("0192f0a0-0000-7000-8000-000000000001")
	if _, err := c.TaskUsage(t.Context(), id); err != nil || !slices.Equal(calls, []string{"/v1/tasks/" + id.String() + "/usage?"}) {
		t.Errorf("task usage: %v %v", calls, err)
	}
}
