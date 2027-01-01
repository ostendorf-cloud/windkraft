// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

const runnerToken = "wkr_" + "abcdefghijklmnopqrstuvwxyz0123456789"

var (
	workstationRunnerID = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000d1")
	secondRunnerID      = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000d2")
	longName            = "a-runner-with-a-very-long-name-\x1b[31mthat-goes-on-and-on\nand has a second line"
	checkedOld          = time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
)

// runnersAPI is a stateful fake of the runner operations.
type runnersAPI struct {
	mu      sync.Mutex
	runners []gen.Runner
	// sessions is what the running list returns.
	sessions []gen.Session
	// atRisk makes a delete without discard_unpushed refuse with these tasks.
	atRisk []gen.ProblemTask
	// answerCheck makes the runner answer a check: its capacities get a newer checked_at.
	answerCheck bool
	// checkingReads is for how many reads after a check the runner still says checking.
	checkingReads int
	posts         int
	f             *fakeServer
}

func fakeRunner(id uuid.UUID, name string) gen.Runner {
	seen := checkedOld.Add(time.Hour)
	version := "0.4.0"
	cpu, memUsed, memTotal := 12.5, int64(3<<30), int64(16<<30)
	return gen.Runner{
		Id: id, Name: name, Enabled: true, ReadAccess: true, Connected: true, Problems: []string{},
		Version: &version, LastSeenAt: &seen, CreatedAt: checkedOld, UpdatedAt: checkedOld,
		Capacity: []gen.RunnerCapacityState{
			{AgentType: gen.Claude, Slots: 2, Account: ptr("claude-a"), SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedIn, CheckedAt: &checkedOld}},
			{AgentType: gen.Codex, Slots: 1, Account: ptr("codex-b"), SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedOut, Reason: ptr("not_signed_in"), CheckedAt: &checkedOld}},
		},
		Metrics: &gen.RunnerMetrics{SampledAt: seen, CpuPercent: &cpu, MemoryUsedBytes: &memUsed, MemoryTotalBytes: &memTotal},
	}
}

func ptr[T any](v T) *T { return &v }

func newRunnersAPI(t *testing.T) (*runnersAPI, *fakeServer, map[string]string) {
	t.Helper()
	api := &runnersAPI{runners: []gen.Runner{fakeRunner(workstationRunnerID, "workstation"), fakeRunner(secondRunnerID, "laptop")}}
	f, srv := newFake(t)
	api.f = f
	f.answer = api.answer
	return api, f, envFor(srv)
}

func (r *runnersAPI) find(id string) (int, bool) {
	for i, x := range r.runners {
		if x.Id.String() == id {
			return i, true
		}
	}
	return 0, false
}

func (r *runnersAPI) answer(w http.ResponseWriter, req *http.Request) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	p := req.URL.Path
	switch {
	case p == "/v1/sessions":
		reply(200, gen.SessionList{Items: r.sessions})
	case p == "/v1/runners" && req.Method == http.MethodGet:
		reply(200, gen.RunnerList{Items: r.runners})
	case p == "/v1/runners" && req.Method == http.MethodPost:
		r.posts++
		var in gen.RunnerWrite
		_ = json.Unmarshal([]byte(r.f.lastBody()), &in)
		created := fakeRunner(uuid.New(), in.Name)
		created.Capacity = nil
		reply(201, gen.RunnerWithToken{Runner: created, Token: runnerToken})
	case strings.HasPrefix(p, "/v1/runners/"):
		rest := strings.TrimPrefix(p, "/v1/runners/")
		idText, action, _ := strings.Cut(rest, "/")
		i, ok := r.find(idText)
		if !ok {
			writeProblem(w, 404, gen.NotFound, "not found")
			return true
		}
		switch {
		case action == "" && req.Method == http.MethodDelete:
			if len(r.atRisk) > 0 && req.URL.Query().Get("discard_unpushed") != "true" {
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: "Commits that were never pushed could be lost", Status: 409, Code: gen.CommitsMayBeLost, Tasks: &r.atRisk})
				return true
			}
			r.runners = slices.Delete(r.runners, i, i+1)
			w.WriteHeader(http.StatusNoContent)
		case action == "" && req.Method == http.MethodGet:
			x := r.runners[i]
			if r.posts > 0 && r.checkingReads > 0 {
				r.checkingReads--
				x.Capacity = slices.Clone(x.Capacity)
				for j := range x.Capacity {
					x.Capacity[j].SignIn.Checking = true
				}
			}
			reply(200, x)
		case action == "" && req.Method == http.MethodPut:
			var in gen.RunnerWrite
			_ = json.Unmarshal([]byte(r.f.lastBody()), &in)
			x := r.runners[i]
			x.Name, x.Enabled, x.ReadAccess = in.Name, in.Enabled, in.ReadAccess
			if in.Priority != nil {
				x.Priority = *in.Priority
			}
			// New hours are outside their window, like the server answers for a window that is not now.
			if len(in.Hours) > 0 {
				x.Hours, x.OutsideHoursUntil = nil, nil
				_ = json.Unmarshal(in.Hours, &x.Hours)
				if x.Hours != nil {
					until := time.Date(2026, 3, 9, 18, 0, 0, 0, time.UTC)
					x.OutsideHoursUntil = &until
				}
			}
			old := x.Capacity
			x.Capacity = nil
			for _, c := range in.Capacity {
				// An entry without an account means the only one of its type, as on the server.
				var next gen.RunnerCapacityState
				for _, o := range old {
					if o.AgentType == c.AgentType && (c.Account == nil || o.Account != nil && *o.Account == *c.Account) {
						next = o
					}
				}
				next.AgentType, next.Slots = c.AgentType, c.Slots
				x.Capacity = append(x.Capacity, next)
			}
			r.runners[i] = x
			reply(200, x)
		case action == "metrics":
			cpu := 20.0
			reply(200, gen.RunnerMetricsSeries{BucketSeconds: 600, Range: gen.RunnerMetricsRange(req.URL.Query().Get("range")), Points: []gen.RunnerMetricsPoint{
				{At: checkedOld, CpuPercent: &cpu},
				{At: checkedOld.Add(10 * time.Minute)},
			}})
		case action == "sign-in-check":
			r.posts++
			if r.answerCheck {
				now := checkedOld.Add(2 * time.Hour)
				for j := range r.runners[i].Capacity {
					r.runners[i].Capacity[j].SignIn.CheckedAt = &now
				}
			}
			w.WriteHeader(http.StatusAccepted)
		case action == "rotate-token":
			r.posts++
			reply(200, gen.RunnerWithToken{Runner: r.runners[i], Token: runnerToken})
		default:
			return false
		}
	default:
		return false
	}
	return true
}

