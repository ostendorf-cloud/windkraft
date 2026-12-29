---
status: superseded
superseded_by: 0027-recover-an-unreported-push
date: 2026-12-22
---

# A task moves on from its pushed branch, and a lease says which runner may act

## Context

A task stayed on the runner that started it. When that runner was lost in the middle of the work, a person had to move the task. A runner that came back could still push over the work of another.

## Options

- Keep a task on its runner until a person moves it.
- Push after every step, and let any runner continue from the branch.
- Copy the workspace of a task between runners.

## Decision

The runner pushes the branch after every step that writes, and every run starts a fresh agent process. A task of a runner that is gone moves to another one when nothing can be lost and the move does not widen read access. A paused runner is not gone: it hands over only a waiting task whose newest run succeeded or that has no run.

Each task has a lease, a number that rises whenever its runner changes. Frames of a run and of a check carry it, and the server drops the report of an old lease. Before a runner pushes or merges, the server confirms that the lease still holds. Without an answer the runner does neither.

## Consequences

- The server must be reachable to push or merge.
- Server and runners of different protocol versions do not work together.
- A step that must not push says so with `push: false`, and fails when it leaves a commit.
- Commits of a run that did not finish can be lost when the task moves.
- The confirmation binds the runner, not the agent: an agent that pushes by itself is not held back.
