// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// With the token of the orchestrator a change needs --log-reason before any call,
// and a proposal is said as such with exit 0.
func TestAChangeWithTheTokenOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	calls := 0
	reason := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		// A command reads its task before it changes it.
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"id":"0192f0a0-0000-7000-8000-000000000042","number":42}`)
			return
		}
		calls++
		reason = r.Header.Get("Windkraft-Log-Reason")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"0192f0a0-0000-7000-8000-0000000000ee","state":"proposed"}`)
	}))
	t.Cleanup(srv.Close)
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		lookup := func(name string) (string, bool) {
			v, ok := map[string]string{"WINDKRAFT_SERVER": srv.URL, "WINDKRAFT_TOKEN": "wko_" + strings.Repeat("a", 43)}[name]
			return v, ok
		}
		code := execute(t.Context(), args, strings.NewReader(""), &out, &errOut, lookup)
		return code, out.String(), errOut.String()
	}
	stop := []string{"runs", "stop", "0192f0a0-0000-7000-8000-000000000042"}

	if code, _, errOut := run(stop...); code != exitUsage || !strings.Contains(errOut, "--log-reason") || calls != 0 {
		t.Errorf("without a reason: %d %q, %d calls", code, errOut, calls)
	}
	code, out, errOut := run(append(stop, "--log-reason", "It loops.")...)
	if code != 0 || !strings.Contains(out, "waits for a person: entry 0192f0a0-0000-7000-8000-0000000000ee") || reason != "It loops." {
		t.Errorf("proposal: %d %q %q, reason %q", code, out, errOut, reason)
	}
	for _, command := range []string{"park", "start"} {
		code, out, errOut := run("tasks", command, "0192f0a0-0000-7000-8000-000000000042", "--log-reason", "Later.")
		if code != 0 || !strings.Contains(out, "waits for a person") || reason != "Later." {
			t.Errorf("%s: %d %q %q, reason %q", command, code, out, errOut, reason)
		}
	}
}

// The --reason of tasks cancel is why the task is not needed, for every token.
// Why the orchestrator cancels is --log-reason.
func TestTheReasonsOfACancel(t *testing.T) {
	t.Parallel()
	f, srv, orchestrator, personal, header := newLogReasonFake(t)

	for _, c := range []struct {
		env          map[string]string
		flags        []string
		header, body string
	}{
		{orchestrator, []string{"--log-reason", "Filed twice."}, "Filed twice.", ""},
		{orchestrator, []string{"--log-reason", "Filed twice.", "--reason", "duplicate"}, "Filed twice.", `{"reason":"duplicate"}`},
		{personal, []string{"--reason", "duplicate"}, "", `{"reason":"duplicate"}`},
		{personal, []string{"--reason", "not-wanted"}, "", `{"reason":"not_wanted"}`},
	} {
		r := run(t, c.env, "", append([]string{"tasks", "cancel", "42"}, c.flags...)...)
		if r.code != 0 {
			t.Fatalf("%v: %d %q", c.flags, r.code, r.errOut)
		}
		if body := strings.TrimSpace(f.bodies[len(f.bodies)-1]); *header != c.header || body != c.body {
			t.Errorf("%v: header %q, body %q", c.flags, *header, body)
		}
	}

	// A refused cancel may look the task up, but it writes nothing.
	writes := 0
	count := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes++
		}
		count.ServeHTTP(w, r)
	})
	for _, c := range []struct {
		env   map[string]string
		flags []string
		says  string
	}{
		{orchestrator, nil, "--log-reason"},
		{orchestrator, []string{"--reason", "duplicate"}, "--log-reason"},
		{orchestrator, []string{"--reason", "Filed twice."}, "not duplicate or not-wanted"},
		{personal, []string{"--reason", "Filed twice."}, "not duplicate or not-wanted"},
	} {
		r := run(t, c.env, "", append([]string{"tasks", "cancel", "42"}, c.flags...)...)
		if r.code != exitUsage || !strings.Contains(r.errOut, c.says) {
			t.Errorf("%v: %d %q", c.flags, r.code, r.errOut)
		}
	}
	if writes != 0 {
		t.Errorf("a refused cancel wrote %d times", writes)
	}
}

// The text passed on with an item is its log reason too, on one line, unless
// --log-reason names another.
func TestTheLogReasonOfAPassOn(t *testing.T) {
	t.Parallel()
	f, _, orchestrator, _, header := newLogReasonFake(t)

	for _, c := range []struct {
		flags        []string
		header, body string
	}{
		{[]string{"--reason", "Sign in on the host."}, "Sign in on the host.", `{"reason":"Sign in on the host."}`},
		{[]string{"--reason", "Sign in\non the host."}, "Sign in on the host.", `{"reason":"Sign in\non the host."}`},
		{[]string{"--reason", "Sign in on the host.", "--log-reason", "Only the owner can."}, "Only the owner can.", `{"reason":"Sign in on the host."}`},
	} {
		r := run(t, orchestrator, "", append([]string{"tasks", "pass-on", "42"}, c.flags...)...)
		if r.code != 0 {
			t.Fatalf("%q: %d %q", c.flags, r.code, r.errOut)
		}
		if body := strings.TrimSpace(f.bodies[len(f.bodies)-1]); *header != c.header || body != c.body {
			t.Errorf("%q: header %q, body %q", c.flags, *header, body)
		}
	}
}

