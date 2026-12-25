// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/cli"
)

var (
	message1 = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000b1")
	reply1   = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000b2")
	turn1    = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000b3")
)

// conversation answers the calls of send and messages. The turn is over after
// overAfter reads of the message.
type conversation struct {
	overAfter    int
	state        gen.OrchestratorTurnState
	orchestrator gen.Orchestrator
	// slowState keeps the read of the orchestrator open until the client leaves.
	slowState bool
}

func messageFake(t *testing.T, c conversation) (*fakeServer, *httptest.Server) {
	t.Helper()
	f, srv := newFake(t)
	reads := 0
	detail := "The run failed."
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		actions := []gen.OrchestratorMessageAction{{
			Operation: "createTask", State: gen.ActionDone,
			Task: &gen.OrchestratorTaskRef{Number: 812, Title: "Login hint\x1b[2J"},
		}}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/orchestrator/messages":
			var in gen.OrchestratorMessageCreate
			_ = json.NewDecoder(strings.NewReader(f.lastBody())).Decode(&in)
			reply(http.StatusCreated, gen.OrchestratorMessage{Id: message1, Author: gen.AuthorPerson, Body: in.Body, CreatedAt: created})
		case r.URL.Path == "/v1/orchestrator/messages/"+message1.String():
			reads++
			m := gen.OrchestratorMessage{Id: message1, Author: gen.AuthorPerson, CreatedAt: created}
			if reads >= c.overAfter {
				m.TurnId, m.Actions = &turn1, actions
			}
			reply(http.StatusOK, m)
		case r.URL.Path == "/v1/orchestrator":
			if c.slowState {
				<-r.Context().Done()
				return true
			}
			reply(http.StatusOK, c.orchestrator)
		case r.URL.Path == "/v1/orchestrator/turns":
			reply(http.StatusOK, gen.OrchestratorTurnList{Items: []gen.OrchestratorTurn{{Id: turn1, State: c.state, FailureDetail: &detail}}})
		case r.URL.Path == "/v1/orchestrator/messages":
			reply(http.StatusOK, gen.OrchestratorMessageList{Items: []gen.OrchestratorMessage{
				{Id: reply1, Author: gen.AuthorOrchestrator, TurnId: &turn1, Body: "Task created.\x1b]0;x\a"},
				{Id: message1, Author: gen.AuthorPerson, Body: "Fix the typo in the login hint", Actions: actions},
				{Id: uuid.New(), Author: gen.AuthorPerson, Body: "Rename runners"},
			}})
		default:
			return false
		}
		return true
	}
	return f, srv
}

func builtIn() gen.Orchestrator { return gen.Orchestrator{Mode: gen.ModeBuiltIn} }

func TestSendPrintsTheID(t *testing.T) {
	f, srv := messageFake(t, conversation{})
	r := run(t, envFor(srv), "Billing per project\nnow\n", "send", "-")
	if r.code != 0 || strings.TrimSpace(r.out) != "message "+message1.String() {
		t.Errorf("exit %d, out %q, err %q", r.code, r.out, r.errOut)
	}
	if len(f.requests) != 1 {
		t.Errorf("%d requests, want only the post", len(f.requests))
	}
	var in gen.OrchestratorMessageCreate
	_ = json.Unmarshal([]byte(f.bodies[0]), &in)
	if in.Body != "Billing per project\nnow" {
		t.Errorf("body = %q", in.Body)
	}
}

func TestSendWaitsForTheTurn(t *testing.T) {
	sendPoll = time.Millisecond
	_, srv := messageFake(t, conversation{overAfter: 3, state: gen.TurnDone, orchestrator: builtIn()})
	r := run(t, envFor(srv), "", "send", "--wait", "Fix the typo in the login hint")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	for _, want := range []string{message1.String(), "done: createTask #812", "Task created."} {
		if !strings.Contains(r.out, want) {
			t.Errorf("out lacks %q: %q", want, r.out)
		}
	}
	if strings.ContainsAny(r.out, "\x1b\a") {
		t.Errorf("out holds control characters: %q", r.out)
	}
	var out turnResult
	_, srv = messageFake(t, conversation{overAfter: 1, state: gen.TurnDone})
	if r := run(t, envFor(srv), "", "send", "--wait", "Again", "-o", "json"); r.code != 0 ||
		json.Unmarshal([]byte(r.out), &out) != nil || out.Turn.Id != turn1 || len(out.Replies) != 1 {
		t.Errorf("json: exit %d, out %q, err %q", r.code, r.out, r.errOut)
	}
}

