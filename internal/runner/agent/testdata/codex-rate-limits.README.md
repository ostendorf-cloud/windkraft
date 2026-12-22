<!-- SPDX-License-Identifier: Elastic-2.0 -->

# Codex app server exchanges

Recordings, all of `codex app-server` 0.179.0 after the handshake (`initialize`, then `initialized`), asked for
`account/rateLimits/read`:

- `codex-rate-limits.jsonl`: recorded on macOS, signed in, by hand by the orchestrator session. Numbers, IDs and paths are replaced by
  made-up ones. It starts with a notification (`skills/changed`) before the answer to the id 2.
- `codex-rate-limits-signed-out.jsonl`: recorded on a host without a login.

`codex-rate-limits-named-bucket.jsonl` is **not a recording**. Its answer to the id 2 is built from the schema the program writes with
`codex app-server generate-json-schema` (`GetAccountRateLimitsResponse`, `RateLimitSnapshot`, `RateLimitWindow`), with made-up numbers.
It covers what the recordings do not: a bucket with a name of its own.