func (r *runnersAPI) posted(f *fakeServer, suffix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, q := range f.requests {
		if q.Method == http.MethodPost && strings.HasSuffix(q.URL.Path, suffix) {
			n++
		}
	}
	return n
}

func TestRunnersListShowsTheAccountOfEachAgentType(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	account := "ultra"
	signIn := gen.RunnerSignIn{State: gen.RunnerSignInStateUnknown}
	api.runners[1].Capacity = []gen.RunnerCapacityState{
		{AgentType: gen.Claude, Slots: 1, Account: &account, SignIn: signIn},
		{AgentType: gen.Codex, Slots: 1, SignIn: signIn},
	}
	bare := fakeRunner(uuid.New(), "bare")
	bare.Capacity = nil
	api.runners = append(api.runners, bare)
	res := run(t, env, "", "runners", "list")
	lines := strings.Split(strings.TrimRight(res.out, "\n"), "\n")
	if res.code != 0 || len(lines) != 4 {
		t.Fatalf("list: %d %q", res.code, res.out)
	}
	for i, want := range []string{"claude=claude-a,codex=codex-b", "claude=ultra,codex=-", "-"} {
		if f := strings.Fields(lines[i+1]); len(f) != 10 || f[8] != want {
			t.Errorf("row %d: ACCOUNTS is not %q: %q", i+1, want, lines[i+1])
		}
	}
}

func TestRunnersListKeepsALongNameInItsRow(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	api.runners[0].Name = longName
	api.runners[0].Problems = []string{"no GitHub login\non this host"}
	api.runners[1].Enabled, api.runners[1].Connected = false, false
	number := 42
	api.sessions = []gen.Session{{RunnerId: workstationRunnerID, TaskNumber: &number, Runs: []gen.Run{{State: gen.RunStateRunning}, {State: gen.RunStateFailed}}}}
	res := run(t, env, "", "runners", "list")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	lines := strings.Split(strings.TrimRight(res.out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("a row broke:\n%s", res.out)
	}
	if strings.ContainsRune(res.out, 0x1b) {
		t.Errorf("an escape reached the terminal: %q", res.out)
	}
	for _, want := range []string{"ID", "STATE", "CONNECTED", "BOX", "PLATFORM", "SLOTS", "ACCOUNTS", "PROBLEMS"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("header lacks %s: %s", want, lines[0])
		}
	}
	for _, want := range []string{workstationRunnerID.String(), "that-goes-on-and-on", "enabled", "yes", "1/3", "claude=claude-a,codex=codex-b", "no GitHub login"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("row 1 lacks %q: %s", want, lines[1])
		}
	}
	for _, want := range []string{"laptop", "disabled", "no", "0/3", "-"} {
		if !strings.Contains(lines[2], want) {
			t.Errorf("row 2 lacks %q: %s", want, lines[2])
		}
	}
}

func TestRunnersListJSON(t *testing.T) {
	t.Parallel()
	_, _, env := newRunnersAPI(t)
	res := run(t, env, "", "runners", "list", "-o", "json")
	var got []gen.Runner
	if err := json.Unmarshal([]byte(res.out), &got); err != nil || len(got) != 2 || got[0].Id != workstationRunnerID {
		t.Errorf("json = %s, %v", res.out, err)
	}
}

