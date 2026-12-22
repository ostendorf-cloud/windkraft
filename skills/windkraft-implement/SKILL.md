---
name: windkraft-implement
description: Implements the approved plan on the branch of the task. Use in the implement step.
---

# Implement

You implement the plan in the description of the task. You work in the workspace of the task, on its branch.

## Do

1. Read the description, which holds the approved plan, and all comments. When you come back to this step, read the last review or security comment and the red checks first: they say what to fix. Fix every finding that is right. When a finding is wrong, say why in your comment and do not change the code for it. When the brief has the section "Why this step runs again", that result is the work of this run. Fix each item that is right and commit. Answer each item that is wrong in your comment. When no item needs a change, for example a check was red because of a flaky test or an outage, end with `blocked`, answer each item and say why no commit cures it, so that a person can retry the check: the server does not accept `implemented` without a new commit after a return. "Nothing new from people" is never a reason to end without work.
2. Read the conventions of the repository (see below) before you write code.
3. Make the change in small commits that each build and pass the checks. Write the tests with the code. A fix brings a test that fails without it.
4. When the branch conflicts with the default branch or the default branch moved on, rebase as the conventions below say. Never merge the default branch into the task branch. On a return that only asks for a rebase, rebase and generate again, and change nothing else: the server keeps the approvals while the change written by hand is the same.
5. Run the checks of the repository and fix what they report.
6. Do not open a pull request here. A later step does that.
7. Describe a security finding only in the task comment. Never put how it can be used into a commit message, a code comment, the pull request or an issue.

## Comment

Say what you changed, where, and what you tested. Name decisions you made where the plan left room, and anything you left out and why.

## Outcome

- `implemented`: the work is committed on the branch and the checks pass.

## Conventions of the repository

- The conventions of the repository apply: read its `AGENTS.md` or `CLAUDE.md`, its contributing guide and the skills it enables before you change anything, and follow them. They win over your habits.
- Work on the branch of this task. Never push to the default branch. The branch of this task is yours: after a rebase onto the default branch or after you reworded or squashed its commits, push it with `git push --force-with-lease`. Never force push any other branch, and never force without the lease.
- When the default branch moved on, rebase the branch of this task onto it and resolve the conflicts. Never merge the default branch into the task branch. After the rebase, generate what the repository generates again, run the checks and push with the lease.
- Follow the commit rules of the repository. When it asks for signed and signed-off commits, use `git commit -s -S` and verify the signature. Never bypass signing or a hook. When signing fails, end with the outcome `blocked` and say so in your comment. Before you push, check the subject of every commit on the branch against the repository's commit rule, with the check its guide names when there is one. Fix a wrong subject with a reword and push with the lease. A commit subject never holds a task number (`#<n>`).
- No AI attribution: no `Co-Authored-By` line for an AI, no "generated with" line and no AI named as author in a commit, a pull request or a file. The word itself is fine where the work is about it.
- Run the checks of the repository (`task check` or what its guide names) and fix what they report. Do not disable a check or skip a test to make it pass.
