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
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(bodies[3], `"until_task_id":"`+ref+`"`) {
		t.Errorf("hold body = %q", bodies[3])
	}
	if want := []string{"Überholt.", "Decide the scope.", "Filed twice.", "Waits for the release.", "Released.", "Two views help."}; !slices.Equal(reasons, want) {
		t.Fatalf("log reasons = %q", reasons)
	}
	if !strings.Contains(bodies[1], `"reason":"Decide\nthe scope."`) || !strings.Contains(bodies[2], `"reason":"duplicate"`) {
		t.Errorf("bodies = %q", bodies)
	}
}
