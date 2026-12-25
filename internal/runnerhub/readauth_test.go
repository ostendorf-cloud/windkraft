// SPDX-License-Identifier: Elastic-2.0

package runnerhub_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/token"
)

// readTokenOf gives a run a read token and returns it.
func (e *env) readTokenOf(run uuid.UUID) string {
	e.t.Helper()
	tok, hash, err := token.GenerateRead()
	if err != nil {
		e.t.Fatalf("token: %v", err)
	}
	e.exec(`UPDATE runs SET read_token_hash = $2 WHERE id = $1`, run, hash)
	return tok
}

// readStatus sends a request with a bearer token and returns the status.
func (e *env) readStatus(method, path, tok string) int {
	e.t.Helper()
	req, err := http.NewRequestWithContext(e.t.Context(), method, e.srv.URL+path, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Origin", webOrigin)
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestReadTokenOfALiveRunReadsTheAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := e.seedRun(e.runnerID, "running")
	tok := e.readTokenOf(run.RunID)

	if got := e.readStatus(http.MethodGet, "/v1/tasks", tok); got != http.StatusOK {
		t.Errorf("GET /v1/tasks = %d, want 200", got)
	}
	if got := e.readStatus(http.MethodGet, "/v1/tasks/"+run.TaskID.String(), tok); got != http.StatusOK {
		t.Errorf("GET task = %d, want 200", got)
	}
	if got := e.readStatus(http.MethodGet, "/v1/tasks/"+run.TaskID.String()+"/comments", tok); got != http.StatusOK {
		t.Errorf("GET comments = %d, want 200", got)
	}
	if got := e.readStatus(http.MethodGet, "/v1/sessions/"+run.SessionID.String(), tok); got != http.StatusOK {
		t.Errorf("GET session = %d, want 200", got)
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/v1/tasks/" + run.TaskID.String() + "/comments"},
		{http.MethodDelete, "/v1/tasks/" + run.TaskID.String()},
		{http.MethodGet, "/v1/me"},
		{http.MethodGet, "/v1/settings"},
		{http.MethodGet, "/v1/events"},
		{http.MethodGet, "/v1/runs/" + run.RunID.String() + "/terminal"},
		{http.MethodGet, "/v1/runs/" + run.RunID.String() + "/recording"},
	} {
		if got := e.readStatus(c.method, c.path, tok); got != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", c.method, c.path, got)
		}
	}
	if got := e.readStatus(http.MethodGet, "/v1/runner/connect", tok); got != http.StatusUnauthorized {
		t.Errorf("runner connection with a read token = %d, want 401", got)
	}
}

func TestReadTokenIsRefusedWhenItDoesNotCount(t *testing.T) {
	t.Parallel()

	for name, prepare := range map[string]func(e *env, run uuid.UUID, runner uuid.UUID){
		"the run ended": func(e *env, run, _ uuid.UUID) {
			e.exec(`UPDATE runs SET state = 'succeeded', ended_at = now() WHERE id = $1`, run)
		},
		"the runner has no read access": func(e *env, _, runner uuid.UUID) {
			e.exec(`UPDATE runners SET read_access = false WHERE id = $1`, runner)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			run := e.seedRun(e.runnerID, "running")
			tok := e.readTokenOf(run.RunID)
			if got := e.readStatus(http.MethodGet, "/v1/tasks", tok); got != http.StatusOK {
				t.Fatalf("before: GET /v1/tasks = %d, want 200", got)
			}
			prepare(e, run.RunID, e.runnerID)
			if got := e.readStatus(http.MethodGet, "/v1/tasks", tok); got != http.StatusUnauthorized {
				t.Errorf("after: GET /v1/tasks = %d, want 401", got)
			}
		})
	}
}

func TestReadTokenWorksWhileTheRunnerIsPaused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := e.seedRun(e.runnerID, "running")
	tok := e.readTokenOf(run.RunID)

	e.exec(`UPDATE runners SET enabled = false WHERE id = $1`, e.runnerID)
	if got := e.readStatus(http.MethodGet, "/v1/tasks", tok); got != http.StatusOK {
		t.Errorf("paused runner: GET /v1/tasks = %d, want 200", got)
	}
	e.exec(`UPDATE runners SET read_access = false WHERE id = $1`, e.runnerID)
	if got := e.readStatus(http.MethodGet, "/v1/tasks", tok); got != http.StatusUnauthorized {
		t.Errorf("no read access: GET /v1/tasks = %d, want 401", got)
	}
}

func TestReadTokenOfAStartingRunWorks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := e.seedRun(e.runnerID, "starting")
	if got := e.readStatus(http.MethodGet, "/v1/tasks", e.readTokenOf(run.RunID)); got != http.StatusOK {
		t.Errorf("GET /v1/tasks = %d, want 200", got)
	}
}

func TestRunnerTokenDoesNotReadTheAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if got := e.readStatus(http.MethodGet, "/v1/tasks", e.token); got != http.StatusUnauthorized {
		t.Errorf("runner token on GET /v1/tasks = %d, want 401", got)
	}
}

func TestUnknownReadTokensCountAgainstTheRateLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	run := e.seedRun(e.runnerID, "running")
	good := e.readTokenOf(run.RunID)
	bad, _, err := token.GenerateRead()
	if err != nil {
		t.Fatal(err)
	}
	var last int
	for range 12 {
		last = e.readStatus(http.MethodGet, "/v1/tasks", bad)
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("after many failures: status = %d, want 429", last)
	}
	// The address is blocked, also for a good token.
	if got := e.readStatus(http.MethodGet, "/v1/tasks", good); got != http.StatusTooManyRequests {
		t.Errorf("good token from a blocked address = %d, want 429", got)
	}
}

func TestTwoRunsHaveTheirOwnReadTokens(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.seedRun(e.runnerID, "running")
	b := e.seedRun(e.runnerID, "running")
	tokA, tokB := e.readTokenOf(a.RunID), e.readTokenOf(b.RunID)
	e.exec(`UPDATE runs SET state = 'failed', failure = 'exit_code', ended_at = now() WHERE id = $1`, a.RunID)
	if got := e.readStatus(http.MethodGet, "/v1/tasks", tokA); got != http.StatusUnauthorized {
		t.Errorf("token of the ended run = %d, want 401", got)
	}
	if got := e.readStatus(http.MethodGet, "/v1/tasks", tokB); got != http.StatusOK {
		t.Errorf("token of the live run = %d, want 200", got)
	}
}