func TestRunnersShowPrintsTheStateAndTheRunningWork(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	until := checkedOld.Add(3 * time.Hour)
	api.runners[0].Refused = &gen.RunnerRefusal{Reason: "disk_full", Until: until}
	number := 42
	start := checkedOld
	runID := uuid.MustParse("0192f0a0-0000-7000-8000-0000000000e9")
	api.sessions = []gen.Session{{RunnerId: workstationRunnerID, TaskNumber: &number, StepKey: "implement", Projects: []gen.SessionProject{{Name: "shop"}, {Name: "web"}}, Runs: []gen.Run{{Id: runID, State: gen.RunStateRunning, CreatedAt: start, StartedAt: &start}}}}
	res := run(t, env, "", "runners", "show", "workstation")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	for _, want := range []string{
		workstationRunnerID.String(), "0.4.0", "disk_full, until 2026-12-21T12:00:00Z", "12.5%", "3.0 GiB/16.0 GiB", "1/3",
		"AGENT TYPE", "claude", "claude-a", "signed_in", "codex", "signed_out", "not_signed_in", "2026-12-21T09:00:00Z",
		"#42", "PROJECT", "shop, web", runID.String(), "implement",
	} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	var query string
	f.mu.Lock()
	for _, q := range f.requests {
		if q.URL.Path == "/v1/sessions" {
			query = q.URL.RawQuery
		}
	}
	f.mu.Unlock()
	if !strings.Contains(query, "running=true") || !strings.Contains(query, "runner_id="+workstationRunnerID.String()) {
		t.Errorf("sessions query = %q", query)
	}
	js := run(t, env, "", "runners", "show", workstationRunnerID.String(), "-o", "json")
	var got gen.Runner
	if err := json.Unmarshal([]byte(js.out), &got); err != nil || got.Id != workstationRunnerID || len(got.Capacity) != 2 {
		t.Errorf("json = %s, %v", js.out, err)
	}
}

func TestRunnersEnableAndDisableSendEnabled(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	res := run(t, env, "", "runners", "disable", "workstation")
	if res.code != 0 || res.out != "runner workstation disabled\nthe machine can be switched off\n" {
		t.Fatalf("disable: %d %q %q", res.code, res.out, res.errOut)
	}
	if !strings.Contains(f.lastBody(), `"enabled":false`) || !strings.Contains(f.lastBody(), `"read_access":true`) || strings.Contains(f.lastBody(), `"account"`) {
		t.Errorf("body = %s", f.lastBody())
	}
	if api.runners[0].Enabled {
		t.Error("still enabled")
	}
	res = run(t, env, "", "runners", "enable", "workstation", "-o", "json")
	var got gen.Runner
	if err := json.Unmarshal([]byte(res.out), &got); err != nil || !got.Enabled || !strings.Contains(f.lastBody(), `"enabled":true`) {
		t.Errorf("enable: %s, %v, %s", res.out, err, f.lastBody())
	}
}

func TestRunnersSetChangesOnlyWhatItNames(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	res := run(t, env, "", "runners", "set", "workstation", "--slots", "claude=5")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	x := api.runners[0]
	if x.Name != "workstation" || !x.ReadAccess || !x.Enabled {
		t.Errorf("runner = %+v", x)
	}
	if len(x.Capacity) != 2 || x.Capacity[0].Slots != 5 || *x.Capacity[0].Account != "claude-a" || x.Capacity[1].Slots != 1 || *x.Capacity[1].Account != "codex-b" {
		t.Errorf("capacity = %+v", x.Capacity)
	}
	res = run(t, env, "", "runners", "set", "workstation", "--slots", "codex=2,opencode=1", "--slots", "claude=0")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	x = api.runners[0]
	if len(x.Capacity) != 3 || x.Capacity[0].Slots != 0 || x.Capacity[1].Slots != 2 || x.Capacity[2].AgentType != gen.Opencode {
		t.Errorf("runner = %+v", x)
	}
}

// twoCodexAccounts gives the first runner a second account of Codex that is signed out.
func twoCodexAccounts(api *runnersAPI) {
	account := "work-2"
	second := api.runners[0].Capacity[1]
	second.Account, second.Slots = &account, 1
	second.SignIn.State = gen.RunnerSignInStateSignedOut
	api.runners[0].Capacity = append(slices.Clone(api.runners[0].Capacity), second)
}

func TestRunnersSetNamesOneOfSeveralAccounts(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	twoCodexAccounts(api)

	res := run(t, env, "", "runners", "set", "workstation", "--slots", "codex=2")
	if res.code == 0 || !strings.Contains(res.errOut, "codex-b, work-2") || !strings.Contains(res.errOut, "codex:codex-b=2") {
		t.Fatalf("a type with two accounts: %d %q", res.code, res.errOut)
	}
	res = run(t, env, "", "runners", "set", "workstation", "--slots", "codex:work-2=4")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	x := api.runners[0]
	if len(x.Capacity) != 3 || x.Capacity[1].Slots != 1 || x.Capacity[2].Slots != 4 || *x.Capacity[2].Account != "work-2" {
		t.Errorf("capacity = %+v", x.Capacity)
	}
	// A change of another field names both accounts, so that the server keeps both.
	res = run(t, env, "", "runners", "disable", "workstation")
	if res.code != 0 || !strings.Contains(f.lastBody(), `"account":"codex-b"`) || !strings.Contains(f.lastBody(), `"account":"work-2"`) {
		t.Errorf("disable: %d %s", res.code, f.lastBody())
	}
}

func TestRunnersCheckSignInNarrowsToAnAccount(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	twoCodexAccounts(api)
	api.answerCheck = true

	res := run(t, env, "", "runners", "check-sign-in", "workstation", "--account", "work-2", "--wait", "5s")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	if !strings.Contains(res.out, "codex with the account work-2 is not signed in") || strings.Contains(res.out, "codex-b") {
		t.Errorf("output:\n%s", res.out)
	}
	res = run(t, env, "", "runners", "check-sign-in", "workstation", "--account", "nobody")
	if res.code == 0 || !strings.Contains(res.errOut, "no capacity for the account nobody") {
		t.Errorf("%d %q", res.code, res.errOut)
	}
	if api.posted(f, "/sign-in-check") != 1 {
		t.Error("an unknown account posted a check")
	}
}

func TestRunnersSetAndMetricsFailBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"runners", "set", "workstation"},
		{"runners", "set", "workstation", "--slots", "gpt=1"},
		{"runners", "set", "workstation", "--slots", "claude=51"},
		{"runners", "set", "workstation", "--slots", "claude"},
		{"runners", "set", "workstation", "--account", "work"},
		{"runners", "metrics", "workstation", "--range", "2d"},
		{"runners", "check-sign-in", "workstation", "--program", "gpt"},
		{"runners", "create", "--runner-token-file", "x"},
		{"runners", "create", "--name", "n", "--account", "a", "--runner-token-file", "x"},
		{"runners", "create", "--name", "n"},
		{"runners", "create", "--name", "n", "--runner-token-file", "x", "--slots", "claude=99"},
		{"runners", "rotate-token", "workstation"},
	} {
		_, f, env := newRunnersAPI(t)
		res := run(t, env, "", args...)
		if res.code != exitUsage {
			t.Errorf("%v: code %d, %q", args, res.code, res.errOut)
		}
		if len(f.requests) != 0 {
			t.Errorf("%v: %d requests", args, len(f.requests))
		}
	}
}

func TestRunnersMetrics(t *testing.T) {
	t.Parallel()
	_, f, env := newRunnersAPI(t)
	res := run(t, env, "", "runners", "metrics", "laptop", "--range", "7d")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	if got := f.last().URL.RawQuery; got != "range=7d" {
		t.Errorf("query = %q", got)
	}
	lines := strings.Split(strings.TrimSpace(res.out), "\n")
	if len(lines) != 3 || !strings.Contains(lines[1], "20.0%") || !strings.Contains(lines[2], "-") {
		t.Errorf("output:\n%s", res.out)
	}
	run(t, env, "", "runners", "metrics", "laptop")
	if got := f.last().URL.RawQuery; got != "range=24h" {
		t.Errorf("default range = %q", got)
	}
	js := run(t, env, "", "runners", "metrics", "laptop", "-o", "json")
	var series gen.RunnerMetricsSeries
	if err := json.Unmarshal([]byte(js.out), &series); err != nil || len(series.Points) != 2 {
		t.Errorf("json = %s, %v", js.out, err)
	}
}

func TestRunnersCheckSignInWaitsForANewerCheck(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	api.answerCheck = true
	res := run(t, env, "", "runners", "check-sign-in", "workstation", "--wait", "5s")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	if api.posted(f, "/sign-in-check") != 1 {
		t.Error("no check was posted")
	}
	if !strings.Contains(res.out, "2026-12-21T11:00:00Z") || strings.Contains(res.out, "has not answered") {
		t.Errorf("output:\n%s", res.out)
	}
	if !strings.Contains(res.out, "codex is not signed in. Sign in on the runner page of the web app.") {
		t.Errorf("no hint:\n%s", res.out)
	}
	if strings.Contains(res.out, "claude is not signed in") {
		t.Errorf("a hint for a signed in program:\n%s", res.out)
	}
}

func TestRunnersCheckSignInPrintsTheOldStateOnTimeout(t *testing.T) {
	t.Parallel()
	_, _, env := newRunnersAPI(t)
	res := run(t, env, "", "runners", "check-sign-in", "workstation", "--program", "codex", "--wait", "50ms")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	if !strings.Contains(res.out, "has not answered") || !strings.Contains(res.out, "2026-12-21T09:00:00Z") {
		t.Errorf("output:\n%s", res.out)
	}
	if strings.Contains(res.out, "claude-a") {
		t.Errorf("--program did not narrow the rows:\n%s", res.out)
	}
}

// The server waits longer than --wait does: the command prints the stored state, not checking.
func TestRunnersCheckSignInPrintsTheStoredStateWhileTheServerStillWaits(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	api.checkingReads = 1000
	res := run(t, env, "", "runners", "check-sign-in", "workstation", "--wait", "50ms")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	for _, want := range []string{"has not answered", "signed_in", "signed_out"} {
		if !strings.Contains(res.out, want) {
			t.Errorf("output lacks %q:\n%s", want, res.out)
		}
	}
	if strings.Contains(res.out, "checking") || strings.Contains(res.out, "is not signed in") {
		t.Errorf("output:\n%s", res.out)
	}
}

// A new check time with checking still set is not the answer yet.
func TestRunnersCheckSignInWaitsUntilTheCheckEnded(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	api.answerCheck, api.checkingReads = true, 1
	res := run(t, env, "", "runners", "check-sign-in", "workstation", "--wait", "5s")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	if strings.Contains(res.out, "checking") || strings.Contains(res.out, "has not answered") {
		t.Errorf("output:\n%s", res.out)
	}
	if !strings.Contains(res.out, "codex is not signed in") {
		t.Errorf("no hint:\n%s", res.out)
	}
}

func TestRunnersShowSaysChecking(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	api.runners[0].Capacity[1].SignIn.Checking = true
	res := run(t, env, "", "runners", "show", "workstation")
	if res.code != 0 || !strings.Contains(res.out, "checking") || strings.Contains(res.out, "signed_out") {
		t.Errorf("%d:\n%s%s", res.code, res.out, res.errOut)
	}
}

func TestRunnersCheckSignInRefusesAProgramTheRunnerLacks(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	res := run(t, env, "", "runners", "check-sign-in", "workstation", "--program", "opencode")
	if res.code == 0 || !strings.Contains(res.errOut, "no capacity for opencode") {
		t.Errorf("%d %q", res.code, res.errOut)
	}
	if api.posted(f, "/sign-in-check") != 0 {
		t.Error("a check was posted")
	}
}

