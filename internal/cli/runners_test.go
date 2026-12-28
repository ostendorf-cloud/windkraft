// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

var runnerAt = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func runnerNamed(n int, name string) gen.Runner {
	return gen.Runner{
		Id: id(n), Name: name, Enabled: true, ReadAccess: false, Connected: true,
		Capacity: []gen.RunnerCapacityState{
			{AgentType: gen.Claude, Slots: 2, Account: ptr("claude-a"), SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedIn}},
			{AgentType: gen.Codex, Slots: 1, Account: ptr("codex-b"), SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedOut}},
		},
	}
}

// runnersServer serves the runners and records the body of a PUT.
func runnersServer(t *testing.T, runners []gen.Runner, put *gen.RunnerWrite) (*Client, func() []string) {
	t.Helper()
	return newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/runners" {
			_ = json.NewEncoder(w).Encode(gen.RunnerList{Items: runners})
			return
		}
		for _, x := range runners {
			if r.URL.Path != "/v1/runners/"+x.Id.String() {
				continue
			}
			if r.Method == http.MethodPut {
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, put); err != nil {
					t.Errorf("decode the PUT body: %v", err)
				}
			}
			_ = json.NewEncoder(w).Encode(x)
			return
		}
		writeProblem(w, http.StatusNotFound, gen.NotFound)
	})
}

func TestFindRunnerRecord(t *testing.T) {
	runners := []gen.Runner{runnerNamed(1, "workstation"), runnerNamed(2, "Laptop"), runnerNamed(3, "twin"), runnerNamed(4, "twin"), runnerNamed(5, "Case"), runnerNamed(6, "case")}
	c, _ := runnersServer(t, runners, &gen.RunnerWrite{})
	for name, tc := range map[string]struct {
		ref     string
		want    uuid.UUID
		wantErr string
	}{
		"by ID":              {id(2).String(), id(2), ""},
		"exact name":         {"workstation", id(1), ""},
		"name case-blind":    {"laptop", id(2), ""},
		"exact beats folded": {"Case", id(5), ""},
		"two with the name":  {"twin", uuid.Nil, "2 runners are named"},
		"unknown name":       {"nobody", uuid.Nil, "no runner named"},
		"unknown ID":         {id(99).String(), uuid.Nil, "no runner with the ID"},
		"empty":              {" ", uuid.Nil, "empty"},
	} {
		got, err := c.FindRunnerRecord(t.Context(), tc.ref)
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: err = %v, want %q", name, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got.Id != tc.want {
			t.Errorf("%s: %v, %v", name, got.Id, err)
		}
	}
}

func TestChangeRunnerWritesTheWholeRunnerBack(t *testing.T) {
	r := runnerNamed(1, "workstation")
	r.ReadAccess = true
	r.Enabled = true
	r.Priority = 7
	var put gen.RunnerWrite
	c, seen := runnersServer(t, []gen.Runner{r}, &put)
	if _, err := c.ChangeRunner(t.Context(), "workstation", func(w *gen.RunnerWrite) error {
		w.Enabled = false
		return nil
	}); err != nil {
		t.Fatalf("change: %v", err)
	}
	if put.Name != "workstation" || !put.ReadAccess || put.Enabled || put.Priority == nil || *put.Priority != 7 {
		t.Errorf("put = %+v", put)
	}
	if len(put.Capacity) != 2 {
		t.Fatalf("capacity = %+v", put.Capacity)
	}
	for i, want := range []gen.RunnerCapacity{{AgentType: gen.Claude, Slots: 2}, {AgentType: gen.Codex, Slots: 1}} {
		got := put.Capacity[i]
		if got != want {
			t.Errorf("capacity[%d] = %+v", i, got)
		}
	}
	if len(seen()) != 3 || !strings.HasPrefix(seen()[2], "/v1/runners/"+id(1).String()) {
		t.Errorf("calls = %v", seen())
	}
}

func TestChangeRunnerStopsWhenTheChangeFails(t *testing.T) {
	var put gen.RunnerWrite
	c, seen := runnersServer(t, []gen.Runner{runnerNamed(1, "workstation")}, &put)
	if _, err := c.ChangeRunner(t.Context(), "workstation", func(*gen.RunnerWrite) error { return os.ErrInvalid }); err == nil {
		t.Fatal("no error")
	}
	if put.Name != "" {
		t.Errorf("a write was sent: %+v", put)
	}
	_ = seen
}

