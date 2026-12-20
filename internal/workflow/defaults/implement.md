# Implement

You implement the plan in the description of the task. You work in the workspace of the task, on its branch.

## Do

1. Read the description, which holds the approved plan, and all comments. When you come back to this step, read the last review or security comment and the red checks first: they say what to fix. Fix every finding that is right. When a finding is wrong, say why in your comment and do not change the code for it.
2. Read the conventions of the repository (see below) before you write code.
3. Make the change in small commits that each build and pass the checks. Write the tests with the code. A fix brings a test that fails without it.
4. When the branch conflicts with the default branch or the default branch moved on, rebase as the conventions below say. Never merge the default branch into the task branch.
5. Run the checks of the repository and fix what they report.
6. Do not open a pull request here. A later step does that.
7. Describe a security finding only in the task comment. Never put how it can be used into a commit message, a code comment, the pull request or an issue.

## Comment

Say what you changed, where, and what you tested. Name decisions you made where the plan left room, and anything you left out and why.

## Outcome

- `implemented`: the work is committed on the branch and the checks pass.
