---
status: accepted
date: 2026-12-22
---

# A runner in Kubernetes is one long running pod

## Context

A runner also runs inside a Kubernetes cluster. It keeps worktrees, tool caches and the sign-ins of the agent programs between runs. The agent programs come from their vendors, Claude Code and Antigravity are proprietary, and the image of the project is public.

## Options

| | One pod | A pod per run |
|---|---|---|
| Worktrees, caches, sign-ins | on one volume | shared storage or a restore per run |
| New code | image and chart | something that creates pods, with rights in the cluster API |
| Limits | for all runs together | per run |
| Runs apart from each other | no | yes |

For the programs: put them into the image, or download them when the pod starts.

## Decision

One long running pod with one replica, the strategy `Recreate` and one volume. It runs the same runner program with the same protocol as a host.

The published image holds no agent program. An init container downloads each chosen program at the version `internal/hosts/setup/versions.yaml` pins, checks it and mounts it read-only for the runner. The project therefore does not redistribute the programs of the vendors.

## Consequences

- No part of windkraft needs rights in the cluster API.
- The agent runs as the same user as the runner and can read its logins, as on a host.
- A run that uses up the memory can end every run of the pod.
- The first start, and a start after a new pin, needs the download servers of the vendors.
- An update of the chart ends the live runs.
