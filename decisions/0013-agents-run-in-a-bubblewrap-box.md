---
status: accepted
date: 2026-12-22
---

# Agents run in a bubblewrap box

## Context

An agent ran as the user of the runner. It could read the login of `gh`, the signing key, the token of the runner, the logins of the other agent programs and the files of other tasks, and it could leave hooks or settings in the shared clone that the runner ran later. Text of a task or a repository steers an agent. The owner asked for a boundary, and later added that a run must not read, write or start files of another run on the same host.

## Options

- Its own user of the system per runner or per run. It needs root at run time and moves every login.
- A container per run. It needs a container engine on the host and an image with the tools of every repository.
- Landlock. It restricts files without a new root, but cannot give each run its own home, `/tmp` or process list.
- bubblewrap: unprivileged user, process and mount namespaces that show only listed paths.

## Decision

On Linux each agent runs in a box that bubblewrap builds. Programs that run what a repository says (`mise install`, the list of plugins) run in it too. The part that starts the box is small and can be replaced.

- The box has its own home, kept per task, and shows the system read-only, the clone, the output folder of the run and the caches of the repository.
- The runner fetches and pushes in a bare mirror that a box only reads. It never runs git in a directory an agent writes. Work leaves a box as a git bundle.
- Who signs: commits stay under the name of the user of the runner, never a bot. The runner holds the key and serves an SSH agent that signs git commits and tags only. GPG signing does not work in the box.
- The agent reads the login of its own program, which it needs to work. It gets the GitHub token in its environment until a later task replaces it.
- The network of an agent is that of the host. The box in which the runner runs git in a clone has none.
- A runner that cannot build the box refuses runs. A setting of the runner allows work without it, and the app shows that.

The owner chose bubblewrap without Landlock, the logins an agent may read, the names on commits, refusing by default and closing the escape through the shared clone.

## Consequences

- A Linux host needs bubblewrap and a system that lets the runner create user namespaces. The systemd unit cannot use `RestrictSUIDSGID` or `ProtectKernelTunables`.
- What the box does not stop: use of the GitHub token and of the provider login, the network including services on the loopback of the host, and faults of the kernel.
- macOS has no box.
