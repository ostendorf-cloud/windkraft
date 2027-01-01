// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

var (
	hetznerRunnerID = uuid.MustParse("0192f0a0-0000-7000-8000-000000000a01")
	laptopRunnerID  = uuid.MustParse("0192f0a0-0000-7000-8000-000000000a02")
)

func runnerRow(id uuid.UUID, name string) gen.ProviderAccountRunner {
	cmd := "claude auth login"
	return gen.ProviderAccountRunner{
		RunnerId: id, RunnerName: name, AgentType: gen.Claude, Slots: 1, SignInCommand: &cmd,
		SignIn: gen.RunnerSignIn{State: gen.RunnerSignInStateSignedOut},
	}
}

// providersFake answers the provider account and runner calls on top of the fake server.
func providersFake(t *testing.T) (*fakeServer, *httptest.Server) {
	t.Helper()
	f, srv := newFake(t)
	left, reset := 62, created
	unavailable := gen.ProviderLimitUnavailableNotReported
	account := gen.ProviderAccount{
		Name: "simon-max", Family: gen.Anthropic, Provider: gen.Claude, Billing: gen.ProviderBillingSubscription, ReservePercent: 20,
		Limits: []gen.ProviderLimit{
			{Window: "five_hour", LeftPercent: &left, ResetsAt: &reset, ObservedAt: created},
			{Window: "week", ObservedAt: created, Unavailable: &unavailable},
		},
		Usage:   gen.ProviderAccountUsage{TodayTokens: 1_200_000, WeekTokens: 900},
		Runners: []gen.ProviderAccountRunner{runnerRow(hetznerRunnerID, "hetzner-1")},
	}
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			if v != nil {
				_ = json.NewEncoder(w).Encode(v)
			}
		}
		switch p := r.URL.Path; {
		case p == "/v1/runners":
			reply(200, gen.RunnerList{Items: []gen.Runner{{Id: hetznerRunnerID, Name: "hetzner-1"}, {Id: laptopRunnerID, Name: "laptop"}}})
		case p == "/v1/provider-accounts" && r.Method == http.MethodGet:
			reply(200, gen.ProviderAccountList{Items: []gen.ProviderAccount{account}})
		case p == "/v1/provider-accounts" && r.Method == http.MethodPost:
			reply(201, account)
		case strings.Contains(p, "/runners/"):
			if r.Method == http.MethodDelete {
				reply(204, nil)
				return true
			}
			if strings.HasSuffix(p, laptopRunnerID.String()) {
				reply(200, runnerRow(laptopRunnerID, "laptop"))
				return true
			}
			writeProblem(w, http.StatusConflict, gen.InvalidState, "The runner has an account already")
		case strings.HasPrefix(p, "/v1/provider-accounts/") && r.Method == http.MethodPatch:
			reply(200, account)
		case strings.HasPrefix(p, "/v1/provider-accounts/") && r.Method == http.MethodDelete:
			reply(204, nil)
		default:
			return false
		}
		return true
	}
	return f, srv
}

func TestProvidersList(t *testing.T) {
	t.Parallel()
	_, srv := providersFake(t)
	r := run(t, envFor(srv), "", "providers", "list")
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.errOut)
	}
	for _, want := range []string{"simon-max", "claude", "five_hour 62% (resets", "week n/a (not_reported)", "1.2M", "hetzner-1 (signed_out)", `sign in simon-max on hetzner-1: run "claude auth login"`} {
		if !strings.Contains(r.out, want) {
			t.Errorf("output lacks %q:\n%s", want, r.out)
		}
	}
	j := run(t, envFor(srv), "", "providers", "list", "--output", "json")
	var got []gen.ProviderAccount
	if j.code != 0 || json.Unmarshal([]byte(j.out), &got) != nil || len(got) != 1 || got[0].Name != "simon-max" {
		t.Errorf("json = %d %q", j.code, j.out)
	}
}

func TestProvidersAddPutsTheAccountOnRunners(t *testing.T) {
	t.Parallel()
	f, srv := providersFake(t)
	r := run(t, envFor(srv), "", "providers", "add", "simon-max", "--provider", "claude", "--kind", "subscription", "--reserve", "30", "--runner", "laptop")
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.errOut)
	}
	var posted *http.Request
	var attached bool
	for i, req := range f.requests {
		if req.Method == http.MethodPost && req.URL.Path == "/v1/provider-accounts" {
			posted = req
			var in gen.ProviderAccountWrite
			_ = json.Unmarshal([]byte(f.bodies[i]), &in)
			if in.Name != "simon-max" || in.Family != gen.Anthropic || in.Billing != gen.ProviderBillingSubscription || in.ReservePercent != 30 {
				t.Errorf("body = %s", f.bodies[i])
			}
		}
		if req.Method == http.MethodPut && req.URL.Path == "/v1/provider-accounts/simon-max/runners/"+laptopRunnerID.String() {
			attached = true
		}
	}
	if posted == nil || !attached {
		t.Fatalf("posted %v, attached %v", posted != nil, attached)
	}
	if !strings.Contains(r.out, "on runner laptop: signed_out") || !strings.Contains(r.out, "claude auth login") {
		t.Errorf("output = %q", r.out)
	}
}

