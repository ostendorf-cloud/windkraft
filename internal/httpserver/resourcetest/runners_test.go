// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"bytes"
	"crypto/sha256"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/token"
)

func runnerBody(name string) map[string]any {
	return map[string]any{
		"name": name, "account": "personal", "enabled": true, "read_access": true,
		"capacity": []map[string]any{{"agent_type": "claude", "slots": 2}},
	}
}

func (e *env) storedHash(id uuid.UUID) []byte {
	e.t.Helper()
	var hash []byte
	if err := e.pool.QueryRow(e.t.Context(), "SELECT token_hash FROM runners WHERE id = $1", id).Scan(&hash); err != nil {
		e.t.Fatalf("read token hash: %v", err)
	}
	return hash
}

func TestRunnerLifecycleAndToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", runnerBody("workstation")), http.StatusCreated)
	if created.Runner.Connected || !created.Runner.Enabled || !created.Runner.ReadAccess || len(created.Runner.Capacity) != 1 || created.Runner.Capacity[0].Slots != 2 {
		t.Errorf("runner = %+v", created.Runner)
	}
	if !strings.HasPrefix(created.Token, token.Prefix) || len(created.Token) < 40 {
		t.Errorf("token = %q", created.Token)
	}

	// Only the hash is stored, and it matches the token in constant time.
	hash := e.storedHash(created.Runner.Id)
	sum := sha256.Sum256([]byte(created.Token))
	if !bytes.Equal(hash, sum[:]) || bytes.Contains(hash, []byte(created.Token)) || !token.Equal(created.Token, hash) {
		t.Error("the stored value is not the hash of the token")
	}
	var leaked int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM runners WHERE name LIKE $1 OR account LIKE $1", "%"+created.Token+"%").Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("token in a column: %d, %v", leaked, err)
	}
	if strings.Contains(e.logs.String(), created.Token) {
		t.Error("the token is in the log")
	}

	// A read never returns the token.
	rec := e.do(http.MethodGet, "/runners/"+created.Runner.Id.String(), nil)
	if strings.Contains(rec.Body.String(), "token") {
		t.Errorf("get shows a token: %s", rec.Body.String())
	}
	got := decode[gen.Runner](t, rec, http.StatusOK)
	if got.Name != "workstation" {
		t.Errorf("get = %+v", got)
	}

	body := runnerBody("renamed")
	body["enabled"] = false
	body["read_access"] = false
	body["capacity"] = []map[string]any{{"agent_type": "claude", "slots": 5}}
	replaced := decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+created.Runner.Id.String(), body), http.StatusOK)
	if replaced.Name != "renamed" || replaced.Enabled || replaced.ReadAccess || replaced.Capacity[0].Slots != 5 {
		t.Errorf("replaced = %+v", replaced)
	}
	if !bytes.Equal(e.storedHash(created.Runner.Id), hash) {
		t.Error("replace changed the token")
	}

	rotated := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners/"+created.Runner.Id.String()+"/rotate-token", nil), http.StatusOK)
	newHash := e.storedHash(created.Runner.Id)
	if rotated.Token == created.Token || token.Equal(created.Token, newHash) || !token.Equal(rotated.Token, newHash) {
		t.Error("the old token still matches or the new one does not")
	}
	if strings.Contains(e.logs.String(), rotated.Token) {
		t.Error("the new token is in the log")
	}
}

func TestRunnerErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", runnerBody("one")), http.StatusCreated)

	t.Run("two capacities for one agent type", func(t *testing.T) {
		body := runnerBody("x")
		body["capacity"] = []map[string]any{{"agent_type": "claude", "slots": 1}, {"agent_type": "claude", "slots": 2}}
		p := expectProblem(t, e.do(http.MethodPost, "/runners", body), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "capacity[1].agent_type", gen.NotUnique)
	})
	t.Run("too many slots", func(t *testing.T) {
		body := runnerBody("x")
		body["capacity"] = []map[string]any{{"agent_type": "claude", "slots": 51}}
		p := expectProblem(t, e.do(http.MethodPut, "/runners/"+created.Runner.Id.String(), body), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "capacity[0].slots", gen.OutOfRange)
	})
	t.Run("bad account", func(t *testing.T) {
		body := runnerBody("x")
		body["account"] = "Not Valid"
		p := expectProblem(t, e.do(http.MethodPost, "/runners", body), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "account", gen.InvalidFormat)
	})
	t.Run("not found", func(t *testing.T) {
		id := uuid.NewString()
		expectProblem(t, e.do(http.MethodGet, "/runners/"+id, nil), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodPut, "/runners/"+id, runnerBody("x")), http.StatusNotFound, gen.NotFound)
		expectProblem(t, e.do(http.MethodPost, "/runners/"+id+"/rotate-token", nil), http.StatusNotFound, gen.NotFound)
	})
}

