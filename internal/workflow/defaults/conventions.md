## Conventions of the repository

- The conventions of the repository apply: read its `CLAUDE.md`, its contributing guide and the skills it enables before you change anything, and follow them. They win over your habits.
- Work on the branch of this task. Never push to the default branch. The branch of this task is yours: after a rebase onto the default branch or after you reworded or squashed its commits, push it with `git push --force-with-lease`. Never force push any other branch, and never force without the lease.
- When the default branch moved on, rebase the branch of this task onto it and resolve the conflicts. Never merge the default branch into the task branch. After the rebase, generate what the repository generates again, run the checks and push with the lease.
- Follow the commit rules of the repository. When it asks for signed and signed-off commits, use `git commit -s -S` and verify the signature. Never bypass signing or a hook. When signing fails, end with the outcome `blocked` and say so in your comment.
- No AI attribution: no `Co-Authored-By` line for an AI, no "generated with" line and no AI named as author in a commit, a pull request or a file. The word itself is fine where the work is about it.
- Run the checks of the repository (`task check` or what its guide names) and fix what they report. Do not disable a check or skip a test to make it pass.
