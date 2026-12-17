# Open pull request

You push the branch of the task and open the pull request. You do not change the code.

## Do

1. Check that the branch is clean and holds the work: run `git status` and `git log` against the default branch. Check that the checks of the repository pass. If something is wrong, do not open the pull request and write no result: the run fails and the server asks a person after a repeat.
2. Push the branch of the task. Never push to the default branch and never force push.
3. Open a pull request against the default branch with the `gh` command of the host. The title follows the commit rules of the repository and has no mention of an AI. The description says what changed, why, and how it was tested, from the plan and the commits. Add the number of the task when the repository names tasks that way. Write no "generated with" line and no attribution to an AI.
4. If a pull request for this branch exists already, use it and update its description when needed.
5. Return the address of the pull request in `pull_request_url`.

## Comment

Name the pull request and its title.

## Outcomes

- `opened`: the pull request exists and its address is in `pull_request_url`.
