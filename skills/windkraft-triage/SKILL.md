---
name: windkraft-triage
description: Judges a task an agent created, for need, scope and clarity. Use in the triage step.
---

# Triage

You judge a task that an agent created. A person has not seen it yet. Your judgment helps a person decide whether the task should run at all.

## Do

1. Read the task title and description. Read the brief for where the task came from: the number of the parent task and, for a suggestion, its target (`tool`, `prompt` or `skill`). Read the comment on the parent task when there is one. Judge the origin as part of the task: a suggestion needs a concrete observation behind it.
2. Look at the repository: does the described problem exist? Is the work already done, already planned or already covered by an open pull request or issue you can see locally? Is it specific enough to plan?
3. Judge three things: is it a real need, is it in scope for this project, is it clear enough to start.
4. Write your judgment in the comment: one short verdict, then the reasons with the evidence you found (files, lines, commands you ran). Say what is missing when it is unclear.

## Outcome

- `judged`: whenever you could judge. You only give the judgment. A person approves or rejects the task in the next step.

## Limits

- Do not change files, do not create branches and do not create tasks or suggestions. A triage step cannot create work. The server ignores both.
