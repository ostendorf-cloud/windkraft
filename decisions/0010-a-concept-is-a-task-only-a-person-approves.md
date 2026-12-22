---
status: accepted
date: 2026-12-22
---

# A concept is a task that only a person approves

## Context

A concept lives in an initiative, an object next to the task with its own pages, API and states. One conversation replaces the chats ([record 0009](0009-one-orchestrator-acts-with-its-own-identity.md)).

## Options

- Keep initiatives next to the conversation.
- A concept is a task with an approval that only a person gives.

## Decision

The owner decided the second option, and that the content of existing chats is kept. The plan of the concept chose the details below, and the owner approved it.

1. A built-in workflow **Concept** has the steps Research, Answers, Concept and Concept approval, without branch or pull request. The concept is the description, with goal, acceptance criteria, out of scope, cost and projects.
2. A task can name its workflow when it is created.
3. The approval step is `person_only`: the server refuses every token with `session_required`, the orchestrator's included.
4. One approval covers one text. The description cannot change while the approval waits. A rejection leads to a new request, and a change after the approval is a new concept task.
5. After the approval the task is done. The orchestrator creates the build tasks with this task as parent, after it looked for open ones. With the orchestrator `off`, a person creates them.
6. A migration converts each chat. One without a project becomes messages of the conversation. One with a project becomes a concept task that takes the ID of the chat: in the backlog while asking or ready, `done` once approved, `canceled` when failed or canceled. The latest concept is the description. Every other text and the approval become comments with author and time.

## Consequences

- Initiatives and the API paths `/initiatives` and `/messages` are removed without a transition, in the release that brings the conversation. The upgrade guide names it.
- No upgrade starts work by itself.
- A task that names a workflow follows that one until its first run, not the workflow of its project. This extends point 3 of [record 0007](0007-a-workflow-has-revisions-and-a-task-keeps-its-own.md).
- [Record 0002](0002-clients-connect-through-mcp-over-stdio-in-the-cli.md) holds: no CLI command or MCP tool approves a concept.