func TestProvidersAddChecksTheFlagsAndTheRunnerFirst(t *testing.T) {
	t.Parallel()
	f, srv := providersFake(t)
	for _, args := range [][]string{
		{"providers", "add", "x", "--provider", "gpt"},
		{"providers", "add", "x", "--provider", "codex", "--kind", "free"},
		{"providers", "add", "x"},
	} {
		if r := run(t, envFor(srv), "", args...); r.code != exitUsage {
			t.Errorf("%v = %d %q", args, r.code, r.errOut)
		}
	}
	if r := run(t, envFor(srv), "", "providers", "add", "x", "--provider", "codex", "--runner", "nope"); r.code != exitFailed || !strings.Contains(r.errOut, `no runner named "nope"`) {
		t.Errorf("unknown runner = %d %q", r.code, r.errOut)
	}
	for _, req := range f.requests {
		if req.Method == http.MethodPost {
			t.Errorf("an account was posted: %s", req.URL.Path)
		}
	}
}

func TestProvidersEditSendsOnlyWhatIsGiven(t *testing.T) {
	t.Parallel()
	f, srv := providersFake(t)
	if r := run(t, envFor(srv), "", "providers", "edit", "simon-max"); r.code != exitUsage {
		t.Errorf("edit without a field = %d", r.code)
	}
	r := run(t, envFor(srv), "", "providers", "edit", "simon-max", "--reserve", "0", "--public-projects=false")
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.errOut)
	}
	if f.last().Method != http.MethodPatch || f.lastBody() != `{"public_projects":false,"reserve_percent":0}` {
		t.Errorf("request = %s %s", f.last().Method, f.lastBody())
	}
}

func TestProvidersEditRenames(t *testing.T) {
	t.Parallel()
	f, srv := providersFake(t)
	// The fake answers with the account simon-max, so the old name is another one.
	r := run(t, envFor(srv), "", "providers", "edit", "simon", "--name", "simon-max", "--reserve", "10")
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.errOut)
	}
	if f.last().URL.Path != "/v1/provider-accounts/simon" || f.lastBody() != `{"name":"simon-max","reserve_percent":10}` {
		t.Errorf("request = %s %s", f.last().URL.Path, f.lastBody())
	}
	if r.out != "renamed account simon to simon-max\n" {
		t.Errorf("output = %q", r.out)
	}
	answer := f.answer
	f.answer = func(w http.ResponseWriter, req *http.Request) bool {
		if req.Method != http.MethodPatch {
			return answer(w, req)
		}
		writeProblem(w, http.StatusUnprocessableEntity, gen.ValidationFailed, "name_in_history")
		return true
	}
	if r := run(t, envFor(srv), "", "providers", "edit", "simon", "--name", "old"); r.code != exitFailed || !strings.Contains(r.errOut, "name_in_history") || r.out != "" {
		t.Errorf("refused = %d %q %q", r.code, r.out, r.errOut)
	}
}

func TestProvidersRemoveAttachDetach(t *testing.T) {
	t.Parallel()
	f, srv := providersFake(t)
	if r := run(t, envFor(srv), "", "providers", "remove", "simon-max"); r.code != 0 || f.last().Method != http.MethodDelete || f.last().URL.Path != "/v1/provider-accounts/simon-max" || f.last().URL.RawQuery != "" {
		t.Errorf("remove = %d %q, last %s", r.code, r.errOut, f.last().URL)
	}
	if r := run(t, envFor(srv), "", "providers", "remove", "simon-max", "--detach"); r.code != 0 || f.last().URL.Path != "/v1/provider-accounts/simon-max" || f.last().URL.RawQuery != "detach=true" {
		t.Errorf("remove --detach = %d %q, last %s", r.code, r.errOut, f.last().URL)
	}
	if r := run(t, envFor(srv), "", "providers", "attach", "simon-max", "laptop", "--replace"); r.code != 0 || f.last().URL.RawQuery != "replace=true" {
		t.Errorf("attach = %d %q, query %q", r.code, r.errOut, f.last().URL.RawQuery)
	}
	if r := run(t, envFor(srv), "", "providers", "attach", "simon-max", "hetzner-1"); r.code != exitFailed || !strings.Contains(r.errOut, string(gen.InvalidState)) {
		t.Errorf("attach over another account = %d %q", r.code, r.errOut)
	}
	if r := run(t, envFor(srv), "", "providers", "detach", "simon-max", "laptop"); r.code != 0 || f.last().Method != http.MethodDelete || f.last().URL.Path != "/v1/provider-accounts/simon-max/runners/"+laptopRunnerID.String() {
		t.Errorf("detach = %d %q", r.code, r.errOut)
	}
}

