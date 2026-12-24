// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const sessionTurn = "0192f0a0-0000-7000-8000-000000000042"

type answer struct {
	status int
	body   string
}

// turnServer answers each call with the next answer and records the calls.
type turnServer struct {
	mu      sync.Mutex
	answers []answer
	calls   []string
}

func newTurnServer(t *testing.T, answers ...answer) (*turnServer, map[string]string) {
	t.Helper()
	s := &turnServer{answers: answers}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls = append(s.calls, strings.Join([]string{r.Method, r.URL.Path, r.Header.Get("Windkraft-Log-Reason"), r.Header.Get("Windkraft-Message"), string(body)}, "|"))
		if len(s.answers) == 0 {
			http.Error(w, "no answer left", http.StatusTeapot)
			return
		}
		a := s.answers[0]
		s.answers = s.answers[1:]
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(srv.Close)
	env := envFor(srv)
	env["WINDKRAFT_TOKEN"] = "wko_" + strings.Repeat("a", 43)
	return s, env
}

func (s *turnServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

const (
	noTurn   = `{"wait_id":"0192f0a0-0000-7000-8000-000000000001","turn":null}`
	aTurn    = `{"wait_id":"0192f0a0-0000-7000-8000-000000000001","turn":{"id":"` + sessionTurn + `","brief":"# Brief\u001b[31m","events":[],"delivered_at":"2026-01-02T15:04:05Z"}}`
	noAccess = `{"type":"about:blank","title":"Sign in","status":401,"code":"unauthenticated"}`
)

// shortPoll lets `wait` ask at once. The tests that call it are not parallel.
func shortPoll(t *testing.T) {
	t.Helper()
	poll, backoff := waitPoll, waitBackoff
	waitPoll, waitBackoff = time.Millisecond, 2*time.Millisecond
	t.Cleanup(func() { waitPoll, waitBackoff = poll, backoff })
}

func TestWaitPrintsTheBriefOnly(t *testing.T) { //nolint:paralleltest // It shortens the poll.
	shortPoll(t)
	s, env := newTurnServer(t,
		answer{200, noTurn}, answer{200, noTurn}, answer{503, "upgrade"}, answer{429, ""}, answer{502, ""}, answer{200, aTurn})
	r := run(t, env, "", "orchestrator", "wait")
	if r.code != 0 || r.out != "# Brief[31m\n" {
		t.Fatalf("wait = %d %q %q", r.code, r.out, r.errOut)
	}
	if n := strings.Count(r.errOut, "trying again"); n != 1 {
		t.Errorf("said %d times that the server does not answer: %q", n, r.errOut)
	}
	calls := s.seen()
	if len(calls) != 6 || calls[0] != "POST|/v1/orchestrator/turns|Wait for the next turn.||{}" || !strings.Contains(calls[5], `"wait_id":"0192f0a0`) {
		t.Errorf("calls = %q", calls)
	}
}

func TestWaitEndsWhenItIsRefused(t *testing.T) { //nolint:paralleltest // It shortens the poll.
	shortPoll(t)
	_, env := newTurnServer(t, answer{200, noTurn}, answer{401, noAccess})
	r := run(t, env, "", "orchestrator", "wait")
	if r.code != exitFailed || r.out != "" || !strings.Contains(r.errOut, "401") {
		t.Errorf("wait = %d %q %q", r.code, r.out, r.errOut)
	}
}

func TestWaitAsJSON(t *testing.T) { //nolint:paralleltest // It shortens the poll.
	shortPoll(t)
	_, env := newTurnServer(t, answer{200, aTurn})
	r := run(t, env, "", "orchestrator", "wait", "-o", "json")
	var turn struct{ ID, Brief string }
	if r.code != 0 || json.Unmarshal([]byte(r.out), &turn) != nil || turn.ID != sessionTurn || turn.Brief == "" {
		t.Errorf("wait = %d %q %q", r.code, r.out, r.errOut)
	}
}

func TestTheWritesOfATurn(t *testing.T) {
	t.Parallel()
	const (
		id      = "0192f0a0-0000-7000-8000-000000000007"
		message = `{"id":"` + id + `","questions":[{"kind":"card","id":"` + id + `","title":"Restart"}]}`
		notes   = `{"text":"Nothing is open.","open":[],"closed":[]}`
		turns   = "/v1/orchestrator/turns/" + sessionTurn
	)
	for name, c := range map[string]struct {
		args  []string
		stdin string
		reply answer
		call  string
		out   string
	}{
		"message text": {
			[]string{"message", "--body-file", "-"},
			"Done.\n",
			answer{201, message},
			"POST|" + turns + `/message|Write a message into the conversation.||{"body":"Done."}`, "message " + id + "\ncard " + id + ": Restart\n",
		},
		"message JSON": {
			[]string{"message", "--file", "-"},
			`{"body":"x","cards":[]}`,
			answer{201, message},
			"POST|" + turns + `/message|Write a message into the conversation.||{"body":"x","cards":[]}`, "",
		},
		"save notes": {
			[]string{"save-notes", "--file", "-"},
			notes,
			answer{200, `{"id":"` + sessionTurn + `","state":"done"}`},
			"PUT|" + turns + "/notes|Save the notes of the turn.||" + notes, "turn " + sessionTurn + " is done\n",
		},
		"set time": {
			[]string{"set-time", "--at", "2026-01-02T15:04:05Z", "--note", "Look."},
			"",
			answer{201, `{"id":"` + id + `"}`},
			"POST|" + turns + `/times|Set a time to look again.||{"at":"2026-01-02T15:04:05Z","note":"Look."}`, "time " + id + " at 2026-01-02T15:04:05Z\n",
		},
		"drop time": {
			[]string{"drop-time", id},
			"",
			answer{204, ""},
			"DELETE|" + turns + "/times/" + id + "|Drop a time to look again.||", "dropped " + id + "\n",
		},
		"close question": {
			[]string{"close-question", id, "--reason", "Answered."},
			"",
			answer{204, ""},
			"POST|" + turns + "/questions/" + id + `/close|Close a question of the conversation.||{"reason":"Answered."}`, "closed " + id + "\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, env := newTurnServer(t, c.reply)
			args := append([]string{"orchestrator"}, c.args...)
			r := run(t, env, c.stdin, append(args, "--turn", sessionTurn)...)
			if r.code != 0 || r.errOut != "" || (c.out != "" && r.out != c.out) {
				t.Errorf("%v = %d %q %q", c.args, r.code, r.out, r.errOut)
			}
			if calls := s.seen(); len(calls) != 1 || calls[0] != c.call {
				t.Errorf("calls = %q, want %q", calls, c.call)
			}
		})
	}
}

