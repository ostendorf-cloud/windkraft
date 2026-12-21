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
)

var message1 = uuid.MustParse("0192f0a0-0000-7000-8000-0000000000b1")

// messageFake answers the message calls. The sorting is over after sortedAfter reads of the message.
func messageFake(t *testing.T, sortedAfter int, final gen.Message) (*fakeServer, *httptest.Server) {
	t.Helper()
	f, srv := newFake(t)
	reads := 0
	f.answer = func(w http.ResponseWriter, r *http.Request) bool {
		reply := func(status int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(v)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/messages":
			var in gen.CreateMessage
			_ = json.NewDecoder(strings.NewReader(f.lastBody())).Decode(&in)
			reply(http.StatusCreated, gen.Message{Id: message1, Body: in.Body, State: gen.MessageStatePending, CreatedAt: created, UpdatedAt: created})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/messages/"+message1.String():
			reads++
			if reads < sortedAfter {
				reply(http.StatusOK, gen.Message{Id: message1, State: gen.MessageStateRunning})
				return true
			}
			final.Id = message1
			reply(http.StatusOK, final)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/messages":
			task, n := gen.MessageActionTask, int64(812)
			reply(http.StatusOK, gen.MessageList{Items: []gen.Message{
				{Id: message1, Body: "Fix the typo in the login hint", State: gen.MessageStateSorted, Action: &task, TaskNumber: &n},
				{Id: uuid.New(), Body: "Rename runners", State: gen.MessageStateRunning},
			}})
		default:
			return false
		}
		return true
	}
	return f, srv
}

func TestSendWaitsForTheSorting(t *testing.T) {
	sendPoll = time.Millisecond
	task, n := gen.MessageActionTask, int64(812)
	f, srv := messageFake(t, 3, gen.Message{State: gen.MessageStateSorted, Action: &task, TaskNumber: &n})
	r := run(t, envFor(srv), "", "send", "Fix the typo in the login hint")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	if !strings.Contains(r.out, "Sorted into task #812") || !strings.Contains(r.out, message1.String()) {
		t.Errorf("out = %q", r.out)
	}
	if len(f.requests) != 4 { // post and three reads
		t.Errorf("%d requests, want 4", len(f.requests))
	}
	var in gen.CreateMessage
	_ = json.Unmarshal([]byte(f.bodies[0]), &in)
	if in.Body != "Fix the typo in the login hint" {
		t.Errorf("body = %q", f.bodies[0])
	}

	var m gen.Message
	if r := run(t, envFor(srv), "", "send", "Again", "-o", "json"); r.code != 0 || json.Unmarshal([]byte(r.out), &m) != nil || m.State != gen.MessageStateSorted {
		t.Errorf("json: exit %d, state %q, out %q", r.code, m.State, r.out)
	}
}

func TestSendSaysWhatHappened(t *testing.T) {
	chat, n := gen.MessageActionChat, int64(14)
	cont := gen.MessageActionContinue
	for name, c := range map[string]struct {
		m    gen.Message
		want string
	}{
		"a chat":     {gen.Message{State: gen.MessageStateSorted, Action: &chat, InitiativeNumber: &n}, "Opened chat #14"},
		"a continue": {gen.Message{State: gen.MessageStateSorted, Action: &cont, InitiativeNumber: &n}, "Added to chat #14"},
	} {
		sendPoll = time.Millisecond
		_, srv := messageFake(t, 1, c.m)
		if r := run(t, envFor(srv), "", "send", "x"); r.code != 0 || !strings.Contains(r.out, c.want) {
			t.Errorf("%s: exit %d, out %q", name, r.code, r.out)
		}
	}
}

func TestSendReadsTheStandardInput(t *testing.T) {
	sendPoll = time.Millisecond
	f, srv := messageFake(t, 1, gen.Message{State: gen.MessageStateFailed})
	run(t, envFor(srv), "Fix it\nnow\n", "send", "--no-wait", "-")
	var in gen.CreateMessage
	_ = json.Unmarshal([]byte(f.bodies[0]), &in)
	if in.Body != "Fix it\nnow" {
		t.Errorf("body = %q", in.Body)
	}
}

func TestSendNoWaitPrintsTheID(t *testing.T) {
	sendPoll = time.Millisecond
	f, srv := messageFake(t, 1, gen.Message{State: gen.MessageStateSorted})
	r := run(t, envFor(srv), "", "send", "--no-wait", "Billing per project")
	if r.code != 0 || strings.TrimSpace(r.out) != "message "+message1.String() {
		t.Errorf("exit %d, out %q, err %q", r.code, r.out, r.errOut)
	}
	if len(f.requests) != 1 {
		t.Errorf("%d requests, want only the post", len(f.requests))
	}
}

func TestSendFailureExitsWithTheDetail(t *testing.T) {
	sendPoll = time.Millisecond
	detail := "The sorting was refused: The project of the task is archived."
	_, srv := messageFake(t, 1, gen.Message{State: gen.MessageStateFailed, FailureDetail: &detail})
	r := run(t, envFor(srv), "", "send", "Fix it")
	if r.code != exitFailed || !strings.Contains(r.errOut, "is archived") {
		t.Errorf("exit %d, err %q", r.code, r.errOut)
	}
}

func TestSendTimeout(t *testing.T) {
	sendPoll = time.Millisecond
	_, srv := messageFake(t, 1_000_000, gen.Message{})
	r := run(t, envFor(srv), "", "send", "--timeout", "50ms", "Fix it")
	if r.code != exitFailed || !strings.Contains(r.errOut, "still being sorted") || !strings.Contains(r.errOut, message1.String()) {
		t.Errorf("exit %d, err %q", r.code, r.errOut)
	}
}

func TestSendRefusesWrongUse(t *testing.T) {
	_, srv := messageFake(t, 1, gen.Message{})
	for name, args := range map[string][]string{
		"empty text":   {"send", "  "},
		"long text":    {"send", strings.Repeat("a", maxMessage+1)},
		"zero timeout": {"send", "--timeout", "0s", "a"},
	} {
		if r := run(t, envFor(srv), "", args...); r.code != exitUsage {
			t.Errorf("%s exits %d, want %d (%s)", name, r.code, exitUsage, r.errOut)
		}
	}
}

func TestSendTakesExactlyOneText(t *testing.T) {
	_, srv := messageFake(t, 1, gen.Message{})
	for name, args := range map[string][]string{"no text": {"send"}, "two texts": {"send", "a", "b"}} {
		if r := run(t, envFor(srv), "", args...); r.code == 0 {
			t.Errorf("%s was taken", name)
		}
	}
}

func TestMessagesList(t *testing.T) {
	f, srv := messageFake(t, 1, gen.Message{})
	r := run(t, envFor(srv), "", "messages", "--limit", "2")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.errOut)
	}
	for _, want := range []string{"task #812", "Fix the typo in the login hint", "sorting", "Rename runners"} {
		if !strings.Contains(r.out, want) {
			t.Errorf("out lacks %q:\n%s", want, r.out)
		}
	}
	if got := f.last().URL.Query().Get("limit"); got != "2" {
		t.Errorf("limit = %q", got)
	}
	if r := run(t, envFor(srv), "", "messages", "--limit", "0"); r.code != exitUsage {
		t.Errorf("a zero limit exits %d", r.code)
	}
	var list []gen.Message
	if r := run(t, envFor(srv), "", "messages", "-o", "json"); r.code != 0 || json.Unmarshal([]byte(r.out), &list) != nil || len(list) != 2 {
		t.Errorf("json: exit %d, %d items", r.code, len(list))
	}
}
