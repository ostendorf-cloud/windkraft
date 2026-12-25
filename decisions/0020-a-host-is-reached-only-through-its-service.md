---
status: accepted
date: 2026-12-24
---

# A host is reached only through its service

## Context

Since [0012](0012-a-host-is-managed-by-a-service-with-fixed-operations.md) a host was added either with its command or over SSH, and the service had one operation that moved a host from SSH. The second way needed a stored private key per host, a pinned host key and a second path for every operation.

## Options

- Only the service that the command installs.
- Both ways side by side.

## Decision

A person decided the first option.

- The server reaches a host only through the service that runs on its machine. It keeps no key, password or address of the machine.
- The service runs as root and takes check, set up, update, remove the runner and send the login. It has no operation that runs a command of the server, and none that moves a host from SSH.
- It does not trust the server: it checks the form of a set-up itself, keeps the server address in its own configuration, has the pinned versions built in, and updates itself only to a higher release signed by the release workflow.
- The server adds a new operation only together with a release of the service.
- The upgrade refuses a database with a host that still uses SSH. Such a host is moved or removed with the release before.

## Consequences

- Whoever controls the server cannot run commands as root on a host.
- They can still change what runs as the user `windkraft` (plugins, environment, settings), and they can remove the runner.
- The first command trusts the instance, which could serve another script.
- A machine has to run the service to be a host. Fixing it by hand needs a way of its own.
