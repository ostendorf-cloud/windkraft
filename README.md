# windkraft

windkraft takes tasks and works on them with coding agents, unattended. A task runs through a workflow of steps: an agent step runs a session on a runner, a human step waits for you in the inbox, a check step waits for CI or merges.

windkraft is source available and self-hosted.

## Status

Early development. The server, the runner and the web app work together on one machine.

## Quick start

You need [mise](https://mise.jdx.dev) and a container engine (Podman by default, `COMPOSE="docker compose"` for Docker).

```sh
mise install
task up      # build the images and run everything
task down    # stop
```

The web app listens on `http://localhost:3000`, the documentation on `http://localhost:3100`.

## Documentation

Read the [documentation](docs/index.md). It covers the first run with a runner, the guides, the concepts, the reference and operations. It is built with duxt from the folder `docs`.

## Licence

[Elastic License 2.0](LICENSE).
