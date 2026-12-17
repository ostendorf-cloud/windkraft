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
| `WINDKRAFT_GITHUB_CLIENT_ID` | none | yes for `serve` | Client ID of the GitHub OAuth App. See [Sign in with GitHub](../guides/sign-in-with-github.md). |
| `WINDKRAFT_GITHUB_CLIENT_SECRET` | none | yes for `serve` | Client secret of the GitHub OAuth App. A secret: also readable from `WINDKRAFT_GITHUB_CLIENT_SECRET_FILE`. |
| `WINDKRAFT_ALLOWED_LOGINS` | none | yes for `serve` | Comma separated GitHub logins that may sign in, for example `octocat,hubot`. Case does not matter. Any other login is refused. A person removed from the list loses the session at the next request. |
| `WINDKRAFT_PUBLIC_API_URL` | none | yes for `serve` | Public base URL of the API, for example `https://api.example.com`. The callback URL registered at GitHub is this value plus `/api/v1/auth/github/callback`. It must use `https`. |
| `WINDKRAFT_SESSION_LIFETIME` | `720h` | no | Absolute lifetime of a session, 30 days by default. A duration like `48h`, from `1m` to `8760h`. |
| `WINDKRAFT_SESSION_IDLE_TIMEOUT` | `168h` | no | A session that was not used for this long ends, 7 days by default. It must not be longer than the lifetime. |
| `WINDKRAFT_GITHUB_AUTHORIZE_URL` | `https://github.com/login/oauth/authorize` | no | The authorize endpoint the browser is sent to. Replace it only to use a stand-in for GitHub. |
| `WINDKRAFT_GITHUB_TOKEN_URL` | `https://github.com/login/oauth/access_token` | no | The token endpoint the server calls. |
| `WINDKRAFT_GITHUB_USER_URL` | `https://api.github.com/user` | no | The user endpoint the server calls. |
| `WINDKRAFT_CLIENT_IP_HEADER` | none | no | Name of a header a trusted proxy sets to the address of the client, for example `CF-Connecting-IP`. The rate limit of the login routes counts per client address. Without it the server uses the address of the connection, which behind a proxy is the proxy. For a header with a list, such as `X-Forwarded-For`, the last entry counts. Set it only when a proxy you control overwrites the header. |
| `WINDKRAFT_INSECURE_COOKIES` | `false` | no | Local development only. Turns the `__Host-` prefix and the `Secure` flag of the cookies off, so they work over plain `http`, and allows `http` URLs for the three GitHub endpoints. The server refuses to start unless every origin in `WINDKRAFT_ALLOWED_ORIGINS` and `WINDKRAFT_PUBLIC_API_URL` is a loopback address: `localhost`, `127.0.0.1` or `[::1]`. Never set it in production. |
| `WINDKRAFT_SHUTDOWN_DRAIN_DELAY` | `0s` | no | How long the server waits between failing `/readyz` and closing the listener, up to `60s`. Set it to the time a load balancer needs to notice, for example `10s`. Running requests then get 25 seconds more to finish. |
| `WINDKRAFT_LOG_LEVEL` | `info` | no | `debug`, `info`, `warn` or `error`. |

The web app and the API may use different hosts, for example `app.example.com` and `api.example.com`. Both must end in the same registrable domain.

## Sign-in

A person signs in with GitHub. The server keeps the session in the database and sets one cookie, `__Host-session`: `HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/`, no `Domain`. The cookie holds a random token. The database holds only its hash.

Every route under `/api/v1` needs the session, except the two login routes and the runner connection, which uses a bearer token. The login routes answer 429 `rate_limited` after 30 requests per minute from one client address.

For local development with plain `http`, `WINDKRAFT_INSECURE_COOKIES=true` renames the cookie to `session` and drops `Secure`. A browser only accepts the `__Host-` prefix over `https`. Use the same host name for the web app and the API, for example `http://localhost:3000` and `http://localhost:8080`: `localhost` and `127.0.0.1` are different sites for a `SameSite` cookie.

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

The local environment binds every port to `127.0.0.1`: PostgreSQL `5432`, API `8080`, metrics `9090`, GitHub stand-in `8081`. Set `POSTGRES_PORT`, `API_PORT`, `METRICS_PORT` or `GITHUB_STUB_PORT` to publish another host port.

`task dev` and `task up` start a stand-in for GitHub OAuth, so you can sign in without a GitHub App. It approves every sign-in as the user `octocat`. It exists only in the local environment and is not part of a release. See [Sign in with GitHub](../guides/sign-in-with-github.md).
