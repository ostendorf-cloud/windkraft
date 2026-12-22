---
status: superseded
superseded_by: 0005
date: 2026-12-21
---

# Rules come from a pinned skills repository

## Context

The default prompts of the agent steps were Markdown files embedded in the binary and copied into every stored workflow. A fix of a rule needed a release and a change of each stored copy, and a run did not record which rules it used.

## Options

- Keep the prompts in the database and edit them in the app.
- Embed the rules in the binary only.
- Read the rules from a skills repository that the runner checks out at a pinned ref.

## Decision

Agent steps name skills and a result schema. The installation names one skills repository and a pin: a full commit or a tag, never a branch. The runner fetches only that ref, loads the core skill `windkraft-core` first (at most 4000 characters) and lists the skill files of the step at the end of the brief. Every run records the commit it used. A step may keep a short own `instruction`. windkraft ships a reference skill set in `skills/` and builds in no repository address. The embedded default prompts are removed, and the server converts stored workflows of shape 1 once at start.

## Consequences

- A fix of a rule reaches every run by moving the pin.
- The wire protocol is 2: server and runners are upgraded together.
- Without a skills repository no agent run starts.
- The runner needs network access to the skills repository.
- The workflow editor of the app is gone. Workflows change through the API or YAML import.