func TestMistakesOfUseInATurn(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"message", "--body-file", "-"},
		{"message", "--turn", sessionTurn},
		{"message", "--turn", sessionTurn, "--body-file", "a", "--file", "b"},
		{"save-notes", "--turn", sessionTurn},
		{"save-notes", "--turn", sessionTurn, "--file", "-"},
		{"set-time", "--turn", sessionTurn, "--at", "soon", "--note", "x"},
		{"drop-time", "--turn", sessionTurn, "7"},
		{"close-question", "--turn", sessionTurn, sessionTurn},
		{"propose-rule", "A rule."},
	} {
		s, env := newTurnServer(t)
		r := run(t, env, "not JSON", append([]string{"orchestrator"}, args...)...)
		if r.code != exitUsage || len(s.seen()) != 0 {
			t.Errorf("%v = %d %q, calls %q", args, r.code, r.errOut, s.seen())
		}
	}
}

func TestAProposedRuleWaits(t *testing.T) {
	t.Parallel()
	s, env := newTurnServer(t, answer{202, `{"id":"` + sessionTurn + `"}`})
	r := run(t, env, "", "orchestrator", "propose-rule", "Ask first.", "--log-reason", "Said so.", "--message-id", sessionTurn)
	if r.code != 0 || !strings.Contains(r.out, "waits for a person") {
		t.Errorf("propose = %d %q %q", r.code, r.out, r.errOut)
	}
	want := "POST|/v1/orchestrator/rules|Said so.|" + sessionTurn + `|{"project_id":null,"text":"Ask first."}`
	if calls := s.seen(); len(calls) != 1 || calls[0] != want {
		t.Errorf("calls = %q", calls)
	}
}

func TestTheBriefCommand(t *testing.T) {
	t.Parallel()
	_, env := newTurnServer(t, answer{200, `{"brief":"# Brief","turn_id":null,"waiting_events":0}`})
	if r := run(t, env, "", "orchestrator", "brief"); r.code != 0 || r.out != "# Brief\n" {
		t.Errorf("brief = %d %q %q", r.code, r.out, r.errOut)
	}
}
