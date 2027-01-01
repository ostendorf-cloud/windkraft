// SPDX-License-Identifier: Elastic-2.0

package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) addStatusTools(readOnly mcp.ToolAnnotations) {
	add(s, "status", "What blocks runs, with its kind and the account or runner, and what needs a person: waiting tasks, finished tasks not seen yet, as counts and short items, the number of tasks that run and that wait for a slot, and the label of the instance when the server has one.", readOnly, s.status)
}

func (s *Server) status(ctx context.Context, _ noInput) (any, error) { return s.c.Status(ctx) }
