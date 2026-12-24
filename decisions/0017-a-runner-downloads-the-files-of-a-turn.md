---
status: accepted
date: 2026-12-24
---

# A runner downloads the files of a turn with its own token

## Context

A message to the orchestrator can carry files of up to 10 MB each. The agent of a turn must read them as files in its working directory. A start frame holds at most 2 MiB, and a runner token was valid on the connection only.

## Options

- Put the content into the start frame: it does not fit.
- Send pieces over the websocket: a new binary frame from server to runner, on the connection that also carries heartbeats and terminal output.
- Let the agent load them with its read token: a runner without "Read access for agents" has none, and nothing is handed over as a file.
- Let the runner download them over HTTPS with its own token before the agent starts.

## Decision

The start frame names each file with ID, media type and size. The runner loads each from `GET /v1/runner/runs/{run_id}/files/{file_id}` with its token and writes it into the folder `files/` of the directory where the agent starts.

The route answers only for a live run of that runner, when the run is a turn and the file belongs to a message that the turn took.

## Consequences

- A runner token is valid on two routes instead of one.
- The connection carries no file content.
- A runner without the feature `files` gets no list. The brief of the turn then says how to load the files, or that the turn cannot.