func TestRunnersCreateWritesTheTokenOnlyToTheFile(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	path := filepath.Join(t.TempDir(), "runner.token")
	res := run(t, env, "", "runners", "create", "--name", "build", "--runner-token-file", path, "--slots", "claude=2")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // A path of the test.
	info, _ := os.Stat(path)
	if err != nil || string(raw) != runnerToken+"\n" || info.Mode().Perm() != 0o600 {
		t.Errorf("file = %q, %v, %v", raw, err, info)
	}
	if strings.Contains(res.out+res.errOut, runnerToken) || !strings.Contains(res.out, path) || !strings.Contains(res.out, "build") {
		t.Errorf("output:\n%s%s", res.out, res.errOut)
	}
	var body gen.RunnerWrite
	for i, q := range f.requests {
		if q.Method == http.MethodPost && q.URL.Path == "/v1/runners" {
			_ = json.Unmarshal([]byte(f.bodies[i]), &body)
		}
	}
	if body.Name != "build" || !body.Enabled || !body.ReadAccess || len(body.Capacity) != 1 || body.Capacity[0].Slots != 2 {
		t.Errorf("body = %+v", body)
	}
	// -o json prints the runner without the token.
	path2 := filepath.Join(t.TempDir(), "second.token")
	js := run(t, env, "", "runners", "create", "--name", "second", "--runner-token-file", path2, "-o", "json")
	var got gen.Runner
	if js.code != 0 || json.Unmarshal([]byte(js.out), &got) != nil || got.Name != "second" || strings.Contains(js.out+js.errOut, runnerToken) {
		t.Errorf("json: %d %s %s", js.code, js.out, js.errOut)
	}
	_ = api
}

func TestRunnersCreateRefusesAnExistingFileAndAMissingFolder(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	existing := filepath.Join(t.TempDir(), "taken")
	if err := os.WriteFile(existing, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{existing, filepath.Join(t.TempDir(), "no-folder", "x")} {
		res := run(t, env, "", "runners", "create", "--name", "n", "--runner-token-file", path)
		if res.code == 0 {
			t.Errorf("%s: no error", path)
		}
		if api.posted(f, "/runners") != 0 {
			t.Errorf("%s: the server saw a POST", path)
		}
	}
	if raw, _ := os.ReadFile(existing); string(raw) != "keep\n" { //nolint:gosec // A path of the test.
		t.Errorf("the file was changed: %q", raw)
	}
}

func TestRunnersRotateTokenWritesTheTokenOnlyToTheFile(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	path := filepath.Join(t.TempDir(), "rotated")
	res := run(t, env, "", "runners", "rotate-token", "workstation", "--runner-token-file", path)
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	raw, _ := os.ReadFile(path) //nolint:gosec // A path of the test.
	info, _ := os.Stat(path)
	if string(raw) != runnerToken+"\n" || info.Mode().Perm() != 0o600 || strings.Contains(res.out+res.errOut, runnerToken) {
		t.Errorf("file %q mode %v, output %q %q", raw, info.Mode(), res.out, res.errOut)
	}
	// A second run with the same path is refused, and the token is not rotated again.
	again := run(t, env, "", "runners", "rotate-token", "workstation", "--runner-token-file", path)
	if again.code == 0 || api.posted(f, "/rotate-token") != 1 {
		t.Errorf("second run: %d %q, %d posts", again.code, again.errOut, api.posted(f, "/rotate-token"))
	}
	js := run(t, env, "", "runners", "rotate-token", workstationRunnerID.String(), "--runner-token-file", filepath.Join(t.TempDir(), "j"), "-o", "json")
	if js.code != 0 || strings.Contains(js.out, runnerToken) {
		t.Errorf("json: %d %s", js.code, js.out)
	}
}

func TestRunnersCreateRemovesTheFileWhenTheCallFails(t *testing.T) {
	t.Parallel()
	_, f, env := newRunnersAPI(t)
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPost {
			writeProblem(w, http.StatusConflict, gen.Conflict, "The name is taken")
			return true
		}
		return false
	}
	path := filepath.Join(t.TempDir(), "gone")
	res := run(t, env, "", "runners", "create", "--name", "n", "--runner-token-file", path)
	if res.code == 0 {
		t.Error("no error")
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the empty file stayed")
	}
}

func TestTasksShowNamesTheRepeatedChecks(t *testing.T) {
	t.Parallel()
	_, f, env := newRunnersAPI(t)
	f.edit = func(task *gen.Task) { task.RepeatingChecks = &[]string{"build", "e2e\nactions: none"} }
	res := run(t, env, "", "tasks", "show", "42")
	if res.code != 0 || !strings.Contains(res.out, "repeating checks:") || !strings.Contains(res.out, "build, e2e actions: none") {
		t.Errorf("with a repeat: %d\n%s%s", res.code, res.out, res.errOut)
	}
	f.edit = nil
	if res := run(t, env, "", "tasks", "show", "42"); strings.Contains(res.out, "repeating checks:") {
		t.Errorf("a row without a repeat:\n%s", res.out)
	}
}

