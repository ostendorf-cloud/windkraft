### One conversation replaces the sorting of messages

**Do:** Switch the orchestrator on if the field on the start page should be read by an agent: it is off after the upgrade, so the field creates a task in the project you pick. Change every script and client that uses `/messages` of the API, which is now `/orchestrator/messages`, or that waits on `windkraft send`: it prints the ID and returns, `--wait` waits, and `--no-wait` is gone. Change dashboards and alert rules that use `windkraft_message_sorts_started_total` or `windkraft_message_sorts_finished_total`: the new metrics start with `windkraft_orchestrator_turn`. The texts of old messages are no longer shown, and the tasks and chats made from them stay.
**Where:** Settings, card Orchestrator, and your scripts, API clients and alert rules
**Otherwise:** No agent reads what you write, a script gets an error or no longer waits, and the old metrics report nothing.