func TestSendSaysWhyNoTurnAnswers(t *testing.T) {
	sendPoll = time.Millisecond
	until := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		c    conversation
		want string
	}{
		"a failed turn":   {conversation{overAfter: 1, state: gen.TurnFailed}, "The run failed."},
		"outside":         {conversation{overAfter: 99, orchestrator: gen.Orchestrator{Mode: gen.ModeExternal}}, "session outside"},
		"turned off":      {conversation{overAfter: 99, orchestrator: gen.Orchestrator{Mode: gen.ModeOff}}, "turned off"},
		"the daily limit": {conversation{overAfter: 99, orchestrator: gen.Orchestrator{Mode: gen.ModeBuiltIn, DailyLimitReachedUntil: &until}}, "daily limit"},
	} {
		_, srv := messageFake(t, c.c)
		if r := run(t, envFor(srv), "", "send", "--wait", "Fix it"); r.code != exitFailed || !strings.Contains(r.errOut, c.want) {
			t.Errorf("%s: exit %d, err %q", name, r.code, r.errOut)
		}
	}
}

func TestSendTimeout(t *testing.T) {
	sendPoll = time.Millisecond
	_, srv := messageFake(t, conversation{overAfter: 1_000_000, orchestrator: builtIn()})
	r := run(t, envFor(srv), "", "send", "--wait", "--timeout", "50ms", "Fix it")
	if r.code != exitFailed || !strings.Contains(r.errOut, "no turn finished") || !strings.Contains(r.errOut, message1.String()) {
		t.Errorf("exit %d, err %q", r.code, r.errOut)
	}
}

// The deadline can end while the command asks why no turn took the message.
func TestSendTimeoutDuringACall(t *testing.T) {
	sendPoll = time.Millisecond
	_, srv := messageFake(t, conversation{overAfter: 1_000_000, orchestrator: builtIn(), slowState: true})
	r := run(t, envFor(srv), "", "send", "--wait", "--timeout", "200ms", "Fix it")
	if r.code != exitFailed || !strings.Contains(r.errOut, "no turn finished") {
		t.Errorf("exit %d, err %q", r.code, r.errOut)
	}
}

func TestSendRefusesWrongUse(t *testing.T) {
	_, srv := messageFake(t, conversation{})
	for name, args := range map[string][]string{
		"empty text":   {"send", "  "},
		"long text":    {"send", strings.Repeat("a", cli.MaxMessage+1)},
		"zero timeout": {"send", "--timeout", "0s", "a"},
	} {
		if r := run(t, envFor(srv), "", args...); r.code != exitUsage {
			t.Errorf("%s exits %d, want %d (%s)", name, r.code, exitUsage, r.errOut)
		}
	}
	for name, args := range map[string][]string{"no text": {"send"}, "two texts": {"send", "a", "b"}} {
		if r := run(t, envFor(srv), "", args...); r.code == 0 {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestMessagesList(t *testing.T) {
	f, srv := messageFake(t, conversation{})
	r := run(t, envFor(srv), "", "messages", "--limit", "3", "--search", "login")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	for _, want := range []string{"createTask #812", "Fix the typo in the login hint", "waiting", "Rename runners"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("out lacks %q:\n%s", want, r.out)
		}
	}
	if q := f.last().URL.Query(); q.Get("limit") != "3" || q.Get("q") != "login" {
		t.Errorf("query = %v", q)
	}
	if r := run(t, envFor(srv), "", "messages", "--limit", "0"); r.code != exitUsage {
		t.Errorf("a zero limit exits %d", r.code)
	}
	var list []gen.OrchestratorMessage
	if r := run(t, envFor(srv), "", "messages", "-o", "json"); r.code != 0 || json.Unmarshal([]byte(r.out), &list) != nil || len(list) != 3 {
		t.Errorf("json: exit %d, %d items", r.code, len(list))
	}
}
