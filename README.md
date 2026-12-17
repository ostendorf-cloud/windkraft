# windkraft

windkraft takes tasks and works on them with coding agents, unattended. A task runs through a workflow of steps: an agent step runs a session on a runner, a human step waits for you in the inbox, a check step waits for CI or merges.

windkraft is source available and self-hosted.

## Status

Early development. The server skeleton runs, every API operation answers 501.

## Quick start

You need [mise](https://mise.jdx.dev) and a container engine. The server needs PostgreSQL 18 or newer.

```sh
mise install
task up      # build the images and run the server with PostgreSQL
task down    # stop
```

The API listens on `http://localhost:8080`. Sign in locally at `http://localhost:8080/api/v1/auth/github/login`: a stand-in for GitHub approves you as `octocat`. For real GitHub see [Sign in with GitHub](docs/guides/sign-in-with-github.md). For development with reload run `task dev`. Set `COMPOSE="docker compose"` when you use Docker. All settings are in [the configuration reference](docs/reference/configuration.md).

### Run a runner

Agents work on a runner, a program on your machine that uses your git, `gh` and agent logins. Compose does not start one. Register it in the app, then run it on the host:

1. Open the app at `http://localhost:3000`, go to Runners and create a runner. Choose the agent type and the number of slots. Copy the token the app shows once.
2. Save the token and start the runner:

```sh
mkdir -p .tmp/runner && printf '%s' '<token>' > .tmp/runner/token && chmod 600 .tmp/runner/token
task dev:runner
```

The runner builds from this repository, connects to `http://localhost:8080` and keeps its clones under `.tmp/runner/work`. `bin/runner check` tells what the host still lacks. More in [the runner reference](docs/reference/runner.md).

## Licence

[Elastic License 2.0](LICENSE).
