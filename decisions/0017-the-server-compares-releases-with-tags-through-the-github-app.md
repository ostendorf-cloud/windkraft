---
status: accepted
date: 2026-12-24
---

# The server compares releases with tags through the GitHub App

It extends [0014](0014-the-server-reads-the-default-branch-through-a-github-app.md) and does not replace it.

## Context

Publishing a version assigns finished tasks by the time they were finished, which stands for the merge time. Nothing says whether the Git tag of the version has the merge commit of each of them.

## Options

- The runner reads the tags with `gh`: a new job, a protocol change and an online runner.
- The server reads them through the GitHub App of 0014, with one further permission.

## Decision

The server reads the version tags, the merge commits and their comparisons through the same GitHub App. It needs the permission Pull requests: read in addition. The permission stays optional: the server asks for it in a separate token, so an App without it keeps its watch of the default branch and only the comparison is not there.

The result is only shown. No check changes the release of a task, its target or a publication.

## Consequences

- An existing installation has to accept the new permission on GitHub.
- A check runs after a publication and on request, not on a timer or a tag push.
- A fix that was cherry-picked to a release branch is another commit and is not found.
- One check makes at most 1,000 requests, because the App shares its API limit with the watch of the default branch.
- The server stores the merge commit of a task at its first check.