// newLogReasonFake is the fake server with the environment of the token of the
// orchestrator and of a personal one. header is the log reason of the last write.
func newLogReasonFake(t *testing.T) (f *fakeServer, srv *httptest.Server, orchestrator, personal map[string]string, header *string) {
	t.Helper()
	f, srv = newFake(t)
	header = new(string)
	handler := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			*header = r.Header.Get("Windkraft-Log-Reason")
		}
		// The fake knows one token.
		r.Header.Set("Authorization", "Bearer "+secret)
		handler.ServeHTTP(w, r)
	})
	orchestrator = envFor(srv)
	orchestrator["WINDKRAFT_TOKEN"] = "wko_" + strings.Repeat("a", 43)
	return f, srv, orchestrator, envFor(srv), header
}

// A round of the orchestrator sends its reason, and by default it waits for a
// person.
func TestAskModelsWithTheTokenOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	reason := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"id":"0192f0a0-0000-7000-8000-000000000042","number":42,"title":"x"}`)
			return
		}
		reason = r.Header.Get("Windkraft-Log-Reason")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"0192f0a0-0000-7000-8000-0000000000ee","state":"proposed"}`)
	}))
	t.Cleanup(srv.Close)
	var out, errOut bytes.Buffer
	lookup := func(name string) (string, bool) {
		v, ok := map[string]string{"WINDKRAFT_SERVER": srv.URL, "WINDKRAFT_TOKEN": "wko_" + strings.Repeat("a", 43)}[name]
		return v, ok
	}
	code := execute(t.Context(), []string{"tasks", "ask-models", "0192f0a0-0000-7000-8000-000000000042", "--log-reason", "Two views help."},
		strings.NewReader(""), &out, &errOut, lookup)
	if code != 0 || !strings.Contains(out.String(), "waits for a person: entry 0192f0a0-0000-7000-8000-0000000000ee") || reason != "Two views help." {
		t.Errorf("proposal: %d %q %q, reason %q", code, out.String(), errOut.String(), reason)
	}
}

// With the token of the orchestrator a workflow and a runner change wait for a
// person, and a priority group goes alone: the second of two requests would be
// lost behind the proposal of the first.
func TestSteeringProjectsAndRunnersWithTheTokenOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	const id = "0192f0a0-0000-7000-8000-000000000042"
	var writes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Method == http.MethodGet {
			switch {
			case strings.HasSuffix(r.URL.Path, "/projects"):
				_, _ = io.WriteString(w, `{"items":[{"id":"`+id+`","name":"shop"}]}`)
			case strings.HasSuffix(r.URL.Path, "/runners"):
				_, _ = io.WriteString(w, `{"items":[{"id":"`+id+`","name":"box","capacity":[]}]}`)
			case strings.HasSuffix(r.URL.Path, "/runners/"+id):
				_, _ = io.WriteString(w, `{"id":"`+id+`","name":"box","enabled":true,"capacity":[]}`)
			default:
				_, _ = io.WriteString(w, `{"items":[{"id":"`+id+`","name":"flow"}]}`)
			}
			return
		}
		writes = append(writes, r.Method+" "+r.URL.Path+" "+r.Header.Get("Windkraft-Log-Reason"))
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"0192f0a0-0000-7000-8000-0000000000ee","state":"proposed"}`)
	}))
	t.Cleanup(srv.Close)
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		lookup := func(name string) (string, bool) {
			v, ok := map[string]string{"WINDKRAFT_SERVER": srv.URL, "WINDKRAFT_TOKEN": "wko_" + strings.Repeat("a", 43)}[name]
			return v, ok
		}
		code := execute(t.Context(), args, strings.NewReader(""), &out, &errOut, lookup)
		return code, out.String(), errOut.String()
	}

	code, _, errOut := run("projects", "update", "shop", "--workflow", id, "--priority-group", id, "--log-reason", "x")
	if code != exitUsage || !strings.Contains(errOut, "give the priority group alone") || len(writes) != 0 {
		t.Errorf("both: %d %q %v", code, errOut, writes)
	}
	for _, args := range [][]string{
		{"projects", "update", "shop", "--workflow", id},
		{"projects", "update", "shop", "--no-priority-group"},
		{"runners", "disable", "box"},
	} {
		code, out, errOut := run(append(args, "--log-reason", "x")...)
		if code != 0 || !strings.Contains(out, "waits for a person") {
			t.Errorf("%v: %d %q %q", args, code, out, errOut)
		}
	}
	want := []string{
		"PATCH /v1/projects/" + id + " x", "PUT /v1/projects/" + id + "/priority-group x", "PUT /v1/runners/" + id + " x",
	}
	if !slices.Equal(writes, want) {
		t.Errorf("writes = %v", writes)
	}
}