// While the runner checks, the stored state is an old one: the commands say so and ask for no sign-in.
func TestProvidersSayCheckingWhileTheRunnerChecks(t *testing.T) {
	t.Parallel()
	f, srv := providersFake(t)
	answer := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPut || !strings.Contains(r.URL.Path, "/runners/") {
			return answer(w, r)
		}
		row := runnerRow(laptopRunnerID, "laptop")
		row.SignIn.Checking = true
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(row)
		return true
	}
	for _, args := range [][]string{
		{"providers", "attach", "simon-max", "laptop"},
		{"providers", "add", "simon-max", "--provider", "claude", "--runner", "laptop"},
	} {
		r := run(t, envFor(srv), "", args...)
		if r.code != 0 {
			t.Fatalf("%v: code %d: %s", args, r.code, r.errOut)
		}
		for _, want := range []string{"laptop: checking", "windkraft runners check-sign-in " + laptopRunnerID.String()} {
			if !strings.Contains(r.out, want) {
				t.Errorf("%v: output lacks %q:\n%s", args, want, r.out)
			}
		}
		if strings.Contains(r.out, "claude auth login") {
			t.Errorf("%v: output names the command:\n%s", args, r.out)
		}
	}
}

func TestProvidersListAnAccountWithOnlyAWeeklyLimit(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	left, reset := 59, created
	account := gen.ProviderAccount{
		Name: "weekly-only", Family: gen.Anthropic, Provider: gen.Claude, Billing: gen.ProviderBillingSubscription, ReservePercent: 20,
		Limits:  []gen.ProviderLimit{{Window: "week", LeftPercent: &left, ResetsAt: &reset, ObservedAt: created}},
		Runners: []gen.ProviderAccountRunner{},
	}
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/provider-accounts" || r.Method != http.MethodGet {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(gen.ProviderAccountList{Items: []gen.ProviderAccount{account}})
		return true
	}
	r := run(t, envFor(srv), "", "providers", "list")
	if r.code != 0 {
		t.Fatalf("code %d: %s", r.code, r.errOut)
	}
	if !strings.Contains(r.out, "weekly-only") || !strings.Contains(r.out, "week 59% (resets") {
		t.Errorf("output lacks the weekly limit:\n%s", r.out)
	}
	if strings.Contains(r.out, "five_hour") || strings.Contains(r.out, "n/a") {
		t.Errorf("output names a window the account did not report:\n%s", r.out)
	}
}

func TestProvidersListNamesAMissingProgram(t *testing.T) {
	t.Parallel()
	f, srv := providersFake(t)
	row := runnerRow(hetznerRunnerID, "hetzner-1")
	row.SignIn = gen.RunnerSignIn{State: gen.RunnerSignInStateUnknown, Reason: ptr(string(gen.ProgramMissing))}
	next := f.answer
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/provider-accounts" {
			return next(w, r)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(gen.ProviderAccountList{Items: []gen.ProviderAccount{{Name: "simon-max", Provider: gen.Claude, Limits: []gen.ProviderLimit{}, Runners: []gen.ProviderAccountRunner{row}}}})
		return true
	}
	res := run(t, envFor(srv), "", "providers", "list")
	if res.code != 0 || !strings.Contains(res.out, "hetzner-1 (claude program_missing (install the program on the runner))") || strings.Contains(res.out, "claude auth login") {
		t.Errorf("code %d: %s\n%s", res.code, res.errOut, res.out)
	}
	js := run(t, envFor(srv), "", "providers", "list", "-o", "json")
	var got []gen.ProviderAccount
	if err := json.Unmarshal([]byte(js.out), &got); err != nil || len(got) != 1 || *got[0].Runners[0].SignIn.Reason != "program_missing" {
		t.Errorf("json = %s, %v", js.out, err)
	}
}
