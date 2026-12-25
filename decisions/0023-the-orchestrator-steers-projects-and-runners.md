---
status: accepted
date: 2026-12-25
---

# The orchestrator steers projects and runners

## Context

The owner wants the orchestrator to replace a session with a personal token that chooses workflows and priority groups and pauses runners. [Record 0009](0009-one-orchestrator-acts-with-its-own-identity.md) closes workflows and runners to it (point 4) and bounds its brief (point 7).

## Options

- Keep projects and runners to persons.
- Open the routes of a person to its token.
- Open a few named fields, each an action of the gate with its own authority.

## Decision

The third option. The orchestrator may choose the workflow and the priority group of a project, pause and resume a runner and set the slots it has. The authority `projects` covers the first two and `runners` the others, each `ask` by default, and a person can set `alone` or `never`. A switch that takes away a stop for a person, a step of a person or a wait for their merge, is always `ask`, and so is one that brings the first step that merges by itself. Everything else about projects, workflows, runners and hosts stays closed. The brief of the strong model holds at most 71,000 bytes without the rules of the release.

## Consequences

- This supersedes only these parts of point 4 of record 0009 and the number in [record 0022](0022-the-brief-of-a-turn-holds-16000-bytes-of-rules.md). Everything else there stays, so both keep `status: accepted` and are not changed.
- With `runners` at `alone`, text that misleads a model can stop all work, the turns of the built-in orchestrator too.
- Which switch takes away a stop for a person is a rule of the server, not the judgment of a model.
