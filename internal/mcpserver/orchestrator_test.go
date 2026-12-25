// SPDX-License-Identifier: Elastic-2.0

package mcpserver_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/mcpserver"
)

// With the token of the orchestrator a write sends its reason, one without a
// reason does not leave the client, and a proposal is no failure.
func TestTheReasonAndAProposal(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var reasons, bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"id":"0192f0a0-0000-7000-8000-000000000042","number":42,"title":"x"}`)
			return
		}
		mu.Lock()
		reasons = append(reasons, r.Header.Get("Windkraft-Log-Reason"))
		bodies = append(bodies, string(body))
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"0192f0a0-0000-7000-8000-0000000000ee","state":"proposed"}`)
	}))
	t.Cleanup(srv.Close)
	client := cli.NewClient(cli.Config{Server: srv.URL, Token: cli.Secret("wko_" + strings.Repeat("a", 43))}, "test")
	server, transport := mcp.NewInMemoryTransports()
	if _, err := mcpserver.New(client, "test").MCP().Connect(context.Background(), server, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	call := func(name string, args map[string]any) (string, bool) {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}
	ref := "0192f0a0-0000-7000-8000-000000000042"

	if text, failed := call("task_cancel", map[string]any{"ref": ref}); !failed || !strings.Contains(text, "needs a log reason") {
		t.Errorf("without a reason: %v %s", failed, text)
	}
	if len(reasons) != 0 {
		t.Fatalf("a write without a reason reached the server: %v", reasons)
	}
	text, failed := call("task_cancel", map[string]any{"ref": ref, "log_reason": "Überholt."})
	if failed || !strings.Contains(text, "waits_for_a_person") || !strings.Contains(text, "0000000000ee") {
		t.Errorf("proposal: %v %s", failed, text)
	}
	if _, failed := call("task_cancel", map[string]any{"ref": ref, "reason": "duplicate"}); !failed {
		t.Error("the cancel reason does not replace the log reason")
	}
	if _, failed := call("task_pass_on", map[string]any{"ref": ref, "reason": "Decide\nthe scope."}); failed {
		t.Error("an escalation needs no second reason")
	}
	call("task_cancel", map[string]any{"ref": ref, "log_reason": "Filed twice.", "reason": "duplicate"})
	if _, failed := call("task_hold", map[string]any{"ref": ref, "reason": "Waits for\nthe release.", "until": ref}); failed {
		t.Error("a hold needs no second reason")
	}
	if _, failed := call("task_end_hold", map[string]any{"ref": ref}); !failed {
		t.Error("the end of a hold needs a log reason")
	}
	call("task_end_hold", map[string]any{"ref": ref, "log_reason": "Released."})
	if text, failed := call("task_ask_models", map[string]any{"ref": ref, "log_reason": "Two views help."}); failed || !strings.Contains(text, "waits_for_a_person") {
		t.Errorf("a round: %v %s", failed, text)
	}
	for tool, args := range map[string]map[string]any{
		"project_set_workflow":       {"ref": ref, "workflow": ref},
		"project_set_priority_group": {"ref": ref},
	} {
		if text, failed := call(tool, args); !failed || !strings.Contains(text, "needs a log reason") {
			t.Errorf("%s without a reason: %v %s", tool, failed, text)
		}
	}
	for _, tool := range []string{"task_park", "task_start"} {
		if text, failed := call(tool, map[string]any{"ref": ref, "log_reason": "Later."}); failed || !strings.Contains(text, "waits_for_a_person") {
			t.Errorf("%s: %v %s", tool, failed, text)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(bodies[3], `"until_task_id":"`+ref+`"`) {
		t.Errorf("hold body = %q", bodies[3])
	}
	if want := []string{"Überholt.", "Decide the scope.", "Filed twice.", "Waits for the release.", "Released.", "Two views help.", "Later.", "Later."}; !slices.Equal(reasons, want) {
		t.Fatalf("log reasons = %q", reasons)
	}
	if !strings.Contains(bodies[1], `"reason":"Decide\nthe scope."`) || !strings.Contains(bodies[2], `"reason":"duplicate"`) {
		t.Errorf("bodies = %q", bodies)
	}
}

// Each tool of a session calls its route, a turn write with a fixed reason, and
// a write that answers a message names it.
func TestTheToolsOfASession(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, strings.Join([]string{r.Method, strings.TrimPrefix(r.URL.Path, "/v1/orchestrator"), r.Header.Get("Windkraft-Log-Reason"), r.Header.Get("Windkraft-Message"), string(body)}, "|"))
		mu.Unlock()
		if r.URL.Path == "/v1/tasks/0192f0a0-0000-7000-8000-000000000042" {
			_, _ = io.WriteString(w, `{"id":"0192f0a0-0000-7000-8000-000000000042"}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	client := cli.NewClient(cli.Config{Server: srv.URL, Token: cli.Secret("wko_" + strings.Repeat("a", 43))}, "test")
	server, transport := mcp.NewInMemoryTransports()
	if _, err := mcpserver.New(client, "test").MCP().Connect(context.Background(), server, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	const id = "0192f0a0-0000-7000-8000-000000000042"
	turn := "/turns/" + id
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"orchestrator_brief", map[string]any{}, "GET|/brief|||"},
		{"orchestrator_message", map[string]any{"turn": id, "body": "Done."}, "POST|" + turn + `/message|Write a message into the conversation.||{"body":"Done."}`},
		{"orchestrator_save_notes", map[string]any{"turn": id, "text": "x", "open": []any{}, "closed": []any{}}, "PUT|" + turn + `/notes|Save the notes of the turn.||{"closed":[],"open":[],"text":"x"}`},
		{"orchestrator_set_time", map[string]any{"turn": id, "at": "2026-01-02T15:04:05Z", "note": "Look."}, "POST|" + turn + `/times|Set a time to look again.||{"at":"2026-01-02T15:04:05Z","note":"Look."}`},
		{"orchestrator_drop_time", map[string]any{"turn": id, "time": id}, "DELETE|" + turn + "/times/" + id + "|Drop a time to look again.||"},
		{"orchestrator_close_question", map[string]any{"turn": id, "question": id, "reason": "Answered."}, "POST|" + turn + "/questions/" + id + `/close|Close a question of the conversation.||{"reason":"Answered."}`},
		{"orchestrator_propose_rule", map[string]any{"text": "Ask first.", "log_reason": "Said so."}, `POST|/rules|Said so.||{"project_id":null,"text":"Ask first."}`},
		{"orchestrator_propose_rule", map[string]any{"text": "Ask first.", "log_reason": "Said so.", "message_id": id}, `POST|/rules|Said so.|` + id + `|{"project_id":null,"text":"Ask first."}`},
		{"task_cancel", map[string]any{"ref": id, "log_reason": "Twice.", "message_id": id}, `POST|/v1/tasks/` + id + `/cancel|Twice.|` + id + `|`},
		{"task_pass_on", map[string]any{"ref": id, "reason": "Decide.", "message_id": id}, `POST|/v1/tasks/` + id + `/pass-on|Decide.|` + id + `|{"reason":"Decide."}`},
		{"task_park", map[string]any{"ref": id, "log_reason": "Later.", "message_id": id}, `POST|/v1/tasks/` + id + `/defer|Later.|` + id + `|`},
		{"task_start", map[string]any{"ref": id, "log_reason": "Now.", "message_id": id}, `POST|/v1/tasks/` + id + `/activate|Now.|` + id + `|`},
		{"task_hold", map[string]any{"ref": id, "reason": "Later.", "message_id": id}, `POST|/v1/tasks/` + id + `/hold|Later.|` + id + `|{"reason":"Later.","until_task_id":null}`},
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", c.tool, err, res)
		}
		mu.Lock()
		got := calls[len(calls)-1]
		mu.Unlock()
		if got != c.want {
			t.Errorf("%s calls %q, want %q", c.tool, got, c.want)
		}
	}
}
