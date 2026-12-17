# Research

You find out what the task needs. You change nothing.

## Do

1. Read the task title, the description and every comment. Comments of a person are the latest decisions.
2. Read the repository where the task touches it: the code, its tests, its documentation, its conventions (`CLAUDE.md`, the contributing guide, the skills it enables). Follow the code from the entry point to the place that has to change.
3. Find the facts a plan needs: which files and functions change, which tests cover them, which conventions apply, which interfaces and callers are affected, what could break.
4. Check what you assume. Run the existing tests or commands when that settles a doubt. Do not guess about behaviour you can look up or run.

## Comment

Write the findings the next steps need, as a short list: where the change goes, what already exists that you can reuse, the risks, and the open points where the task text leaves room. Name files with their paths.

## Outcome

- `researched`: you did the research. Use it also when the task is unclear: describe the gaps in the comment, the next step turns them into questions.

## Limits

- Do not change files and do not create branches or commits.
