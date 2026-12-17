# Configuration

The server reads its settings from environment variables once at start. It validates them and exits with a message when one is wrong. Every variable has the prefix `WINDKRAFT_`.

A secret can also come from a file: set `WINDKRAFT_<NAME>_FILE` to the path of a file that holds the value. The server trims white space around the content. Set either the variable or the `_FILE` variable, not both.

| Variable | Default | Required | Description |
|---|---|---|---|
| `WINDKRAFT_LISTEN_ADDR` | `:8080` | no | Address of the API, as `host:port` or `:port`. |
| `WINDKRAFT_METRICS_ADDR` | `:9090` | no | Address of the Prometheus metrics endpoint `/metrics`. It must differ from the API address. Keep it off the public network. |
| `WINDKRAFT_DATABASE_URL` | none | yes | Connection string of PostgreSQL, for example `postgres://user:password@host:5432/windkraft`. A secret: also readable from `WINDKRAFT_DATABASE_URL_FILE`. |
| `WINDKRAFT_ALLOWED_ORIGINS` | none | yes for `serve` | Comma separated origins of the web app, for example `https://app.example.com`. Write the origin as a browser sends it: without the default port and without a trailing dot. A writing request and a websocket upgrade of the web app must carry one of them in `Origin`. The runner connection is exempt. The server answers CORS requests with credentials for these origins only. |
| `WINDKRAFT_ALLOWED_HOSTS` | none | yes for `serve` | Comma separated host names the API answers to, for example `api.example.com`. An entry without a port matches every port, a trailing dot is not allowed. Another `Host` is answered with 421. `/healthz` and `/readyz` are exempt. |
| `WINDKRAFT_SHUTDOWN_DRAIN_DELAY` | `0s` | no | How long the server waits between failing `/readyz` and closing the listener, up to `60s`. Set it to the time a load balancer needs to notice, for example `10s`. Running requests then get 25 seconds more to finish. |
| `WINDKRAFT_LOG_LEVEL` | `info` | no | `debug`, `info`, `warn` or `error`. |

The web app and the API may use different hosts, for example `app.example.com` and `api.example.com`. Both must end in the same registrable domain.

## Commands

One binary, three commands.

| Command | What it does |
|---|---|
| `server serve` | Runs the API and the metrics endpoint. Stops cleanly on `SIGTERM` within 25 seconds: `/readyz` answers 503 at once and running requests finish. A second signal ends the process at once. |
| `server migrate` | Applies the database migrations and exits. Run it before a new version starts. |
| `server healthcheck` | Calls `/healthz` on its own listen address. Exit code 0 means healthy. The container health check uses it. It reads only `WINDKRAFT_LISTEN_ADDR`. |
| `server version` | Prints the version and the revision of the build. |

## Endpoints

| Path | Port | Purpose |
|---|---|---|
| `/api/v1/...` | API | The API of the contract in `api/openapi.yaml`. |
| `/healthz` | API | The process lives. No sign-in. |
| `/readyz` | API | The database answers and the server is not shutting down. No sign-in. |
| `/metrics` | metrics | Prometheus metrics. |

Error answers and their statuses are listed in [errors](errors.md).

## Local ports

The local environment binds every port to `127.0.0.1`: PostgreSQL `5432`, API `8080`, metrics `9090`. Set `POSTGRES_PORT`, `API_PORT` or `METRICS_PORT` to publish another host port.
