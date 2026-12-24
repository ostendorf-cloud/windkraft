---
status: accepted
date: 2026-12-24
---

# The runner reports the decision records and the concept

## Context

windkraft shows the records in `decisions/` and `CONCEPT.md` of the default branch of a repository, searches them and names them to agents. Git stays the source and windkraft only reads. The server has to get the files from somewhere.

## Options

- The runner reports them from the repositories it prepares for a run.
- The server reads them through the GitHub App of `0014`.
- Both.

## Decision

The runner reports records and concept of the default branch, and the server keeps a copy that can be rebuilt. The owner chose this option.

The runner sends the raw files and the server parses them.

## Consequences

- A copy is as fresh as the last run that prepared the repository. A repository without a run has none.
- No credential of the server and no webhook is needed, and private repositories work.
- A change of the format needs a new server only, not new runners. It reaches the copy of a repository with the next report after the default branch moved.