func TestTasksShowNamesTheRunner(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	f.edit = func(task *gen.Task) { task.RunnerId = &workstationRunnerID }
	res := run(t, env, "", "tasks", "show", "42")
	if res.code != 0 || !strings.Contains(res.out, "runner:") || !strings.Contains(res.out, "workstation (connected)") {
		t.Errorf("connected: %d\n%s%s", res.code, res.out, res.errOut)
	}
	api.runners[0].Connected = false
	res = run(t, env, "", "tasks", "show", "42")
	if !strings.Contains(res.out, "workstation (not connected)") {
		t.Errorf("not connected:\n%s", res.out)
	}
	// A runner that cannot be read prints its ID and the command still succeeds.
	other := uuid.MustParse("0192f0a0-0000-7000-8000-0000000000d9")
	f.edit = func(task *gen.Task) { task.RunnerId = &other }
	res = run(t, env, "", "tasks", "show", "42")
	if res.code != 0 || !strings.Contains(res.out, other.String()) {
		t.Errorf("unknown: %d\n%s", res.code, res.out)
	}
	// JSON stays the task.
	f.edit = func(task *gen.Task) { task.RunnerId = &workstationRunnerID }
	js := run(t, env, "", "tasks", "show", "42", "-o", "json")
	var task gen.Task
	if err := json.Unmarshal([]byte(js.out), &task); err != nil || task.RunnerId == nil || *task.RunnerId != workstationRunnerID {
		t.Errorf("json = %s, %v", js.out, err)
	}
	// No runner, no row.
	f.edit = nil
	if res := run(t, env, "", "tasks", "show", "42"); strings.Contains(res.out, "runner:") {
		t.Errorf("a runner row without a runner:\n%s", res.out)
	}
}

func TestRunnersDelete(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	api.atRisk = []gen.ProblemTask{{Id: task42, Number: 4, Title: "a"}, {Id: task42, Number: 9, Title: "b"}}

	res := run(t, env, "", "runners", "delete", "workstation")
	if res.code == 0 || !strings.Contains(res.errOut, "#4, #9") || !strings.Contains(res.errOut, "--discard-unpushed") {
		t.Fatalf("without the flag: %d %s", res.code, res.errOut)
	}
	res = run(t, env, "", "runners", "delete", "WORKSTATION", "--discard-unpushed")
	if res.code != 0 || !strings.Contains(res.out, "Deleted runner workstation") || len(api.runners) != 1 {
		t.Fatalf("with the flag: %d %s %s", res.code, res.out, res.errOut)
	}
	api.atRisk = nil
	// Given by its ID, the line still names the runner.
	other, _, otherEnv := newRunnersAPI(t)
	res = run(t, otherEnv, "", "runners", "delete", secondRunnerID.String())
	if res.code != 0 || !strings.Contains(res.out, "Deleted runner laptop ("+secondRunnerID.String()+")") || len(other.runners) != 1 {
		t.Fatalf("by ID: %d %s %s", res.code, res.out, res.errOut)
	}
	res = run(t, env, "", "runners", "delete", "laptop", "-o", "json")
	if res.code != 0 || !strings.Contains(res.out, secondRunnerID.String()) {
		t.Fatalf("json: %d %s %s", res.code, res.out, res.errOut)
	}
}

func TestARunnerThatIsNotReadyShowsWhyAndWhatToDo(t *testing.T) {
	t.Parallel()
	api, f, env := newRunnersAPI(t)
	since := checkedOld.Add(time.Hour)
	api.runners[0].NotReady = &gen.RunnerNotReady{Cause: gen.HostKey, Reason: "Host key\nverification failed", Since: since}

	list := run(t, env, "", "runners", "list")
	if !strings.Contains(list.out, "not ready") {
		t.Errorf("list: %s", list.out)
	}
	show := run(t, env, "", "runners", "show", "workstation")
	for _, want := range []string{"not ready", "host_key", "Host key verification failed", "2026-12-21T10:00:00Z", "known_hosts", "every minute"} {
		if !strings.Contains(show.out, want) {
			t.Errorf("show lacks %q:\n%s", want, show.out)
		}
	}

	f.edit = func(task *gen.Task) {
		task.RunnersNotReady = []gen.TaskRunnerNotReady{{RunnerId: workstationRunnerID, Name: "workstation", Cause: gen.Network, Reason: "no route", Since: since}}
	}
	task := run(t, env, "", "tasks", "show", "42")
	if !strings.Contains(task.out, "waiting for:") || !strings.Contains(task.out, "runner workstation, not ready (network): no route") {
		t.Errorf("tasks show:\n%s%s", task.out, task.errOut)
	}

	f.edit = func(task *gen.Task) { task.WaitsForPausedRunner = true }
	if task = run(t, env, "", "tasks", "show", "42"); !regexp.MustCompile(`(?m)^waiting for:\s+a runner that is paused or outside its hours$`).MatchString(task.out) {
		t.Errorf("tasks show:\n%s%s", task.out, task.errOut)
	}

	reason := "Refused by the runner: mise install failed\nexit status 1"
	f.edit = func(task *gen.Task) { task.KeptOnRunnerReason = &reason }
	kept := regexp.MustCompile(`(?m)^kept on runner:\s+Refused by the runner: mise install failed.+exit status 1 \(move it with windkraft tasks rebind 42\)$`)
	if task = run(t, env, "", "tasks", "show", "42"); !kept.MatchString(task.out) {
		t.Errorf("tasks show:\n%s%s", task.out, task.errOut)
	}
}

