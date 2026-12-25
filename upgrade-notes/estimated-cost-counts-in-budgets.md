### Codex and Antigravity runs have an estimated cost that counts in budgets and limits

**Do:** Before the upgrade, compare the budgets of the Codex and Antigravity accounts, the cost limits of tasks and the daily limit of the orchestrator with their use so far, and raise them where needed.
**Where:** Settings, the cards Budgets, Task limits and Orchestrator, and Edit task for the limit of one task.
**Otherwise:** The upgrade gives the stored runs a cost, also those of this month. An account over its budget then starts no new run until the next UTC day or month. A task over its cost limit moves to Needs attention at its next run. The counter `windkraft_run_cost_usd_total` rises once by the estimated cost of the past runs, so an alert on its increase can fire.
