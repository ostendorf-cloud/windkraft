<!-- SPDX-License-Identifier: Elastic-2.0 -->

# claude-status-line.json

The JSON Claude Code 2.1.345 hands to a status line command on stdin, as far as its documentation and its program show:
`rate_limits.five_hour` and `rate_limits.seven_day` with `used_percentage` and `resets_at` in Unix seconds, and
`rate_limits.seven_day_<model>` for the weekly limit of one model.

This file is **not a recording**. The host this was written on has no Claude Code login, and the program fills `rate_limits`
only for a signed-in subscription after the first answer of a session. Replace it with a recording from a signed-in host and
correct `claude_limits.go` if the names differ.
