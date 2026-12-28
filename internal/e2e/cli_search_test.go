// SPDX-License-Identifier: Elastic-2.0

//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	windkraftcli "github.com/ostendorf-cloud/windkraft/internal/cli"
	"github.com/ostendorf-cloud/windkraft/internal/mcpserver"
)

func TestATokenSearchesTasks(t *testing.T) {
	w := newWorld(t, 1)
	secret, _, err := w.tokens.CreateAPIToken(t.Context(), w.user, "cli", nil, "full")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	c := windkraftcli.NewClient(windkraftcli.Config{Server: "http://" + w.addr, Token: windkraftcli.Secret(secret)}, "e2e")
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	// Parked tasks start no run.
	parked := func(title, description string) gen.Task {
		return post[gen.Task](w, "/tasks", map[string]any{
			"project_id": w.project.Id, "title": title, "description": description, "state": "backlog",
		}, http.StatusCreated)
	}
	wanted := parked("The quetzal page", "Please.")
	described := parked("Something newer", "about a Quetzal")

	// The title comes before the description, although its task is older.
	found, err := c.ListTasks(ctx, windkraftcli.TaskFilter{Search: "QUETZAL"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	numbers := []int{}
	for _, task := range found {
		numbers = append(numbers, task.Number)
	}
	if want := []int{wanted.Number, described.Number}; !slices.Equal(numbers, want) {
		t.Errorf("found %v, want %v", numbers, want)
	}

	client, server := mcp.NewInMemoryTransports()
	if _, err := mcpserver.New(c, "e2e").MCP().Connect(ctx, server, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil).Connect(ctx, client, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "tasks_list", Arguments: map[string]any{"search": "#" + strconv.Itoa(described.Number)}})
	if err != nil || res.IsError {
		t.Fatalf("tasks_list: %v %+v", err, res)
	}
	body := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(body, "Something newer") || strings.Contains(body, "quetzal page") {
		t.Errorf("tasks_list = %s", body)
	}
}
