# Codex 0.179.0 request logs

Keep completion checks. All eight `codex.sse_event` records with
`event.kind=response.completed` carried only the same `conversation.id`
for correlation. There was no request or response ID and the trace and
span IDs were empty. A receipt time or batch position changes on redelivery.
The event timestamps have no demonstrated uniqueness guarantee. Two requests
can use equal counts, so the counts cannot distinguish them from a replay.

The two files use milliseconds from each invocation. Each batch preserves
receipt order and the order of WebSocket requests and response completions
within it. Empty batches contained neither event. The recorder maps
`input_token_count`, `cached_token_count`, `cache_write_token_count`,
`output_token_count` and `reasoning_token_count` to the corresponding stdout
names. Input includes cache reads and writes. Output includes reasoning.
Both writes and reasoning were zero throughout, so these runs cannot
establish how nonzero reasoning appears.

| Turn | Completion receipts (ms) | Final stdout (ms) | Exit (ms) | Uncached input | Cache reads | Output | Weighted |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Fresh | 4028, 6028, 7028, 8619 | 8108 | 8634 | 2672 | 44795 | 93 | 5377 |
| Resume | 4029, 5029, 6030, 7751 | 7246 | 7757 | 968 | 50328 | 92 | 3944 |

Three completions arrived while work continued in each turn. The last
arrived after stdout. The sums match fresh stdout and the difference
between resumed and fresh stdout. For example, resumed input was
98,763 − 47,467 = 51,296, including 50,328 cached tokens.

## Reproduce

With the pinned CLI signed in through its file login, run from the root

```sh
python scripts/record_agent_fixtures.py --agent codex --case otlp --signed-in --yes
```

This spends model usage and replaces the pair. A temporary Codex home
links the existing login and holds the disposable thread. Each command
exports JSON logs to a new loopback port with prompt logging off. Review
the new timings, identifiers and counts before updating the expectations.
Replay offline with `go test ./internal/runner -run TestCodexOTLPCompletionFallback`.
