---
status: accepted
date: 2026-12-25
---

# Sessions outside windkraft report only their numbers

## Context

Claude Code sessions that a person runs beside windkraft use the same accounts as runs. Their usage was missing from the usage pages. Their session files hold prompts, paths and project names, and the computer that runs them is not a runner.

## Options

- Read the telemetry of Claude Code on the server.
- Let a computer send its session files.
- Let hooks of Claude Code read the session files and send the numbers.

## Decision

The third option. A hook runs `windkraft` after each turn and at the end of a session. It reads the session files of the computer and sends the model, the token counts and the time of each request, with SHA-256 hashes of the request and session IDs, under the name and account of the token. Nothing else leaves the computer.

The token of a computer can only add usage. It reads nothing, changes nothing and cannot mint, list or revoke a token.

External usage counts in no budget, limit, metric or usage review. Budgets stay what they were: a stop for the runs of windkraft.

## Consequences

- A leaked token can add false numbers until its owner revokes it, and nothing else.
- The format of the session files belongs to Claude Code and can change with any of its releases. The reader of each agent program stays behind one small function.
- What Claude Code does not write into its session files is not counted.
