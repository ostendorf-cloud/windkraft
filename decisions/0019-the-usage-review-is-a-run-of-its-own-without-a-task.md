---
status: accepted
date: 2026-12-24
---

# The usage review is a run of its own without a task

## Context

windkraft reviews its own usage once a week and on request. One short agent run reads numbers the server computed and names at most five wastes with one proposal each. windkraft had no fixed time plan and no run for this purpose.

## Options

- A run of its own without a task, like a run of an opinion round: the server starts it, the agent returns a fixed result and the server stores the report.
- A task of a built-in workflow that the server creates each week.
- A turn of the built-in orchestrator.

## Decision

The owner chose the run of its own. The weekly review is off until a person switches it on.

The run has a session with the step key `usage_review`, an empty scratch directory, no repository and no read token. Its input is built from stored numbers only. It files nothing: a person turns a proposal into a task.

## Consequences

- A new kind of run with its own tables, result schema `UsageReviewResult` and notification.
- The review needs no project and works without the built-in orchestrator.
- A general time plan for recurring tasks stays open (task 793).