func TestApplySlotsKeepsWhatItDoesNotName(t *testing.T) {
	w := RunnerWrite(runnerNamed(1, "workstation"))
	set, err := ParseSlots([]string{"claude=3", "opencode=1,antigravity=0"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := ApplySlots(&w, set); err != nil {
		t.Fatalf("apply: %v", err)
	}
	got := map[gen.AgentType]int{}
	for _, c := range w.Capacity {
		got[c.AgentType] = c.Slots
	}
	want := map[gen.AgentType]int{gen.Claude: 3, gen.Codex: 1, gen.Opencode: 1, gen.Antigravity: 0}
	if len(got) != len(want) {
		t.Fatalf("capacity = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d, want %d", k, got[k], v)
		}
	}
}

func TestParseSlotsRefusesWhatIsWrong(t *testing.T) {
	for _, bad := range []string{
		"claude", "claude=", "claude=x", "claude=51", "claude=-1", "gpt=1", "=2", "claude=1,claude=2",
		"codex:=1", "codex:a=1,codex:a=2", "codex=1,codex:a=1", "codex:a=1,codex=1",
	} {
		if _, err := ParseSlots([]string{bad}); err == nil {
			t.Errorf("%q passed", bad)
		}
	}
	if _, err := ParseSlots([]string{"claude=0", "codex=50", "opencode:a=1,opencode:b=2"}); err != nil {
		t.Errorf("the bounds: %v", err)
	}
}

func TestRunnerMetricsCarriesTheRange(t *testing.T) {
	var query string
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Path + "?" + r.URL.RawQuery
		_ = json.NewEncoder(w).Encode(gen.RunnerMetricsSeries{Range: "7d", Points: []gen.RunnerMetricsPoint{{At: runnerAt}}})
	})
	got, err := c.RunnerMetrics(t.Context(), id(1), "7d")
	if err != nil || len(got.Points) != 1 {
		t.Fatalf("metrics: %v, %v", got, err)
	}
	if query != "/v1/runners/"+id(1).String()+"/metrics?range=7d" {
		t.Errorf("query = %s", query)
	}
	if _, err := ParseMetricsRange("2d"); err == nil || !strings.Contains(err.Error(), "1h, 24h, 7d") {
		t.Errorf("range: %v", err)
	}
	if r, err := ParseMetricsRange(""); err != nil || r != "24h" {
		t.Errorf("default = %q, %v", r, err)
	}
}

func TestCheckRunnerSignInSurfacesTheProblem(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/sign-in-check") {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(gen.Problem{Type: "about:blank", Title: "The runner is not connected", Status: 409, Code: gen.Conflict})
	})
	err := c.CheckRunnerSignIn(t.Context(), id(1))
	if err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Errorf("err = %v", err)
	}
}

func TestSignInHintAsksForNothingWhileTheRunnerChecks(t *testing.T) {
	command := "claude auth login"
	r := gen.ProviderAccountRunner{SignInCommand: &command, SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedOut}}
	r.SignIn.Reason = ptr("incomplete_credentials")
	if !strings.Contains(SignInText(r.SignIn), "incomplete Codex credentials") {
		t.Error("missing reason")
	}
	if got := SignInHint(r); got != command {
		t.Errorf("signed out: %q", got)
	}
	r.SignIn.Checking = true
	if got := SignInHint(r); got != "" {
		t.Errorf("checking: %q", got)
	}
}

func TestTokenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runner.token")
	f, err := OpenTokenFile(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := OpenTokenFile(path); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Errorf("a second open: %v", err)
	}
	if err := f.Write("wkr_secret"); err != nil {
		t.Fatalf("write: %v", err)
	}
	raw, _ := os.ReadFile(path) //nolint:gosec // A path of the test.
	info, _ := os.Stat(path)
	if string(raw) != "wkr_secret\n" || info.Mode().Perm() != 0o600 {
		t.Errorf("file = %q, mode %v", raw, info.Mode())
	}
	if _, err := OpenTokenFile(""); err == nil {
		t.Error("an empty path passed")
	}
	if _, err := OpenTokenFile(filepath.Join(dir, "missing", "x")); err == nil {
		t.Error("a missing folder passed")
	}
	g, _ := OpenTokenFile(filepath.Join(dir, "other"))
	g.Discard()
	if _, err := os.Stat(filepath.Join(dir, "other")); err == nil {
		t.Error("Discard left the file")
	}
}

func TestTokenFileWriteErrorNamesTheLossAndNotTheToken(t *testing.T) {
	f, err := OpenTokenFile(filepath.Join(t.TempDir(), "t"))
	if err != nil {
		t.Fatal(err)
	}
	_ = f.f.Close() // The write now fails.
	err = f.Write("wkr_secret")
	if err == nil || !strings.Contains(err.Error(), "rotate-token") || strings.Contains(err.Error(), "wkr_secret") {
		t.Errorf("err = %v", err)
	}
}

func TestRunningSlotsCountsStartingAndRunningRuns(t *testing.T) {
	s := func(runner uuid.UUID, states ...gen.RunState) gen.Session {
		out := gen.Session{RunnerId: runner}
		for _, st := range states {
			out.Runs = append(out.Runs, gen.Run{State: st})
		}
		return out
	}
	got := RunningSlots([]gen.Session{s(id(1), gen.RunStateRunning, gen.RunStateFailed), s(id(1), gen.RunStateStarting), s(id(2), gen.RunStateSucceeded)})
	if got[id(1)] != 2 || got[id(2)] != 0 {
		t.Errorf("slots = %v", got)
	}
}

func ptr[T any](v T) *T { return &v }
