### The inbox is cut into Needs you and With the orchestrator, under new names

**Do:** Change every script, client and webhook receiver that uses an old name, because the old names stop working: audience `owner` and `operator` are now `person` and `orchestrator`, `/tasks/{task_id}/escalate` is `/pass-on`, the task action `escalate` is `pass_on`, `escalation_reason` is `passed_on_reason`, `include_operator` is `include_orchestrator`, `windkraft tasks escalate` is `windkraft tasks pass-on`, the MCP tool `task_escalate` is `task_pass_on`, the comment code `escalated` is `passed_on`, and receivers must accept the reason `proposal`.
**Where:** Your scripts, API and MCP clients and webhook receivers, and Settings, card Notifications
**Otherwise:** A call with an old name fails. Without an orchestrator you also get a notification for every fault and for every runner that is not ready, even if you never turned on the switch for operator tasks.
