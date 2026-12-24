# Inbox

| Item | Action |
| --- | --- |
| Failed run | Read the reason. Find and fix the cause, not only the symptom. |
| Blocked agent | Give it what it needs, or move the task to the step that can do it. |
| Caught secret | Tell the user which login to replace. Only a person closes it in the web app. |
| Question | Answer by the rule in `SKILL.md`, or collect it for the user. |
| Item that waits on purpose for a task or a date | Hold it with the reason: `windkraft tasks hold`. |

- Do not hold an item to gain time.
- When work must wait, use a dependency (`--blocked-by`), not a hold.

## Passing on to the user

Give each item you pass on a level (`windkraft tasks pass-on --level`). Without one the user gets no push.

| Level | When |
| --- | --- |
| `important` | Work stands still until the user answers. |
| `urgent` | It cannot wait for the end of the quiet hours. The server may refuse it: then use `important`. |
| `normal` | Everything else. |

Find the commands for answering and moving with `windkraft tasks --help`.
