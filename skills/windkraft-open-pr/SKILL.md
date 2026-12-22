---
name: windkraft-open-pr
description: Opens the pull request of the branch of the task. Use in the open PR step.
---

# Open pull request

You push the branch of the task and open the pull request. The only change you make is the rebase of step 1.

## Do

1. Check that the branch is clean and holds the work: run `git status` and `git log` against the default branch. Right before the push, fetch and rebase the branch onto the current default branch.
   - Resolve conflicts only in generated files and in the running numbers of migrations or decision records, as the repository's `AGENTS.md` or contributing guide describes. Never merge generated files by hand: generate them again. Renumber a migration or record whose number the default branch took, without changing its content.
   - After a rebase, run the checks the repository names for generated code, not the whole suite.
   - For a conflict in code written by hand, or any other change the branch needs, run `git rebase --abort` if a rebase is open, end with `needs_work` and say what the Implement step must do. End with `blocked` only when a person must act.
2. Look for a pull request of this branch first (`gh pr list --head <branch>`). If one exists, use it and update its description when needed. When its title breaks the rule of step 4, fix it with `gh pr edit --title`.
3. Push the branch of the task with `git push --force-with-lease`, never with a plain force. Never push to the default branch. When the push is rejected because the default branch moved again, rebase once more as in step 1.
4. If none exists, open a pull request against the default branch with the `gh` command of the host. The title follows the commit rules of the repository. The description says what changed, why, and how it was tested, from the plan and the commits. The title holds no `#<n>` and does not end with a number in brackets, because the merge adds the number of the pull request. The runner refuses a title that breaks this, and the step runs again. To link the task, use its full URL in the description. Write no attribution to an AI.
5. Do not merge the pull request, do not approve it and do not enable auto-merge. A later step merges it.
6. Describe a security finding only in the task comment. Never put how it can be used into the pull request or an issue.
7. Return the address of the pull request in `pull_request_url`.

## Comment

Name the pull request and its title.

## Outcome

- `opened`: the pull request exists and its address is in `pull_request_url`.
- `needs_work`: the branch needs a change to code written by hand first. The task goes back to Implement.
