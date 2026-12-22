---
status: accepted
date: 2026-12-22
---

# A workflow has revisions and a task keeps the one it began with

## Context

A workflow was one document that a save or a release overwrote. A running task then walked other steps and read other texts than the ones it began with. A person can now change own workflows in the web app, so this happens often.

## Options

- Keep one document and refuse a change while a task uses the workflow.
- Store a revision of everything, what runs a step included, and pin tasks to it.
- Store a revision of the text and keep what runs a step beside it.

## Decision

1. A revision holds the rules and all steps with their texts, outcomes and other settings, except the run settings. A stored revision is never updated.
2. `run`, `fallbacks` and `timeout_seconds` of the agent steps are stored beside the revisions, by step key. A change of them makes no revision and reaches a running task at its next run. An account at its limit or a time limit that was too short must be fixable for the task that hits it. The settings of a removed step stay, for the tasks that still walk it.
3. A task is pinned to the newest revision when its first run starts. Before that it follows the newest revision of the workflow of its project. After that it keeps its revision, also when the project switches to another workflow.
4. A release that brings a new text adds a revision to the built-in workflow. Pinned tasks go on with theirs.
5. A copy records the built-in workflow and the revision it came from, and compares with the current text of that built-in. A workflow without an origin has no compare.
6. A workflow of a person can be deleted when no project names it, an archived one counted, and no task that is not `done` or `canceled` is pinned to one of its revisions. It leaves the lists. Its revisions stay for the finished tasks.

## Consequences

- A fix of a text does not reach a task that already ran. Cancel it and create a new one.
- A run records the revision it took its text from.
- `workflows.document` stays as an empty column for one release, because older shapes are converted after the migration.
