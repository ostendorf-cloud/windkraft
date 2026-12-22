---
status: accepted
date: 2026-12-22
---

# The GitHub login is stored once, encrypted, and sent to the hosts

## Context

A setup over SSH took git name, email, signing key and GitHub token from its form and kept none of them. Every host needed them typed again, and a new token meant a setup of every host.

## Options

- Store the login once, encrypted, and send it to the hosts.
- A GitHub App that gives each run a short-lived token.
- A sign-in to GitHub on every host.

## Decision

The server stores one GitHub login: git name, email, signing key and token, plus an optional list of Claude Code plugins. Token and key are sealed with the master key of the hosts, `WINDKRAFT_HOSTS_SECRET`, and no answer returns them. The server writes the login to the hosts it set up. Logins of agent programs are not stored, and a runner installed by hand keeps the logins of its machine.

A counter grows with every change. Each field keeps the counter of its last change, 0 while it was never set, and each host keeps the version it was written with:

- A field with a value is written to the host.
- A field that was never set leaves the file of the host alone.
- A cleared field is removed from a host that has an older version.

Deleting the login puts its four fields back to never set, so nothing is sent and the hosts keep their copy. The counter keeps growing and the plugins stay.

## Consequences

- Whoever holds the database and the master key has the token and the signing key.
- The login on a host is for the runner, but the agent runs as the same user and can read it. The environment list of record 0006, the output filter and the push check of the runner keep a secret from slipping out by accident. They are no boundary.
- One token reaches every host. Limit it to the repositories the runners need.
- A change overwrites a login that a person entered by hand on a host windkraft wrote to.
- Deleting the login ends no access. Only revoking the token at GitHub does.
