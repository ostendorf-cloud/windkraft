// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestPostAndGetMessage(t *testing.T) {
	var body string
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/messages":
			var in gen.CreateMessage
			_ = json.NewDecoder(r.Body).Decode(&in)
			body = in.Body
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(gen.Message{Id: id(1), Body: in.Body, State: gen.MessageStatePending})
		case r.URL.Path == "/v1/messages/"+id(1).String():
			_ = json.NewEncoder(w).Encode(gen.Message{Id: id(1), State: gen.MessageStateRunning})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	m, err := c.PostMessage(t.Context(), "Fix it")
	if err != nil || m.Id != id(1) || body != "Fix it" || m.State != gen.MessageStatePending {
		t.Fatalf("PostMessage = %+v, %v (body %q)", m, err, body)
	}
	got, err := c.GetMessage(t.Context(), id(1))
	if err != nil || got.State != gen.MessageStateRunning || Sorted(got) {
		t.Errorf("GetMessage = %+v, %v", got, err)
	}
	if len(seen()) != 2 {
		t.Errorf("calls = %v", seen())
	}
}

func TestListMessagesFollowsTheCursor(t *testing.T) {
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
		var items []gen.Message
		for n := 5; n >= 1; n-- {
			items = append(items, gen.Message{Id: id(n), Body: "m" + strconv.Itoa(n)})
		}
		size, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		end := min(start+size, len(items), start+2)
		page := gen.MessageList{Items: items[start:end]}
		if end < len(items) {
			next := strconv.Itoa(end)
			page.NextCursor = &next
		}
		_ = json.NewEncoder(w).Encode(page)
	})
	list, err := c.ListMessages(t.Context(), 3)
	if err != nil || len(list) != 3 || list[0].Body != "m5" || list[2].Body != "m3" {
		t.Fatalf("ListMessages = %+v, %v (calls %v)", list, err, seen())
	}
}

func TestWhatHappened(t *testing.T) {
	task, chat, cont := gen.MessageActionTask, gen.MessageActionChat, gen.MessageActionContinue
	n := int64(14)
	detail := "The project is archived."
	tests := []struct {
		name string
		m    gen.Message
		want string
		over bool
	}{
		{"pending", gen.Message{State: gen.MessageStatePending}, "sorting", false},
		{"running", gen.Message{State: gen.MessageStateRunning}, "sorting", false},
		{"a task", gen.Message{State: gen.MessageStateSorted, Action: &task, TaskNumber: &n}, "task #14", true},
		{"a chat", gen.Message{State: gen.MessageStateSorted, Action: &chat, InitiativeNumber: &n}, "new chat #14", true},
		{"a message of a chat", gen.Message{State: gen.MessageStateSorted, Action: &cont, InitiativeNumber: &n}, "added to chat #14", true},
		{"a failure", gen.Message{State: gen.MessageStateFailed, FailureDetail: &detail}, "sorting failed: The project is archived.", true},
		{"a failure without a detail", gen.Message{State: gen.MessageStateFailed}, "sorting failed", true},
	}
	for _, tt := range tests {
		if got := WhatHappened(tt.m); got != tt.want {
			t.Errorf("%s: WhatHappened = %q, want %q", tt.name, got, tt.want)
		}
		if got := Sorted(tt.m); got != tt.over {
			t.Errorf("%s: Sorted = %v, want %v", tt.name, got, tt.over)
		}
	}
	if strings.Contains(WhatHappened(gen.Message{State: gen.MessageStateSorted}), "task") {
		t.Error("a sorted message without an action names a task")
	}
}
