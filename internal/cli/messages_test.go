// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestPostAndGetMessage(t *testing.T) {
	var body string
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/orchestrator/messages":
			var in gen.OrchestratorMessageCreate
			_ = json.NewDecoder(r.Body).Decode(&in)
			body = in.Body
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(gen.OrchestratorMessage{Id: id(1), Body: in.Body})
		case r.URL.Path == "/v1/orchestrator/messages/"+id(1).String():
			_ = json.NewEncoder(w).Encode(gen.OrchestratorMessage{Id: id(1), Body: "Fix it"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	m, err := c.PostMessage(t.Context(), "Fix it")
	if err != nil || m.Id != id(1) || body != "Fix it" {
		t.Fatalf("PostMessage = %+v, %v (body %q)", m, err, body)
	}
	got, err := c.GetMessage(t.Context(), id(1))
	if err != nil || got.Body != "Fix it" {
		t.Errorf("GetMessage = %+v, %v", got, err)
	}
	if len(seen()) != 2 {
		t.Errorf("calls = %v", seen())
	}
}

func TestListMessagesFollowsTheCursorAndSearches(t *testing.T) {
	var searched []string
	c, seen := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		searched = append(searched, r.URL.Query().Get("q"))
		start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
		var items []gen.OrchestratorMessage
		for n := 5; n >= 1; n-- {
			items = append(items, gen.OrchestratorMessage{Id: id(n), Body: "m" + strconv.Itoa(n)})
		}
		size, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		end := min(start+size, len(items), start+2)
		page := gen.OrchestratorMessageList{Items: items[start:end]}
		if end < len(items) {
			next := strconv.Itoa(end)
			page.NextCursor = &next
		}
		_ = json.NewEncoder(w).Encode(page)
	})
	list, err := c.ListMessages(t.Context(), 3, "login page")
	if err != nil || len(list) != 3 || list[0].Body != "m5" || list[2].Body != "m3" {
		t.Fatalf("ListMessages = %+v, %v (calls %v)", list, err, seen())
	}
	for _, q := range searched {
		if q != "login page" {
			t.Errorf("q = %q", q)
		}
	}
}

func TestWhatCameOf(t *testing.T) {
	turn := id(9)
	for _, tt := range []struct {
		name string
		m    gen.OrchestratorMessage
		want string
	}{
		{"not taken", gen.OrchestratorMessage{Author: gen.AuthorPerson}, "waiting"},
		{"taken, nothing done", gen.OrchestratorMessage{Author: gen.AuthorPerson, TurnId: &turn}, "-"},
		{"actions", gen.OrchestratorMessage{Actions: []gen.OrchestratorMessageAction{
			{Operation: "createTask", State: gen.ActionDone, Task: &gen.OrchestratorTaskRef{Number: 14}},
			{Operation: "cancelTask", State: gen.ActionRefused},
		}}, "createTask #14, cancelTask (refused)"},
		{"a question", gen.OrchestratorMessage{Questions: []gen.OrchestratorQuestion{
			{Kind: gen.KindQuestion, State: gen.QuestionOpen},
		}}, "question open"},
	} {
		if got := WhatCameOf(tt.m); got != tt.want {
			t.Errorf("%s: WhatCameOf = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestTurnOver(t *testing.T) {
	for state, over := range map[gen.OrchestratorTurnState]bool{
		gen.TurnWaiting: false, gen.TurnRunning: false, gen.TurnPerforming: false,
		gen.TurnDone: true, gen.TurnFailed: true, gen.TurnDropped: true,
	} {
		if got := TurnOver(gen.OrchestratorTurn{State: state}); got != over {
			t.Errorf("TurnOver(%s) = %v", state, got)
		}
	}
}
