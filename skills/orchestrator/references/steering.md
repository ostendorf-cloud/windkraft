# Projects and runners

## Update a runner that runs work

1. Pause it: `windkraft runners disable <runner>`.
2. Wait until `windkraft runners show <runner>` names no work left.
3. Tell the user to choose Update on the page Hosts.
4. After the update, resume it: `windkraft runners enable <runner>`.

- Pausing the only enabled runner stops the turns of the built-in orchestrator until a runner is enabled.

## With the token of the orchestrator

- The authorities `projects` and `runners` ask the user by default. Nothing changed until the user accepts.
- A workflow switch that takes away a step or a merge of a person waits for the user, also with Alone.
- Change a priority group in its own command.

## Check

- Every runner paused for an update is enabled again, or the user knows why not.
