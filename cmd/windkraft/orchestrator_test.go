// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// With the token of the orchestrator a change needs --reason before any call,
// and a proposal is said as such with exit 0.
func TestAChangeWithTheTokenOfTheOrchestrator(t *testing.T) {
	t.Parallel()
	calls := 0
	reason := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		calls++
		reason = r.Header.Get("Windkraft-Reason")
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

	if code, _, errOut := run(stop...); code != exitUsage || !strings.Contains(errOut, "--reason") || calls != 0 {
		t.Errorf("without a reason: %d %q, %d calls", code, errOut, calls)
	}
	code, out, errOut := run(append(stop, "--reason", "It loops.")...)
	if code != 0 || !strings.Contains(out, "waits for a person: entry 0192f0a0-0000-7000-8000-0000000000ee") || reason != "It loops." {
		t.Errorf("proposal: %d %q %q, reason %q", code, out, errOut, reason)
	}
}

// tasks cancel has a --reason of its own. For the orchestrator it stays the why
// of the write, and for every other token the reason of the cancel.
func TestTheReasonsOfACancel(t *testing.T) {
	t.Parallel()
	f, srv := newFake(t)
	var header string
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			header = r.Header.Get("Windkraft-Reason")
		}
		// The fake knows one token.
		r.Header.Set("Authorization", "Bearer "+secret)
		srv.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	orchestrator := envFor(front)
	orchestrator["WINDKRAFT_TOKEN"] = "wko_" + strings.Repeat("a", 43)

	for _, c := range []struct {
		env          map[string]string
		flags        []string
		header, body string
	}{
		{orchestrator, []string{"--reason", "Filed twice."}, "Filed twice.", ""},
		{orchestrator, []string{"--reason", "Filed twice.", "--cancel-reason", "duplicate"}, "Filed twice.", `{"reason":"duplicate"}`},
		{orchestrator, []string{"--reason", "not-wanted"}, "not-wanted", `{"reason":"not_wanted"}`},
		{envFor(front), []string{"--reason", "duplicate"}, "", `{"reason":"duplicate"}`},
		{envFor(front), []string{"--cancel-reason", "duplicate"}, "", `{"reason":"duplicate"}`},
	} {
		r := run(t, c.env, "", append([]string{"tasks", "cancel", "42"}, c.flags...)...)
		if r.code != 0 {
			t.Fatalf("%v: %d %q", c.flags, r.code, r.errOut)
		}
		if body := strings.TrimSpace(f.bodies[len(f.bodies)-1]); header != c.header || body != c.body {
			t.Errorf("%v: header %q, body %q", c.flags, header, body)
		}
	}
	if r := run(t, orchestrator, "", "tasks", "cancel", "42"); r.code != exitUsage || !strings.Contains(r.errOut, "--reason") {
		t.Errorf("without a reason: %d %q", r.code, r.errOut)
	}
	if r := run(t, envFor(front), "", "tasks", "cancel", "42", "--reason", "duplicate", "--cancel-reason", "not-wanted"); r.code != exitUsage {
		t.Errorf("two reasons: %d %q", r.code, r.errOut)
	}
}
