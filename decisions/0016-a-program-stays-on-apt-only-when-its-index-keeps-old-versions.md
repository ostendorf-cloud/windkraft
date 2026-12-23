---
status: accepted
date: 2026-12-23
---

# A third party program stays on apt only when its index keeps old versions

## Context

A release pins the version of every third party program. The apt indexes of mise and of the GitHub CLI list only the newest version, so `apt-get install` of an older pin fails. A released windkraft then cannot set up a host. The index of Claude Code keeps old versions.

## Options

- The archive of the GitHub release with a pinned SHA-256, as for uv and Codex.
- The `.deb` from the pool of the apt repository of mise with a pinned checksum.
- A mirror of our own.
- Stay on apt and update the pins faster.

## Decision

A third party program is pinned in apt only when its index keeps old versions. Otherwise it comes from a release archive with a pinned checksum. mise and the GitHub CLI come from their GitHub releases. Claude Code stays on apt.

## Consequences

- A new version of such a program needs new checksums in `versions.yaml`.
- `unattended-upgrades` and `apt upgrade` do not move these programs. Set up and Update do.
- A host of an earlier release keeps the apt packages until a person removes them.
