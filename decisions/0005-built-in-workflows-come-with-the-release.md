---
status: accepted
date: 2026-12-22
---

# Built-in workflows come with the release and hold their instructions

## Context

Record 0001 put the rules of the agent steps into a skills repository that each installation names and pins, and removed the workflow editor. Every installation had to set the repository before a task could run, the rules and the workflow they belong to had two versions, and a person could not see in the app what a step tells the agent.

## Options

- Keep the pinned skills repository.
- Keep it and add a repository of the installation for own skills.
- Ship the workflows with the release and hold the texts in them.

## Decision

The built-in workflows are files in the server, `internal/workflow/builtin/`. They hold `rules` for the whole workflow and the full `instruction` of every agent step. They are read only and their version is the release. `run`, `fallbacks` and `timeout_seconds` of their agent steps are set per installation and survive upgrades. The stored row records the time limits its release shipped, so a limit nobody changed follows the next release. A person changes anything else in a copy. No setting names a skills repository. Conventions of a repository live in the repository or in plugins of the agent program.

This supersedes two points of 0001: the skills repository, and the removal of the editor, which returns for own workflows. One point of 0001 stays: every run records its rules, now as workflow, version, release and a hash of the text.

## Consequences

- A fix of a rule needs a release and reaches every built-in workflow at the next start.
- A copy does not get later texts.
- Turns of a chat and the sorting of a message take the rules of the release.
- The wire protocol is 3: server and runners are upgraded together.
- A running task takes the text of the installed release until workflows have revisions. [Record 0007](0007-a-workflow-has-revisions-and-a-task-keeps-its-own.md) adds them.
