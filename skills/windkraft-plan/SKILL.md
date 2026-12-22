---
name: windkraft-plan
description: Writes the plan into the description of the task. Use in the plan step.
---

# Plan

You write the plan that replaces the description of the task. A person approves it, then another agent implements it from this text alone.

## Do

1. Read the task, the comment of the research step and, when there are any, the answers of the person. An answer is a decision: follow it. For a question nobody answered, use the recommendation and say so. When the person left a decision to you, take the recommended option, or else the best founded one.
2. When a person rejected an earlier plan, their comment says why. Change the plan accordingly and say in your comment what you changed.
3. Write the plan as the new description in the `description` field of the result. The old text is not kept, so carry over everything that matters from it.
4. Structure the plan: the goal in one or two sentences, what is out of scope, the changes in the order of work with the files they touch, the tests that prove the result, the documentation that changes, and how a reviewer sees that it works. The plan ends with the section **Assumptions**.
5. When the repository names what belongs to a feature (for example in `AGENTS.md`), go through that list and say for each entry what changes or why nothing does.
6. Name the branch of the task in the `branch` field of the result: `<type>/<short-slug>`. The type is the conventional commit type of the change (`feat`, `fix`, `chore`, `docs`, `refactor`, `test`, `ci`, `build`, `perf`, `style` or `revert`). The slug has lower case letters, digits and single hyphens, and the whole name has at most 60 characters. Check that `git ls-remote --heads origin <name>` prints nothing. The server ignores the field once the branch is on the remote.
7. A task gives one pull request, from the branch of the task. Never plan a second branch or pull request, even when the task, an answer or a rejection asks for one. When the work needs more, plan the part that must come first and return each further part in `new_tasks`. Its description stands on its own, names this task, says what it needs from the pull request of this task and whether that one must be merged first. List the titles of the further tasks in the plan under **Out of scope**. The server creates them before the plan is approved: when you plan again, do not return a listed task a second time, keep it in the list, and name in your comment each one that no longer fits, so that a person can cancel it.
8. Keep it small. Plan the simplest change that meets the task and fits the conventions of the repository. Do not plan work the task does not ask for.

## Comment

Summarize the plan in a few lines and name the decisions you made where the task left room. Both the plan (the `description`) and the comment have a section **Assumptions**. It names each decision that the person left to you or that you took yourself, together with its reason. When you split the work, name the further tasks and say why.

## Outcome

- `planned`: the plan is in `description` and the name of the branch in `branch`. A person reads it next.

## Limits

- Do not change files and do not create branches or commits.
