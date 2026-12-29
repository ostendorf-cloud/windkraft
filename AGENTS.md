# Agents

A feature always covers every component the repository has: app, API, command line tool, docs, landing page and tests.
Change all of them in the same pull request, or say in the pull request why one stays.

## What belongs to a feature

- `api/openapi.yaml`, with the server and client code generated again (`task generate`).
- The server (`internal/…`), with a new migration in `internal/db` when the data changes.
- The web app `apps/app`: English and German, light and dark, usable at phone width.
- The command line tool `internal/cli` (`cmd/windkraft`) and the MCP tools `internal/mcpserver`.
- The runner `internal/runner`, the chart `charts/windkraft` and the settings `internal/settings`, when the feature touches them.
- `docs/` and `docs/de/`: they mirror each other and stay true after the change.
- The landing page `apps/landing`, when the feature is a reason to use windkraft or changes something the page claims.
- Tests: Go, the web app, the browser suites (`e2e` mock, `e2e-real`, `internal/e2e`), and a test that fails without the fix.

## Rules you cannot see in the code

- Others use windkraft too. Nothing may assume this owner, their repositories, hosts or addresses (pull request 132).
- No new mechanism without the owner. Ask in the result and do not build one (core rules, `decisions/`).
- Tests leave the run around them alone: no `WINDKRAFT_*` or `GIT_*` variables (`testutil.Main` and `testutil.ClearEnvironment` clear them in Go, `tests/clean_environment.py` in Python), no result file, no fixed port or shared folder that another run on the host also uses (pull request 147, task #582).
- Every list keeps a long, unbroken title inside its row (task #764).
- After a rebase, generate the generated files again instead of merging them by hand.
- The quick compile check after a rebase is `go vet -tags e2e,hostsetup ./...` and `task check:web-typecheck check:landing-typecheck check:docs-typecheck`.
- Name a new migration `<version>_<name>.sql`. The version is the output of `date -u +%Y%m%d%H%M%S`, from the real clock and not rounded (task #1423).
- A migration with a running number keeps it. Only when `main` already has that number, it gets a timestamp instead.
- A database can apply migrations in another order than their versions. A migration relies only on migrations that `main` already has.
- A new migration may have a lower version than one on `main` only when no migration on `main` with a higher version touches a table, constraint, index, function, other object or data that it touches. Reading counts as touching, and so does a foreign key to a table. Otherwise it gets a new timestamp. `TestMigrationsGiveOneSchemaInEitherOrder` compares the schema of both orders, not the data.
- Build output goes to `bin/` or `.tmp/` and is never committed (task #589).
- No agent approves a concept, in no client (`decisions/0002`).
- [`apps/app/i18n/AGENTS.md`](apps/app/i18n/AGENTS.md) is the list of German words for the app, the landing page and the docs.

## Where the rest is

- [`CONCEPT.md`](CONCEPT.md) describes the product and the scope of the Default workflow.
- [`CONTRIBUTING.md`](CONTRIBUTING.md): setup, checks, commits, pull requests, releases.
- [`decisions/`](decisions/): read a record before you change what it covers.
- [`internal/workflow/builtin/`](internal/workflow/builtin/): the built-in workflows with the rules and instructions of the agent steps.
