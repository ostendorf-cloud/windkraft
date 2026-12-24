### The orchestrator may park and start tasks

**Do:** Set `tasks` to Ask first or Never if it must not park or start tasks.
**Where:** Settings, card Orchestrator.
**Otherwise:** With `tasks` at Alone, the orchestrator parks tasks and starts the ones it filed into the backlog or parked. A park that stops a running run also needs `runs` at Alone.
