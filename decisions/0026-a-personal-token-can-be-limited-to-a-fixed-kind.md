---
status: accepted
date: 2026-12-28
---

# A personal token can be limited to a fixed kind

## Context

A reporting tool needs to read data. A system that files tasks needs to write them without reading other tasks or choosing how to process them.

## Options

- Let each person combine individual scopes.
- Bind a token to selected projects.
- Offer three fixed kinds across all projects.

## Decision

The person chooses once at creation. Full access keeps the rights of existing tokens and remains the default. Read only allows a fixed list of reads, excluding the runner sign-in code. Create tasks allows listing projects and filing tasks with project, title, description, priority and state (new or backlog). Every kind can read its own access through `GET /v1/me/token`. Both limited kinds refuse any route outside their lists.

This replaces the “with no scopes” point of decision 0002. All other points stand.

## Consequences

The fixed lists keep new routes closed until reviewed. Individual scopes and project binding would add choices neither use case needs. Read only includes recordings and conversations. A new task can start an agent run, and the project's workflow still controls approvals. To change access, replace the token.
