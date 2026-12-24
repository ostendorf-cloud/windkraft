// SPDX-License-Identifier: Elastic-2.0

package main

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/ostendorf-cloud/windkraft/internal/mcpserver"
)

func (a *app) mcpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "mcp",
		Short: "Serve windkraft as an MCP server over the standard input and output",
		Long: "Starts an MCP server that a client such as Claude Code, Codex or Antigravity runs as a local command.\n" +
			"It reads the same settings as the other commands: the client passes them as environment variables, or the server uses a context. The server keeps no state: every tool calls the API of the server.\n" +
			"The standard output carries the protocol, so the log goes to the standard error. There is no tool that approves a concept.",
		Example: "  claude mcp add windkraft --env WINDKRAFT_SERVER=https://windkraft.example.com --env WINDKRAFT_TOKEN_FILE=$HOME/.config/windkraft/token -- windkraft mcp",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// The settings are checked before the server reads the input.
			c, err := a.client()
			if err != nil {
				return err
			}
			return mcpserver.New(c, version).Run(cmd.Context(), &mcp.StdioTransport{})
		},
	}
}