func TestRunnersDisableAndShowSayWhatIsLeft(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	api.runners[0].LiveRuns, api.runners[0].LiveChecks = 2, 1
	res := run(t, env, "", "runners", "disable", "workstation")
	if res.out != "runner workstation disabled\n2 runs and 1 check left\n" {
		t.Errorf("disable: %d %q %q", res.code, res.out, res.errOut)
	}
	res = run(t, env, "", "runners", "show", "workstation")
	if !regexp.MustCompile(`(?m)^work left\s+2 runs and 1 check left$`).MatchString(res.out) {
		t.Errorf("show:\n%s", res.out)
	}
	run(t, env, "", "runners", "enable", "workstation")
	if res = run(t, env, "", "runners", "show", "workstation"); strings.Contains(res.out, "work left") {
		t.Errorf("an enabled runner has no work left row:\n%s", res.out)
	}
}

// lastWrite is the body of the last write of a runner.
func lastWrite(t *testing.T, f *fakeServer) gen.RunnerWrite {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if m := f.requests[i].Method; m == http.MethodPut || m == http.MethodPost {
			var in gen.RunnerWrite
			if err := json.Unmarshal([]byte(f.bodies[i]), &in); err != nil {
				t.Fatalf("decode the write: %v", err)
			}
			return in
		}
	}
	t.Fatal("no write was sent")
	return gen.RunnerWrite{}
}

func TestRunnersSetTheRunnerPriority(t *testing.T) {
	t.Parallel()
	_, f, env := newRunnersAPI(t)
	for _, tc := range []struct {
		args            []string
		priority, slots int
	}{
		{[]string{"--priority", "10"}, 10, 2},
		{[]string{"--slots", "claude=3"}, 10, 3},
		{[]string{"--priority=-10"}, -10, 3},
		{[]string{"--priority", "-100"}, -100, 3},
		{[]string{"--priority", "0"}, 0, 3},
		{[]string{"--priority", "100", "--slots", "claude=4"}, 100, 4},
	} {
		res := run(t, env, "", append([]string{"runners", "set", "workstation"}, tc.args...)...)
		if res.code != 0 {
			t.Fatalf("%v: code %d: %s", tc.args, res.code, res.errOut)
		}
		w := lastWrite(t, f)
		if w.Priority == nil || *w.Priority != tc.priority || w.Capacity[0].Slots != tc.slots {
			t.Errorf("%v: write = %+v, priority %v", tc.args, w, w.Priority)
		}
	}
	res := run(t, env, "", "runners", "show", "workstation")
	if res.code != 0 || !regexp.MustCompile(`(?m)^priority +100$`).MatchString(res.out) {
		t.Errorf("show: %d\n%s", res.code, res.out)
	}
	list := run(t, env, "", "runners", "list")
	if list.code != 0 || !regexp.MustCompile(`SLOTS +PRIORITY +ACCOUNTS`).MatchString(list.out) || !regexp.MustCompile(`workstation .* \d+/\d+ +100 `).MatchString(list.out) {
		t.Errorf("list: %d\n%s", list.code, list.out)
	}
}

func TestRunnersRefuseAWrongRunnerPriorityBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	_, f, env := newRunnersAPI(t)
	token := filepath.Join(t.TempDir(), "t")
	for _, args := range [][]string{
		{"runners", "set", "workstation"},
		{"runners", "set", "workstation", "--priority", "101"},
		{"runners", "set", "workstation", "--priority=-101"},
		{"runners", "set", "workstation", "--priority", "1.5"},
		{"runners", "create", "--name", "n", "--runner-token-file", token, "--priority", "101"},
	} {
		if res := run(t, env, "", args...); res.code != 2 {
			t.Errorf("%v: code %d: %s", args, res.code, res.errOut)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) != 0 {
		t.Errorf("requests = %d, want none", len(f.requests))
	}
}

