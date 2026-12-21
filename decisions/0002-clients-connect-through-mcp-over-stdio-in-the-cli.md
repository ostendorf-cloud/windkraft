---
status: accepted
date: 2026-12-21
---

# Clients connect through MCP over stdio in the CLI

## Context

A person steers windkraft from a cheap session in Claude Code, Codex or Antigravity instead of an expensive orchestrator session. The session must file and talk about initiatives, steer tasks, see what needs a person and ask whether something is done. windkraft keeps all state. An agent must never give the approval of a concept.

## Options

- An MCP server inside the command `windkraft`, started by the client over stdio.
- An MCP endpoint on the server over HTTP, with its own sign-in.
- Command line commands only, without MCP.

## Decision

`windkraft mcp` is an MCP server over stdio. The client starts it and passes the server address and the token file as environment variables. Every tool maps onto a method of the CLI client, so the CLI and the tools call only the API operations the web app uses. The status question is built in the client from three small reads. A token has the rights of its owner, with no scopes. The CLI and the tools offer no approval of a concept: the server refuses it with a token (`session_required`), and a test checks that no tool offers it.

## Consequences

- No new server component, listener or sign-in.
- The token has the rights of its owner: a client driven by a model can cancel, retry and start tasks, and a task starts an agent run. Cancel tools carry the destructive hint, so a client asks first.
- Text of tasks and initiatives reaches the model. The server instructions say that it is data, which is a hint and no mechanism.
- Remote clients that cannot start a local command are not supported yet.
- Opinions of other models, free messages on an initiative, usage and the state of the scheduler follow in later tasks.
