---
status: accepted
date: 2026-12-22
---

# The environment of an agent is a list of allowed names

## Context

The runner gave each agent its own environment, without only the `WINDKRAFT_*` variables. A token that the host holds for a build, such as one for tool downloads, reached every agent and could end up in the terminal output, in a comment or in a commit. The owner asked for checks that keep secrets from agents and catch one that slips out.

## Options

- A list of allowed names. A variable the list does not know stays on the host.
- A list of forbidden names, such as every name with `TOKEN`. A secret with another name passes.
- The whole environment, with the output filter alone.

## Decision

An agent gets the variables on a list of the runner: the ones every agent needs (path, home, locale, proxy, certificates, git, signing and `gh` configuration), the settings of mise without its tokens, the variables of its own program and what the runner sets itself. The runner filters on the host, before anything is sent anywhere.

Three answers were choices of the orchestrator session that planned the work, not of the owner:

- A setting of the runner, `agent_env`, names further variables.
- A push with something that looks like a secret is refused without an exception list. The error says how to write a test value that does not match.
- A caught secret has its own notification reason, `secret_caught`.

The owner approved the plan with one change: the token of a run sends no notification, because it ends with the run. A notification goes out only when the owner has something to do.

## Consequences

- A host whose builds rely on another variable must name it.
- A new variable of an agent program that does not fit the prefixes of its adapter needs a change of the adapter or the setting.
- This is a safety net, not a boundary. The agent still runs as the runner user.
