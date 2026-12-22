---
status: superseded
superseded_by: 0009
date: 2026-12-21
---

# A message is sorted in one short run

## Context

A person writes what should happen into one field. A small, clear change or bug should become a task that starts at once. A new subject should open a chat. A message that fits an open chat should join it. Today a turn of a chat is bound to one existing initiative, so a message has no run before it is sorted. The agent must never approve, cancel or answer.

## Options

- One short agent run per message, on the runner path of the turns. The agent returns one outcome and the server performs it.
- A long-lived orchestrator session that reads all messages and calls the API.
- Rules in the server that sort by keywords, without an agent.

## Decision

A message is sorted in one short run: a session with the step key `sort`, on the runner path and with the agent profile of the turns (`settings.initiative_agent_profile`). It starts in an empty scratch directory without resume. Its input is built from stored state only: the message, the projects and the open chats.

The run returns exactly one of four outcomes, and the server checks the result and performs the action:

- `task`: project, title, description and priority. The server creates a task of the author in state `new`, so it starts at once.
- `chat`: title and idea. The server opens a chat and queues its first turn.
- `continue`: an open chat and the text to add. The server adds a message to that chat and queues a turn.
- `blocked`: the reason. Nothing happens and the message fails with the reason.

The agent writes nothing itself. It may not approve, cancel, answer questions, change settings, touch an existing task or act on more than one thing. The text of the message is data in its brief, inside a fence. A change that needs a concept (a new function, a cost, a visible name, security, what cannot be undone) is a `chat` by the rules of the brief. When the project is not clear, the run chooses `chat` and asks there.

## Consequences

- A new kind of run with its own result schema `MessageSortResult`, its own table `messages` and its own metrics.
- One run per message costs a short agent session each time, and no state outlives the run.
- Without an agent profile for chats, the API refuses a message instead of storing one that is never sorted.
- A wrong sorting is not corrected yet. Later tasks add correction, asking back and answers from stored data.