func TestRunnersCreateSendsTheRunnerPriorityOnlyWhenItIsGiven(t *testing.T) {
	t.Parallel()
	_, f, env := newRunnersAPI(t)
	for _, tc := range []struct {
		args []string
		want *int
	}{
		{nil, nil},
		{[]string{"--priority", "0"}, ptr(0)},
		{[]string{"--priority", "-5"}, ptr(-5)},
	} {
		args := append([]string{"runners", "create", "--name", "n", "--runner-token-file", filepath.Join(t.TempDir(), "t")}, tc.args...)
		if res := run(t, env, "", args...); res.code != 0 {
			t.Fatalf("%v: code %d: %s", tc.args, res.code, res.errOut)
		}
		if got := lastWrite(t, f).Priority; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%v: priority = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestRunnersShowTheBox(t *testing.T) {
	t.Parallel()
	version := "0.7.1"
	reason := "bubblewrap (bwrap) is\nnot installed"
	for _, c := range []struct {
		name     string
		version  *string
		boundary *gen.RunnerBoundary
		column   string
		show     []string
		without  []string
	}{
		{"active", &version, &gen.RunnerBoundary{State: gen.RunnerBoundaryStateActive}, "active", []string{"box"}, []string{"about the box", "box reason"}},
		{"off", &version, &gen.RunnerBoundary{State: gen.RunnerBoundaryStateOff, Reason: &reason}, "off", []string{"can read the logins", "bubblewrap (bwrap) is not installed"}, nil},
		{"unavailable", &version, &gen.RunnerBoundary{State: gen.RunnerBoundaryStateUnavailable, Reason: &reason}, "unavailable", []string{"refuses runs", "bubblewrap (bwrap) is not installed"}, nil},
		{"earlier release", &version, nil, "-", []string{"earlier release", "RestrictSUIDSGID"}, []string{"box reason"}},
		{"never connected", nil, nil, "-", []string{"box"}, []string{"earlier release"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			api, _, env := newRunnersAPI(t)
			api.runners[0].Version, api.runners[0].Boundary = c.version, c.boundary

			list := run(t, env, "", "runners", "list")
			lines := strings.Split(strings.TrimRight(list.out, "\n"), "\n")
			if f := strings.Fields(lines[1]); list.code != 0 || len(f) < 5 || f[4] != c.column {
				t.Errorf("list: BOX is not %q: %s", c.column, list.out)
			}
			show := run(t, env, "", "runners", "show", "workstation")
			for _, want := range c.show {
				if !strings.Contains(show.out, want) {
					t.Errorf("show lacks %q:\n%s", want, show.out)
				}
			}
			for _, not := range c.without {
				if strings.Contains(show.out, not) {
					t.Errorf("show has %q:\n%s", not, show.out)
				}
			}
		})
	}
}

func TestRunnersShowThePlatform(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		platform *gen.RunnerPlatform
		want     string
	}{
		{new(gen.RunnerPlatformWSL), "wsl"},
		{nil, "-"},
	} {
		t.Run(c.want, func(t *testing.T) {
			t.Parallel()
			api, _, env := newRunnersAPI(t)
			api.runners[0].Platform = c.platform

			list := run(t, env, "", "runners", "list")
			lines := strings.Split(strings.TrimRight(list.out, "\n"), "\n")
			if f := strings.Fields(lines[1]); list.code != 0 || !regexp.MustCompile(`BOX +PLATFORM +SLOTS`).MatchString(lines[0]) || len(f) < 6 || f[5] != c.want {
				t.Errorf("list: PLATFORM is not %q: %s", c.want, list.out)
			}
			show := run(t, env, "", "runners", "show", "workstation")
			if !regexp.MustCompile(`(?m)^platform +` + regexp.QuoteMeta(c.want) + `$`).MatchString(show.out) {
				t.Errorf("show: platform is not %q:\n%s", c.want, show.out)
			}
		})
	}
}

func TestRunnersShowPrintsTheRefusedProjects(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	until := checkedOld.Add(3 * time.Hour)
	api.runners[0].RefusedProjects = &[]gen.RunnerProjectRefusal{{ProjectId: uuid.New(), ProjectName: "shop", Reason: "mise install failed\nin the repository", Until: until}}
	res := run(t, env, "", "runners", "show", "workstation")
	if res.code != 0 {
		t.Fatalf("code %d: %s", res.code, res.errOut)
	}
	var line string
	for _, l := range strings.Split(res.out, "\n") {
		if strings.HasPrefix(l, "refuses project") {
			line = l
		}
	}
	for _, want := range []string{"shop: mise install failed", "in the repository", "until 2026-12-21T12:00:00Z"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q lacks %q:\n%s", line, want, res.out)
		}
	}
}

// codexMissing makes the last report of the first runner lack Codex: the server then gives no check time.
func codexMissing(api *runnersAPI) {
	for i := range api.runners[0].Capacity {
		if c := &api.runners[0].Capacity[i]; c.AgentType == gen.Codex {
			c.SignIn = gen.RunnerSignIn{State: gen.RunnerSignInStateUnknown, Reason: ptr(string(gen.ProgramMissing))}
		}
	}
}

func TestRunnersCheckSignInDoesNotWaitForAMissingProgram(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	twoCodexAccounts(api)
	codexMissing(api)
	start := time.Now()
	res := run(t, env, "", "runners", "check-sign-in", "workstation", "--program", "codex", "--wait", "1m")
	if res.code != 0 || time.Since(start) > 30*time.Second {
		t.Fatalf("code %d after %s: %s", res.code, time.Since(start), res.errOut)
	}
	if strings.Count(res.out, "codex is missing on the runner. The runner page of the web app says how to install it.") != 1 || !strings.Contains(res.out, "program_missing") {
		t.Errorf("no installation step:\n%s", res.out)
	}
	for _, wrong := range []string{"has not answered", "not signed in", "Sign in"} {
		if strings.Contains(res.out, wrong) {
			t.Errorf("output has %q:\n%s", wrong, res.out)
		}
	}
	js := run(t, env, "", "runners", "check-sign-in", "workstation", "--program", "codex", "--wait", "1m", "-o", "json")
	var got gen.Runner
	if err := json.Unmarshal([]byte(js.out), &got); err != nil || got.Capacity[1].SignIn.Reason == nil || *got.Capacity[1].SignIn.Reason != "program_missing" {
		t.Errorf("json = %s, %v", js.out, err)
	}
}

// A missing program does not end the wait for the other ones.
func TestRunnersCheckSignInStillWaitsForTheOtherPrograms(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	codexMissing(api)
	res := run(t, env, "", "runners", "check-sign-in", "workstation", "--wait", "50ms")
	if res.code != 0 || !strings.Contains(res.out, "has not answered") || !strings.Contains(res.out, "codex is missing on the runner.") {
		t.Errorf("code %d:\n%s", res.code, res.out)
	}
}

func TestRunnersShowNamesAMissingProgram(t *testing.T) {
	t.Parallel()
	api, _, env := newRunnersAPI(t)
	codexMissing(api)
	res := run(t, env, "", "runners", "show", "workstation")
	if res.code != 0 || !strings.Contains(res.out, "program_missing (install the program on the runner)") || strings.Contains(res.out, "signed_out") {
		t.Errorf("code %d:\n%s", res.code, res.out)
	}
}
