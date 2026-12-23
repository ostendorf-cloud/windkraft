---
status: accepted
date: 2026-12-23
---

# Only an agent folds a repeated report into its task

## Context

Agents file the same suggestion again. Each copy is a task that a person reads and cancels, and nothing counts how often a problem came up. The server compares titles only, which can be wrong in both directions.

## Options

- The server closes a task whose title is similar to another one.
- An agent that read both tasks reports the existing one, or closes the copy at triage.

## Decision

The owner approved the plan of the second option.

- The server never closes a task by its title. An agent folds it: with `reports` while it works, or with the outcome `duplicate` at triage.
- Triage closes a duplicate without an approval. A person can reopen it.
- Open and canceled tasks take repeats, and done tasks until they are released, for 7 days in a project without any release. No task of an archived project takes them.
- A task that others wait for, or that has a pull request or a pushed branch, does not close by itself.

## Consequences

- A wrong judgment closes a task without a person. Reopen is the way back.
- Canceled is no longer final.
- A copy of a built-in workflow gets the outcome only when its owner adds it.
- An own agent step with an outcome `duplicate` that leads to `canceled` must return `duplicate_of`.
