### A runner holds several accounts of Claude Code and of Codex

**Do:** Add the label `account` to the `by` clause of your own alert rules on `windkraft_runner_signed_in`. Upgrade a runner before you put a second account of Claude Code or Codex on it.
**Where:** Your alert rules, and the host of the runner
**Otherwise:** A rule that groups without the label mixes the accounts of a runner, and an older runner takes no run on the second account.
