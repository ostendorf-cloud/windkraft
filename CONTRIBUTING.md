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

Each check is its own task named `check:<name>`. CI runs one job per check, named like the check. Each job is a required status of `main`.

`check:go-e2e` runs the real server, the real runner and a fake agent from a new task to done in one test binary (`internal/e2e`, build tag `e2e`). It needs PostgreSQL through Compose and `git`; the agent and `gh` are fakes. Run it alone with `task check:go-e2e`.

## Commits and pull requests

- Conventional Commit: `type(scope): subject`, at most 72 characters.
- Every commit is signed and has a `Signed-off-by` line: `git commit -s`.
- One feature per pull request, with its tests and its documentation.
- Pull requests are squash merged.
