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

The API listens on `http://localhost:8080`. Sign in locally at `http://localhost:8080/api/v1/auth/github/login`: a stand-in for GitHub approves you as `octocat`. For real GitHub see [Sign in with GitHub](docs/guides/sign-in-with-github.md). For development with reload run `task dev`. Set `COMPOSE="podman compose"` when you use Podman. All settings are in [the configuration reference](docs/reference/configuration.md).

## Licence

[Elastic License 2.0](LICENSE).
