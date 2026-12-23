// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func id(n int) uuid.UUID {
	return uuid.MustParse("0192f0a0-0000-7000-8000-" + strings.Repeat("0", 9) + strconv.Itoa(100+n))
}

// newClient returns a client of a test server that runs h. The function returns the requests
// the server got so far.
func newClient(t *testing.T, h http.HandlerFunc) (*Client, func() []string) {
	t.Helper()
	var (
		mu   sync.Mutex
		seen []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return NewClient(Config{Server: srv.URL, Token: "wkp_x"}, "test"), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

func TestNewClientRecordsConcurrentRequests(t *testing.T) {
	c, seen := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{}"))
	})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := c.do(context.Background(), http.MethodGet, "/instance", nil, nil, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := len(seen()); got != 20 {
		t.Errorf("recorded %d requests, want 20", got)
	}
}

func TestFindInitiative(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/initiatives":
			start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
			var items []gen.InitiativeSummary
			for n := 5; n >= 1; n-- {
				items = append(items, gen.InitiativeSummary{Id: id(n), Number: n})
			}
			end := min(start+2, len(items))
			page := gen.InitiativeList{Items: items[start:end]}
			if end < len(items) {
				next := strconv.Itoa(end)
				page.NextCursor = &next
			}
			_ = json.NewEncoder(w).Encode(page)
		case strings.HasPrefix(r.URL.Path, "/v1/initiatives/"):
			got, err := uuid.Parse(strings.TrimPrefix(r.URL.Path, "/v1/initiatives/"))
			if err != nil {
				t.Errorf("bad path %s", r.URL.Path)
			}
			_ = json.NewEncoder(w).Encode(gen.Initiative{Id: got, Title: "found"})
		}
	})
	for _, tc := range []struct {
		ref  string
		want uuid.UUID
		fail bool
	}{
		{ref: id(2).String(), want: id(2)},
		{ref: "#1", want: id(1)},
		{ref: "4", want: id(4)},
		{ref: " 5 ", want: id(5)},
		{ref: "9", fail: true},
		{ref: "0", fail: true},
		{ref: "abc", fail: true},
	} {
		got, err := c.FindInitiative(context.Background(), tc.ref)
		if tc.fail {
			if err == nil {
				t.Errorf("%q: want an error", tc.ref)
			}
			continue
		}
		if err != nil || got.Id != tc.want {
			t.Errorf("%q: got %v, %v; want %v", tc.ref, got.Id, err, tc.want)
		}
	}
}

func TestStatusAsksSevenSmallQuestions(t *testing.T) {
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/inbox":
			human := gen.HumanKind("approval")
			_ = json.NewEncoder(w).Encode(gen.InboxList{Total: 12, Items: []gen.InboxItem{{
				Task: &gen.TaskSummary{Number: 3, Title: "T"}, ProjectName: new("p"), Reason: gen.InboxReasonHumanStep, HumanKind: &human, WaitingSince: at,
			}}})
		case "/v1/inbox/done":
			_ = json.NewEncoder(w).Encode(gen.InboxDoneList{Total: 2, Items: []gen.InboxDoneItem{{Task: gen.TaskSummary{Number: 4, Title: "D"}, ProjectName: "p", DoneAt: at}}})
		case "/v1/initiatives":
			_ = json.NewEncoder(w).Encode(gen.InitiativeList{Items: []gen.InitiativeSummary{{Number: 1, Title: "I", State: gen.InitiativeStateAsking}}})
		case "/v1/scheduler":
			_ = json.NewEncoder(w).Encode(gen.Scheduler{RunningTasks: 24, Waiting: 3})
		case "/v1/instance":
			_ = json.NewEncoder(w).Encode(gen.Instance{})
		case "/v1/run-blockers":
			account := "claude-a"
			_ = json.NewEncoder(w).Encode(gen.RunBlockerList{Items: []gen.RunBlocker{{Kind: gen.RunBlockerKindBillingUnknown, Account: &account}}})
		case "/v1/orchestrator":
			_ = json.NewEncoder(w).Encode(gen.Orchestrator{NotReacting: &gen.OrchestratorNotReacting{Cause: gen.CauseNoCall, Since: at}})
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	s, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/v1/inbox?audience=person&limit=10",
		"/v1/inbox/done?limit=5",
		"/v1/initiatives?limit=20&state=asking&state=concept_ready&state=waiting_for_owner&state=building",
		"/v1/scheduler?",
		"/v1/instance?",
		"/v1/run-blockers?",
		"/v1/orchestrator?",
	}
	if strings.Join(seen(), "\n") != strings.Join(want, "\n") {
		t.Errorf("requests\n%s\nwant\n%s", strings.Join(seen(), "\n"), strings.Join(want, "\n"))
	}
	if s.NeedsYou.Total != 12 || len(s.NeedsYou.Items) != 1 || s.NeedsYou.Items[0].HumanKind != "approval" || s.DoneUnseen.Total != 2 || len(s.Initiatives) != 1 {
		t.Errorf("status = %+v", s)
	}
	if s.Orchestrator == nil || NotReactingText(*s.Orchestrator) != "does not react (no_call) since 2026-12-21T10:00:00Z" {
		t.Errorf("orchestrator = %+v", s.Orchestrator)
	}
	raw, _ := json.Marshal(s)
	if !strings.Contains(string(raw), `"blockers":[{"account":"claude-a","kind":"billing_unknown"}]`) {
		t.Errorf("status misses what blocks runs: %s", raw)
	}
	if !strings.Contains(string(raw), `"running":24`) || !strings.Contains(string(raw), `"waiting_for_slot":3`) {
		t.Errorf("status misses the counts: %s", raw)
	}
	for _, bad := range []string{"description", "rounds", "idea"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("status holds %q: %s", bad, raw)
		}
	}
}

func TestStatusInstance(t *testing.T) {
	label, color := "stage", gen.InstanceColor("orange")
	for name, tc := range map[string]struct {
		code int
		body any
		want *StatusInstance
	}{
		"with a label":    {http.StatusOK, gen.Instance{Label: &label, Color: &color}, &StatusInstance{Label: "stage", Color: "orange"}},
		"without a label": {http.StatusOK, gen.Instance{}, nil},
		"an older server": {http.StatusNotFound, gen.Problem{Code: gen.NotFound, Title: "no", Status: 404}, nil},
		"a failure":       {http.StatusInternalServerError, gen.Problem{Code: gen.Internal, Title: "no", Status: 500}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/instance" {
					w.WriteHeader(tc.code)
					_ = json.NewEncoder(w).Encode(tc.body)
					return
				}
				_, _ = w.Write([]byte(`{}`))
			})
			s, err := c.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(s.Instance, tc.want) {
				t.Errorf("instance = %+v, want %+v", s.Instance, tc.want)
			}
			raw, _ := json.Marshal(s)
			if strings.Contains(string(raw), `"instance"`) != (tc.want != nil) {
				t.Errorf("json = %s", raw)
			}
		})
	}
}

// A newer command line tool can meet a server without the list of what blocks runs.
func TestStatusOfAnOlderServerLeavesTheBlockersOut(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/run-blockers" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	})
	s, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(s); s.Blockers != nil || strings.Contains(string(raw), "blockers") {
		t.Errorf("status = %s", raw)
	}
}

func TestStatusFailsOnAProblem(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(gen.Problem{Code: gen.Forbidden, Title: "no", Status: 403})
	})
	if _, err := c.Status(context.Background()); !IsProblem(err, gen.Forbidden) {
		t.Errorf("err = %v", err)
	}
}
