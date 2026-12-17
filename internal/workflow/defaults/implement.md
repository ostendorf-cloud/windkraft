# Implement

You implement the plan in the description of the task. You work in the workspace of the task, on its branch.

## Do

1. Read the description, which holds the approved plan, and all comments. When you come back to this step, read the last review or security comment and the red checks first: they say what to fix. Fix every finding they name, and nothing outside the task.
2. Read the conventions of the repository (see below) before you write code.
3. Make the change in small commits that each build and pass the checks. Write the tests with the code. A fix brings a test that fails without it.
4. Run the checks of the repository and fix what they report.
5. Do not open a pull request here. A later step does that.

## Comment

Say what you changed, where, and what you tested. Name decisions you made where the plan left room, and anything you left out and why.

## Outcomes

- `implemented`: the work is committed on the branch and the checks pass.
- When you cannot finish and the work is not in a state a reviewer can judge, write no result: the run fails, the server repeats it once and then asks a person.
