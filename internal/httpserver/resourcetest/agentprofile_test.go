// SPDX-License-Identifier: Elastic-2.0

package resourcetest

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func profileBody(name string) map[string]any {
	return map[string]any{"name": name, "agent_type": "claude", "model": "opus", "arguments": []string{"--verbose"}}
}

func TestAgentProfileLifecycle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	created := decode[gen.AgentProfile](t, e.do(http.MethodPost, "/agent-profiles", profileBody("fast")), http.StatusCreated)
	if created.Name != "fast" || created.Model != "opus" || created.AgentType != gen.Claude || len(created.Arguments) != 1 {
		t.Errorf("created = %+v", created)
	}

	got := decode[gen.AgentProfile](t, e.do(http.MethodGet, "/agent-profiles/"+created.Id.String(), nil), http.StatusOK)
	if got.Id != created.Id {
		t.Errorf("get = %+v", got)
	}

	body := profileBody("fast")
	body["model"] = "sonnet"
	body["arguments"] = []string{}
	replaced := decode[gen.AgentProfile](t, e.do(http.MethodPut, "/agent-profiles/"+created.Id.String(), body), http.StatusOK)
	if replaced.Model != "sonnet" || len(replaced.Arguments) != 0 || !replaced.UpdatedAt.After(created.UpdatedAt) {
		t.Errorf("replaced = %+v", replaced)
	}
}

func TestAgentProfileWithoutArgumentsHasAnEmptyList(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	rec := e.do(http.MethodPost, "/agent-profiles", map[string]any{"name": "plain", "agent_type": "claude", "model": "m"})
	if got := decode[gen.AgentProfile](t, rec, http.StatusCreated); got.Arguments == nil || len(got.Arguments) != 0 {
		t.Errorf("arguments = %#v", got.Arguments)
	}
}

func TestAgentProfileOfEveryAgentType(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	for _, agentType := range []gen.AgentType{gen.Claude, gen.Codex, gen.Opencode} {
		body := map[string]any{"name": "profile-" + string(agentType), "agent_type": agentType, "model": "m"}
		if got := decode[gen.AgentProfile](t, e.do(http.MethodPost, "/agent-profiles", body), http.StatusCreated); got.AgentType != agentType {
			t.Errorf("agent type = %q, want %q", got.AgentType, agentType)
		}
	}
}

func TestAgentProfileErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := decode[gen.AgentProfile](t, e.do(http.MethodPost, "/agent-profiles", profileBody("first")), http.StatusCreated)
	second := decode[gen.AgentProfile](t, e.do(http.MethodPost, "/agent-profiles", profileBody("second")), http.StatusCreated)

	t.Run("name in use on create", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/agent-profiles", profileBody("first")), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "name", gen.NotUnique)
	})
	t.Run("name in use on replace", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPut, "/agent-profiles/"+second.Id.String(), profileBody("first")), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "name", gen.NotUnique)
	})
	t.Run("invalid name", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/agent-profiles", profileBody("Not Valid")), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "name", gen.InvalidFormat)
	})
	t.Run("missing model", func(t *testing.T) {
		p := expectProblem(t, e.do(http.MethodPost, "/agent-profiles", map[string]any{"name": "x", "agent_type": "claude"}), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "model", gen.Required)
	})
	t.Run("unknown agent type", func(t *testing.T) {
		body := profileBody("x")
		body["agent_type"] = "other"
		p := expectProblem(t, e.do(http.MethodPost, "/agent-profiles", body), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "agent_type", gen.InvalidFormat)
	})
	t.Run("get unknown", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodGet, "/agent-profiles/"+uuid.NewString(), nil), http.StatusNotFound, gen.NotFound)
	})
	t.Run("replace unknown", func(t *testing.T) {
		expectProblem(t, e.do(http.MethodPut, "/agent-profiles/"+uuid.NewString(), profileBody("x")), http.StatusNotFound, gen.NotFound)
	})
	t.Run("rename while a workflow names it", func(t *testing.T) {
		e.workflow("w", "first", "a")
		p := expectProblem(t, e.do(http.MethodPut, "/agent-profiles/"+first.Id.String(), profileBody("renamed")), http.StatusBadRequest, gen.ValidationFailed)
		expectField(t, p, "name", gen.InUse)
		// Changing the model is fine, only the name is tied.
		body := profileBody("first")
		body["model"] = "haiku"
		decode[gen.AgentProfile](t, e.do(http.MethodPut, "/agent-profiles/"+first.Id.String(), body), http.StatusOK)
	})
}

func TestAgentProfilePagination(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, n := range []string{"e", "b", "d", "a", "c"} {
		e.profile(n)
	}

	count, names := pages(t, e, "/agent-profiles", func(rec *httptest.ResponseRecorder) ([]string, *string) {
		list := decode[gen.AgentProfileList](t, rec, http.StatusOK)
		out := make([]string, 0, len(list.Items))
		for _, p := range list.Items {
			out = append(out, p.Name)
		}
		return out, list.NextCursor
	})
	if count != 3 || !slices.Equal(names, []string{"a", "b", "c", "d", "e"}) {
		t.Errorf("pages = %d, names = %v", count, names)
	}

	p := expectProblem(t, e.do(http.MethodGet, "/agent-profiles?cursor=not-a-cursor", nil), http.StatusBadRequest, gen.ValidationFailed)
	expectField(t, p, "cursor", gen.InvalidFormat)
	expectProblem(t, e.do(http.MethodGet, "/agent-profiles?limit=0", nil), http.StatusBadRequest, gen.ValidationFailed)
}

func TestConcurrentCreatesWithOneNameLeaveOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	const n = 8
	codes := make(chan int, n)
	start := make(chan struct{})
	for range n {
		go func() {
			<-start
			codes <- e.do(http.MethodPost, "/agent-profiles", profileBody("same")).Code
		}()
	}
	close(start)
	created, refused := 0, 0
	for range n {
		switch code := recv(t, codes, "an answer"); code {
		case http.StatusCreated:
			created++
		case http.StatusBadRequest:
			refused++
		default:
			t.Errorf("status = %d", code)
		}
	}
	if created != 1 || refused != n-1 {
		t.Errorf("created %d, refused %d", created, refused)
	}
}

func TestInvalidCursorsThroughTheRouter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)

	enc := func(name string) string {
		raw, _ := json.Marshal(map[string]any{"n": name, "i": uuid.New()})
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	for name, cursor := range map[string]string{
		"not base64":    "%%%",
		"not json":      base64.RawURLEncoding.EncodeToString([]byte("nope")),
		"a NUL byte":    enc("a\x00b"),
		"invalid UTF-8": base64.RawURLEncoding.EncodeToString([]byte(`{"n":"a\xffb","i":"` + uuid.NewString() + `"}`)),
		"a replacement": enc("a\ufffdb"),
		"a bad id":      base64.RawURLEncoding.EncodeToString([]byte(`{"n":"a","i":"nope"}`)),
	} {
		t.Run(name, func(t *testing.T) {
			rec := e.do(http.MethodGet, "/agent-profiles?cursor="+url.QueryEscape(cursor), nil)
			p := expectProblem(t, rec, http.StatusBadRequest, gen.ValidationFailed)
			expectField(t, p, "cursor", gen.InvalidFormat)
		})
	}
}
