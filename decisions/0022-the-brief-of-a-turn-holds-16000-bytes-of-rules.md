---
status: accepted
date: 2026-12-25
---

# The brief of a turn holds 16,000 bytes of rules

## Context

A person hands many standing rules to the orchestrator at once. The enabled rules may take 16,000 bytes of the brief instead of 8,000. They do not fit into the 60,000 bytes of point 7 of [record 0009](0009-one-orchestrator-acts-with-its-own-identity.md). The small model saw no message when the rules took more than 2,500 bytes.

## Options

- Keep 60,000 bytes and take the room from other parts of the brief.
- Keep 8,000 bytes of rules.
- Raise the total.

## Decision

The third option. The brief of the strong model holds at most 68,000 bytes without the rules of the release, because the rules of a person may take 16,000. The small model gets all rules, and its brief holds at most 26,000 bytes. A rule is never cut.

## Consequences

- This supersedes only the number in point 7 of record 0009. Everything else there stays, so 0009 keeps `status: accepted` and is not changed.
- A turn costs more only when the rules are long.
