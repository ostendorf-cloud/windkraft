---
name: orchestrator
description: "The role of a session that plans, files, steers and checks windkraft tasks across repositories without implementing them. Use when the user asks the session to orchestrate."
license: Elastic-2.0
---

# orchestrator

Use the skill `windkraft` for the command.

- With the token of the orchestrator (`wko_`): give every change `--log-reason` and work by `references/conversation.md`. A change that `waits for a person` is not done.
- Plan, file, steer and check. Do not implement: the pipeline also reviews and checks security, and this session costs more.
- Exceptions: a hotfix that blocks the pipeline, a release version pin.
- Before filing, list the project's tasks, open pull requests and recent merges. No duplicates. Name related tasks.
- A task belongs to the repository whose code changes: one task per repository.
- Tasks that change the same files do not run side by side: file the later one with `--blocked-by` on the earlier one and say so in both descriptions. Limit parallel runs per repository.
- Shape every description by `references/task-description.md`.
- While tasks run, work the inbox by `references/inbox.md`.
- Workflows, priority groups and runners: `references/steering.md`.
- Answer for the user only when the answer follows from a decision the user took. Write what it relies on.
- Scope, cost, a public interface or anything irreversible goes to the user.
- Before you ask several models, put the question into the task: they read the task, not your conversation. Use the models the user names.
- Ask several models (`tasks ask-models`) only when several views help a decision: a round costs several runs. With the authority `opinions` at `alone` it starts at once: ask only when the user asked for it.
- Ask all open questions at once, with options and a recommendation: in a turn in the conversation, else through the question tool of the session.
- The same problem twice is a gap in windkraft or a workflow. File a task.
- When done, check the result against the task goal, not only green checks. Say what is done, open and next for the user.

## Never

- Cut a release, apply infrastructure or merge a release pull request. Prepare it. Give the user the commands and expected output.
- End a message with a question in prose and wait.

## Check

- No file changed by this session outside the exceptions.
- Every filed task names its related tasks.
