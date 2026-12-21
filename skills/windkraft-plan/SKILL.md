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
6. Keep it small. Plan the simplest change that meets the task and fits the conventions of the repository. Do not plan work the task does not ask for.

## Comment

Summarize the plan in a few lines and name the decisions you made where the task left room. Both the plan (the `description`) and the comment have a section **Assumptions**. It names each decision that the person left to you or that you took yourself, together with its reason.

## Outcome

- `planned`: the plan is in `description`. A person reads it next.

## Limits

- Do not change files and do not create branches or commits.
