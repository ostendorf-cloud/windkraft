<!-- SPDX-License-Identifier: Elastic-2.0 -->

# Codex app server exchanges

`codex-rate-limits-signed-out.jsonl` is recorded: `codex app-server` 0.179.0 on a host without a login, asked for
`account/rateLimits/read` after the handshake (`initialize`, then `initialized`).

`codex-rate-limits.jsonl` is **not a recording**: the host has no Codex login. Its answer to the id 2 is built from the schema the
program writes with `codex app-server generate-json-schema` (`GetAccountRateLimitsResponse`, `RateLimitSnapshot`,
`RateLimitWindow`), with made-up numbers. Replace it with a recording from a signed-in host.
