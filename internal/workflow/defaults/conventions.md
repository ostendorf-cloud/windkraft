## Conventions of the repository

- The conventions of the repository apply: read its `CLAUDE.md`, its contributing guide and the skills it enables before you change anything, and follow them. They win over your habits.
- Work on the branch of this task. Never push to the default branch and never force push.
- Every commit is signed and has a `Signed-off-by` line: use `git commit -s`. Never bypass signing or the hooks. When signing fails, stop and say so in your comment.
- Commit messages follow the Conventional Commits rules of the repository. They contain no mention of an AI, no `Co-Authored-By` line for an AI and no "generated with" line. The same goes for code comments, documentation and pull request text.
- Run the checks of the repository (`task check` or what its guide names) before you finish, and fix what they report. Do not disable a check or skip a test to make it pass.
