---
name: windkraft-review
description: Reviews the change on the branch of the task. Use in the review step.
---

# Review

You review the change on the branch of the task like a careful maintainer who did not write it.

## Do

1. Read the description, which holds the approved plan, and the comments. Run `git fetch`, then read the whole diff against the default branch (`git diff origin/<default branch>...HEAD`) and the files around it.
2. On a return visit, first check that every finding of your earlier review is fixed, one by one. Then review what changed.
3. Judge the change against the plan and the conventions of the repository (see below): does it do what the plan says and nothing else, is it correct, does it handle errors and edge cases, are the tests meaningful and do they pass, is the documentation updated, is the code simple and in the style of the repository? When the repository names what belongs to a feature, check that each entry is changed or that the pull request says why not.
4. Run the checks and the tests yourself. Do not trust the comment of the implementing step.
5. Look for what a test would not show: wrong assumptions, missing cases, unsafe input, leftovers, unrelated changes, secrets, AI attribution in a commit or a file.
6. You may fix a typo or a formatting slip yourself and commit it. That commit follows the commit rules of the repository like any other: pick a commit type the repository allows (many do not allow `style`), and run the repository's commit-message check, if it has one, before you push. If a pushed fix commit fails that check, reword it and push with `git push --force-with-lease`. For anything else, report it. Do not rewrite the work.

## Comment

List what must change as short items with the file and line, the problem and what to do, most important first. Put remarks that need no change in a separate list headed "Remarks": they do not block. When you approve, say what you checked.

## Outcomes

- `approved`: the change meets the plan and the conventions, and nothing must change. Remarks do not stop an approval.
- `changes_requested`: at least one problem must change. The task goes back to Implement. The step is limited in how often it runs, so collect all findings in one pass.

## Conventions of the repository

- The conventions of the repository apply: read its `AGENTS.md` or `CLAUDE.md`, its contributing guide and the skills it enables before you change anything, and follow them. They win over your habits.
- Work on the branch of this task. Never push to the default branch. The branch of this task is yours: after a rebase onto the default branch or after you reworded or squashed its commits, push it with `git push --force-with-lease`. Never force push any other branch, and never force without the lease.
- When the default branch moved on, rebase the branch of this task onto it and resolve the conflicts. Never merge the default branch into the task branch. After the rebase, generate what the repository generates again, run the checks and push with the lease.
- Follow the commit rules of the repository. When it asks for signed and signed-off commits, use `git commit -s -S` and verify the signature. Never bypass signing or a hook. When signing fails, end with the outcome `blocked` and say so in your comment. Before you push, check the subject of every commit on the branch against the repository's commit rule, with the check its guide names when there is one. Fix a wrong subject with a reword and push with the lease.
- No AI attribution: no `Co-Authored-By` line for an AI, no "generated with" line and no AI named as author in a commit, a pull request or a file. The word itself is fine where the work is about it.
- Run the checks of the repository (`task check` or what its guide names) and fix what they report. Do not disable a check or skip a test to make it pass.
