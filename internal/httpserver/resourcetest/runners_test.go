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
// for the types that are off. Such a type needs no account of its family.
func TestRunnerCapacitiesWithoutSlotsAreOff(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	capacity := func(codex int) []map[string]any {
		return []map[string]any{
			{"agent_type": "claude", "slots": 2},
			{"agent_type": "codex", "slots": codex},
			{"agent_type": "opencode", "slots": 0},
			{"agent_type": "antigravity", "slots": 0},
		}
	}

	t.Run("types with 0 slots are stored and not checked", func(t *testing.T) {
		body := runnerBody("form")
		body["account"] = "work"
		body["capacity"] = capacity(0)
		created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", body), http.StatusCreated)
		if created.Token == "" || len(created.Runner.Capacity) != 4 {
			t.Fatalf("created = %+v", created)
		}
		got := map[gen.AgentType]int{}
		for _, c := range created.Runner.Capacity {
			got[c.AgentType] = c.Slots
		}
		want := map[gen.AgentType]int{"claude": 2, "codex": 0, "opencode": 0, "antigravity": 0}
		if !maps.Equal(got, want) {
			t.Errorf("slots = %v, want %v", got, want)
		}
	})
	t.Run("a type with slots of another family than the account of the runner gets an account of its own", func(t *testing.T) {
		body := runnerBody("form-codex")
		body["account"] = "work"
		body["capacity"] = capacity(1)
		created := decode[gen.RunnerWithToken](t, e.do(http.MethodPost, "/runners", body), http.StatusCreated)
		got := map[gen.AgentType]string{}
		for _, c := range created.Runner.Capacity {
			got[c.AgentType] = c.Account
		}
		if got[gen.Claude] != "work" || got[gen.Codex] != "work-codex" {
			t.Errorf("accounts = %v, want work for Claude Code and work-codex for Codex", got)
		}
	})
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
