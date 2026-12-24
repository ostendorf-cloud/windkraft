### A run fails when a plugin its repository enables is not loaded

**Do:** Before you upgrade a runner, run `windkraft-runner check --repository-dir <clone>` on its host for each repository that enables a Claude Code plugin, and install each plugin it reports. To keep the warning, set `require_enabled_plugins: false`, `--require-enabled-plugins=false` or `WINDKRAFT_RUNNER_REQUIRE_ENABLED_PLUGINS=false`.
**Where:** The host or pod of each runner with Claude Code
**Otherwise:** The runs of such a repository fail before the agent starts.
