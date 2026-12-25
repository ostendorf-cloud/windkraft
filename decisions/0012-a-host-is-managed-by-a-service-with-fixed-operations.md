---
status: superseded
superseded_by: 0020
date: 2026-12-23
---

# A host added with its command is managed by a service with fixed operations

## Context

A machine at home or a PC with WSL 2 sits behind a router, so the server cannot reach it over SSH. It has to connect out, and something on it has to do what the server did over SSH, which needs root.

## Options

- A service as root that takes a fixed set of operations and runs the steps itself.
- A service as root that runs any command the server sends.
- No lasting access: the person runs a new script for each set-up and update.

## Decision

The owner chose the first option.

- The service takes check, set up, update, remove the runner, send the login and the one move from SSH. It has no operation that runs a command of the server.
- It does not trust the server: it checks the form of a set-up itself, keeps the server address in its own configuration, has the pinned versions built in, and updates itself only to a higher release signed by the release workflow.
- The server adds a new operation only together with a release of the service.

## Consequences

- Whoever controls the server cannot run commands as root on such a host.
- They can still change what runs as the user `windkraft` (plugins, environment, settings), and they can remove the runner.
- The first command trusts the instance, which could serve another script.
- Fixing a machine by hand needs a way of its own: the service cannot do it.
