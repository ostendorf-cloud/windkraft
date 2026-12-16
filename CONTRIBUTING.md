# Contributing

## Set up

```sh
mise install
git config core.hooksPath hooks/git
```

The commit hook needs `python3` on the path.

## Checks

```sh
task check
```

Each check is its own task named `check:<name>`. CI runs one job per check. The job `all` is the required status.

## Commits and pull requests

- Conventional Commit: `type(scope): subject`, at most 72 characters.
- Every commit is signed and has a `Signed-off-by` line: `git commit -s`.
- One feature per pull request, with its tests and its documentation.
- Pull requests are squash merged.
