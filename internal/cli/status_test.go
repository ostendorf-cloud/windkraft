// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// A caught secret cannot be held, so its row does not show the hold of the task
// that printed it.
func TestNeedsItemLeavesTheHoldOfTheTaskOffASecret(t *testing.T) {
	task := &gen.TaskSummary{Number: 7, Hold: &gen.TaskHold{Reason: "Waits for the release."}}

	secret := NeedsItem(gen.InboxItem{Kind: gen.InboxKindSecret, Task: task, Secret: &gen.CaughtSecret{Source: gen.SecretSourceVariable}})
	if secret.Hold != nil {
		t.Errorf("hold of a secret = %q, want none", secret.Hold.Reason)
	}
	if waiting := NeedsItem(gen.InboxItem{Kind: gen.InboxKindTask, Task: task}); waiting.Hold == nil {
		t.Error("hold of a waiting task is missing")
	}
}

func TestStatusAsksSixSmallQuestions(t *testing.T) {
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
		"/v1/scheduler?",
		"/v1/instance?",
		"/v1/run-blockers?",
		"/v1/orchestrator?",
	}
	if strings.Join(seen(), "\n") != strings.Join(want, "\n") {
		t.Errorf("requests\n%s\nwant\n%s", strings.Join(seen(), "\n"), strings.Join(want, "\n"))
	}
	if s.NeedsYou.Total != 12 || len(s.NeedsYou.Items) != 1 || s.NeedsYou.Items[0].HumanKind != "approval" || s.DoneUnseen.Total != 2 {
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
	var problem *ProblemError
	if _, err := c.Status(context.Background()); !errors.As(err, &problem) || problem.Code != gen.Forbidden {
		t.Errorf("err = %v", err)
	}
}