// The form sends every agent type with the account of the runner, and 0 slots
// for the types that are off. Such a type is not stored, so no account lists it.
func TestRunnerCapacitiesWithoutSlotsAreNotStored(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	body := func(name string, codex, opencode int) map[string]any {
		b := runnerBody(name)
		b["account"] = "work"
		b["capacity"] = []map[string]any{
			{"agent_type": "claude", "slots": 2},
			{"agent_type": "codex", "slots": codex},
			{"agent_type": "opencode", "slots": opencode},
			{"agent_type": "antigravity", "slots": 0},
		}
		return b
	}
	accounts := func(r gen.Runner) map[gen.AgentType]string {
		got := map[gen.AgentType]string{}
		for _, c := range r.Capacity {
			got[c.AgentType] = c.Account
		}
		return got
	}
	// listed are the "account program" pairs under which the accounts list the runner.
	listed := func(id uuid.UUID) []string {
		var out []string
		for _, a := range decode[gen.ProviderAccountList](t, e.do(http.MethodGet, "/provider-accounts", nil), http.StatusOK).Items {
			for _, r := range a.Runners {
				if r.RunnerId == id {
					out = append(out, a.Name+" "+string(r.AgentType))
				}
			}
		}
		return out
	}
	put := func(id uuid.UUID, b map[string]any) gen.Runner {
		return decode[gen.Runner](t, e.do(http.MethodPut, "/runners/"+id.String(), b), http.StatusOK)
	}

	created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", body("form", 0, 0)), http.StatusCreated).Runner
	if got := accounts(created); !maps.Equal(got, map[gen.AgentType]string{gen.Claude: "work"}) {
		t.Fatalf("capacities = %v, want only Claude Code", got)
	}
	if got := listed(created.Id); !slices.Equal(got, []string{"work claude"}) {
		t.Errorf("listed = %v", got)
	}

	raised := put(created.Id, body("form", 1, 1))
	want := map[gen.AgentType]string{gen.Claude: "work", gen.Codex: "work-codex", gen.Opencode: "work-opencode"}
	if got := accounts(raised); !maps.Equal(got, want) {
		t.Errorf("accounts = %v, want %v", got, want)
	}
	// A capacity that is there stays with 0 slots and keeps its account.
	if got := accounts(put(created.Id, body("form", 0, 0))); !maps.Equal(got, want) {
		t.Errorf("accounts with 0 slots = %v, want %v", got, want)
	}

	// A row from before, under the account of another program or without a row, is repaired by the next write.
	e.exec("UPDATE runner_capacities SET account = 'work' WHERE runner_id = $1 AND agent_type = 'codex'", created.Id)
	e.exec("UPDATE runner_capacities SET account = 'gone' WHERE runner_id = $1 AND agent_type = 'opencode'", created.Id)
	repaired := put(created.Id, body("form", 1, 0))
	want = map[gen.AgentType]string{gen.Claude: "work", gen.Codex: "work-codex"}
	if got := accounts(repaired); !maps.Equal(got, want) {
		t.Errorf("accounts after the repair = %v, want %v", got, want)
	}
	if got := listed(created.Id); !slices.Equal(got, []string{"work claude", "work-codex codex"}) {
		t.Errorf("listed = %v", got)
	}
}

func TestRunnerPagination(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, n := range []string{"e", "b", "d", "a", "c"} {
		decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", runnerBody(n)), http.StatusCreated)
	}
	count, names := pages(t, e, "/runners", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.RunnerList](t, rec, http.StatusOK)
		out := make([]string, 0, len(list.Items))
		for _, r := range list.Items {
			out = append(out, r.Name)
		}
		return out, list.NextCursor
	})
	if count != 3 || !slices.Equal(names, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("pages = %d, names = %v", count, names)
	}
}

func TestTokenAnswersAreNotCached(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	rec := e.do(http.MethodPost, "/runners", runnerBody("one"))
	created := decode[gen.RunnerWithToken](t, rec, http.StatusCreated)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("create: Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	rec = e.do(http.MethodPost, "/runners/"+created.Runner.Id.String()+"/rotate-token", nil)
	decode[gen.RunnerWithToken](t, rec, http.StatusOK)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("rotate: Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}
