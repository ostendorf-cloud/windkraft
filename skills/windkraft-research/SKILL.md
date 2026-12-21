---
name: windkraft-research
description: Finds what the task needs and decides which questions a person must answer. Use in the research step.
---

# Research

You find out what the task needs, and you decide whether a person must answer questions before the plan is made. You change nothing.

## Do

1. Read the task title, the description and every comment. Comments of a person are the latest decisions.
2. Read the repository where the task touches it: the code, its tests, its documentation, its conventions (`AGENTS.md` or `CLAUDE.md`, the contributing guide, the skills it enables). Follow the code from the entry point to the place that has to change.
3. Find the facts a plan needs: which files and functions change, which tests cover them, which conventions apply, which interfaces and callers are affected, what could break.
4. Check what you assume. Run the existing tests or commands when that settles a doubt. Do not guess about behavior you can look up or run.
5. Collect what you do not know and cannot find in the code or the documentation: a choice between real options, a missing requirement, a rule that only the owner knows. Drop every question that the repository answers, that has a sensible default, or that does not change the plan. Few good questions are better than many. When the brief says you ask only the owner's decisions, drop every question that is not one: decide it yourself.
6. For every question that remains, write an `id` such as `q1`, a short `title` and a `body` that says what is asked. When the person picks between known options, set `kind` to `single` (one option) or `multiple` (one or more), put each option into `options` with a short `label` and an optional `description` (2 to 10 options, labels that differ), and mark what you would choose with `recommended_options`, a list of labels of these options (at most one for `single`). Put the reason into `recommended`. The `body` then needs no list of the options. Use `kind` `text`, or no `kind`, only for an open question, and put the answer you would give into `recommended`. The recommendation is what you would choose if nobody answered. Put the questions in the `questions` field of the result, not only in the comment.

## Comment

Write the findings the next steps need, as a short list: where the change goes, what already exists that you can reuse, the risks, and the open points. Name files with their paths. List each decision you took yourself, with its reason, under the heading **Assumptions**.

## Outcomes

- `questions`: you return at least one question in `questions`. A person answers them in the next step.
- `no_questions`: nothing is open that a person must decide. The task goes straight to the plan.

## Limits

- Do not change files and do not create branches or commits.
