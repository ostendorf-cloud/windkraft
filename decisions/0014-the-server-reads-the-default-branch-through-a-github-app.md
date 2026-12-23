---
status: accepted
date: 2026-12-23
---

# The server reads the default branch through a GitHub App

## Context

The merge step looks at the checks of the pull request only. The default branch can stay red while further pull requests are merged. Something has to watch the head of the default branch. Until now only the runner talked to GitHub, and each check belongs to one task.

## Options

- The runner watches the branch: a new frame, and probably a new protocol version.
- The server asks GitHub with a personal token.
- The server asks GitHub through a GitHub App that can only read checks and contents.

## Decision

The server asks GitHub through a GitHub App with read access to checks and contents, and never with a personal token. The operator sets the App through environment settings. Without it the feature is off and nothing else changes.

The App is one of its own, with the settings `WINDKRAFT_GITHUB_CHECKS_APP_*`. The App of the sources may write comments on issues, so one App for both would give the App that reads the branches more than read access. Both share `WINDKRAFT_GITHUB_API_URL`.

The server holds the merges itself. It cancels a running merge check with the existing `check_cancel` frame and opens none until the hold ends. The runner and the protocol do not change.

## Consequences

- The server keeps the private key of the App. Its tokens are limited to one repository and to read access, and they stay in memory.
- A webhook only triggers a look. The state always comes from the API.
- The App cannot run failed jobs again. A person does that on GitHub.
- Commit statuses of external systems do not count: reading them needs another permission.
- A merge a person does on GitHub cannot be held.
