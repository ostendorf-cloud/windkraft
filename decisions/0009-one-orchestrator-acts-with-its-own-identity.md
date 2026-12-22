---
status: accepted
date: 2026-12-22
---

# One orchestrator acts with its own identity, within limits the server checks

## Context

A person starts a chat for each idea, and a session outside windkraft reads plans and answers agents with the person's token. The server cannot tell that session from the person, so it can neither limit it nor log who decided.

## Options

- One long-lived agent session that keeps the whole conversation.
- A personal token with the rights of its owner for the orchestrator.
- A built-in run with a token that writes to windkraft. A repeated run could act twice, and injected text could act in the middle of a run.
- An identity of its own, fresh turns, and actions that the server checks and performs.

## Decision

The fourth option. The word is "orchestrator" in the app, the API, the CLI and the docs, in English and German.

1. **One conversation** per installation, over all projects, on the page Chat. It lasts, and no session behind it does.
2. **One identity**, `off` (default), `built-in` or `external`, never two at once. With `off`, everything goes to a person.
3. **One gate** in the server for both ways in. It checks the authority, acts and writes the log entry in one transaction. A built-in run keeps a read token and returns at most 20 actions in its result. An external session has a second kind of token, `wko_`, with a fixed list of routes and a reason on every write.
4. **Each action is `alone`, `ask` (a person accepts or declines it) or `never`.** By default the orchestrator does alone what an outside session does with tasks, plans, questions, runs and accounts. A person can change that. Raising a cost limit or budget is `ask` and can never be `alone`. Adding or changing a rule and confirming an action step are always `ask`. Approving a concept, publishing or merging a release, secrets, tokens, settings, workflows, users, hosts, runners, sign-ins and its own authority are `never`. The fixed values are constants in the server, each with a test. They limit calls of the windkraft API (see Consequences). A route without an entry stays closed. Whether a plan holds a decision of a person is the judgment of the model.
5. **Every action is logged** with its reason and, where one exists, a way to take it back.
6. **Turns** start on events, at times the orchestrator sets (5 minutes to 7 days ahead, at most 10) and from a check every 2 hours for items without an entry. One runs at a time. A small model sorts and may only create a task, comment, write a message or do nothing. A strong model decides. Both are settings. A daily cost limit exists only when a person sets one.
7. **The brief is bounded** at 60,000 bytes without the rules of the release. The server writes open questions, holds, proposals, set times and the rules of a person into it from the database. The orchestrator rewrites its notes each turn and gives a reason for every open point it drops. New input is never cut silently. The rest is looked up.
8. **Rules of a person** are stored in windkraft and take effect only when a person writes or accepts them. A decision that binds a repository stays in its `decisions/`.
9. **The inbox** is split by who acts next into "Needs you" and "With the orchestrator". An item without a log entry after 60 minutes (a setting) goes to the person. After 3 failed turns in a row, or 30 minutes without a call from an external session while an item waits, all its items go to the person with one notification.
10. **It speaks** when a person asked, a person must decide, a release is ready or stuck, or something broke that it cannot fix. Merging the release stays with a person.
11. **0.10.0** holds the orchestrator, opinions of several models and reaching a person on the phone. That channel is web push until windkraft has an app of its own, whose first version may only notify. Pushover and ntfy are not used. A phone call answered by speech is an idea for later.

The owner decided the own identity with a log, the small and the strong model, the cost limit, the authority of an outside session with the approval, release and secrets left to a person, the dropped initiatives, the content of 0.10.0, fresh turns, the release notice, the split inbox and the channel. The session that orchestrated this work chose that an outside session can use the identity. The plan of the concept chose the rest, and the owner approved it.

## Consequences

- This supersedes [record 0003](0003-a-message-is-sorted-in-one-short-run.md). Its principle stays: the agent chooses and the server acts. The code follows 0003 until the one conversation replaces the sorting of messages.
- [Record 0002](0002-clients-connect-through-mcp-over-stdio-in-the-cli.md) stays, and no agent approves a concept. This record adds a token with limits next to the personal token, and orchestrator commands and tools that call operations the web app does not use.
- The gate and the log are a limit for the API of windkraft, not a boundary around a run. They do not cover what a run or an outside session does on its host or with a `gh` login. A turn of the built-in orchestrator has the `gh` login of its runner and reads text that others wrote. With that login it can push and merge, without a log entry or a way back.
- For GitHub, "never publish or merge a release" is an instruction to the model. Only a login without that right, or a protection rule in the repository, enforces it. `docs/` says the same when the built-in turns ship.
- A session outside that uses a personal token is not limited and is logged as its owner.
- The turns take the rules of the release, as [record 0005](0005-built-in-workflows-come-with-the-release.md) says for chat turns.
- [Record 0010](0010-a-concept-is-a-task-only-a-person-approves.md) replaces initiatives.
