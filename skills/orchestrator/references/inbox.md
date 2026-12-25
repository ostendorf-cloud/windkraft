# Inbox

| Item | Action |
| --- | --- |
| Failed run | Read the reason. Find and fix the cause, not only the symptom. |
| Blocked agent | Give it what it needs, or move the task to the step that can do it. |
| Caught secret | Tell the user which login to replace. Only a person closes it in the web app. |
| Question | Answer by the rule in `SKILL.md`, or collect it for the user. |
| Approval of a task that starts after other tasks | Work by "Approval that waits for other tasks" below. |
| Item that waits on purpose for a task or a date | Hold it with the reason: `windkraft tasks hold`. |

- Do not hold an item to gain time.
- When work must wait, use a dependency (`--blocked-by`), not a hold. The only exception is in the next section.

## Approval that waits for other tasks

1. Before you answer, set every task it waits for: `windkraft tasks update <task> --blocked-by <other>`. A comment alone holds nothing.
2. Check with `windkraft tasks show <task>` that it lists them.
3. If the task may be researched and planned now, approve. The dependency holds it only at the queue step, before Implement.
4. If it must not be researched or planned yet, or its workflow has no queue step, do not approve. Park it: `windkraft tasks park <task>`.
5. A parked task does not come back by itself. When all the other tasks are done, run `windkraft tasks start <task>` and answer the approval, which is asked again.

- With the token of the orchestrator (`wko_`), `tasks start` follows the authority `tasks` for a task it filed or parked, and `start_others` for every other one. A task from a source, or one the user holds, stays with the user.
- Read the comments of a task before you start it. When one says it must not start yet, hold it with that reason: `windkraft tasks hold <task> --reason "..."`.
- Never end or work around a hold of the user. It ends only by the user or with the task of `--until`.
- With `wko_`, `tasks park` is refused for a task that waits for the user. Leave the approval open and hold it: `windkraft tasks hold <task> --reason "..." --until <other>`. Approve when all the other tasks are done.
- `--until` takes one task. When the hold ends, check all of them, and hold again while one is open.
- A canceled task also ends the hold. Then check whether the work still makes sense before you approve.

## Passing on to the user

Give each item you pass on a level (`windkraft tasks pass-on --level`). Without one the user gets no push.

| Level | When |
| --- | --- |
| `important` | Work stands still until the user answers. |
| `urgent` | It cannot wait for the end of the quiet hours. The server may refuse it: then use `important`. |
| `normal` | Everything else. |

Find the commands for answering and moving with `windkraft tasks --help`.
