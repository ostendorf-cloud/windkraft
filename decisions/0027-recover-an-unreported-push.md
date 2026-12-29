---
status: accepted
date: 2026-12-29
---

# Recover an unreported push at the exact commit

## Context

A runner can disappear after Git pushes but before the server receives its report. A confirmation alone leaves the next runner unable to tell whose work it found under the branch name.

## Options

- Ask a person to inspect every unreported push.
- Record the intended commit and compare it with the remote branch on the next run.

## Decision

Keep the handover, lease, merge and workflow rules of [0015](0015-a-task-moves-on-from-its-pushed-branch.md). Change how runners confirm pushes, including direct Git pushes by agents.

Before a push to the task branch, the server checks the current run, runner, lease and branch and records the intended commit. A Git hook in the agent environment asks the runner for the same confirmation through a private socket for that run. Repository hooks stay inside the agent environment.

While confirmation is pending, another runner may resume from the remote branch only when its tip matches that commit exactly. A missing branch grants no ownership. The finished report settles a verified push.

## Consequences

- Server and runners must use the same protocol version.
- A different tip needs inspection even when it descends from the intended commit.
- Git can skip the hook. Such a push supplies no new evidence for recovery. Confirmation proves neither who invoked Git nor that the push succeeded.
