# Configuration

The server needs PostgreSQL 18 or newer: it uses `uuidv7()`.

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
| `WINDKRAFT_ALLOWED_LOGINS` | none | one of the two lists for `serve` | Comma separated GitHub logins that may sign in, for example `octocat,hubot`. Case does not matter. A login is pinned to the GitHub account that signs in under it first: another account that holds the same name later is refused with `login_not_allowed`, even after a rename. |
| `WINDKRAFT_ALLOWED_GITHUB_IDS` | none | one of the two lists for `serve` | Comma separated numeric GitHub IDs that may sign in. IDs are the safer form: an ID never changes and is never reused, a login can be renamed and taken by someone else. A person may sign in when the ID or the login is on its list. Find an ID with `https://api.github.com/users/<login>`. A person who leaves both lists loses the session at the next request. |
| `WINDKRAFT_PUBLIC_API_URL` | none | yes for `serve` | Public base URL of the API, for example `https://api.example.com`. The callback URL registered at GitHub is this value plus `/api/v1/auth/github/callback`. It must use `https`. |
| `WINDKRAFT_SESSION_LIFETIME` | `720h` | no | Absolute lifetime of a session, 30 days by default. A duration like `48h`, from `1m` to `8760h`. |
| `WINDKRAFT_SESSION_IDLE_TIMEOUT` | `168h` | no | A session that was not used for this long ends, 7 days by default. It must not be longer than the lifetime. |
| `WINDKRAFT_GITHUB_AUTHORIZE_URL` | `https://github.com/login/oauth/authorize` | no | The authorize endpoint the browser is sent to. Replace it only to use a stand-in for GitHub. |
| `WINDKRAFT_GITHUB_TOKEN_URL` | `https://github.com/login/oauth/access_token` | no | The token endpoint the server calls. |
| `WINDKRAFT_GITHUB_USER_URL` | `https://api.github.com/user` | no | The user endpoint the server calls. |
| `WINDKRAFT_CLIENT_IP_HEADER` | none | no | Name of a header a trusted proxy sets to the address of the client, for example `CF-Connecting-IP`. The rate limit of the login routes counts per client address. Without it the server uses the address of the connection, which behind a proxy is the proxy. If the header comes in several lines, the last line counts, and in it the last entry. Set it only when the server is reachable through that proxy alone, and the proxy sets the header itself: otherwise a client can choose its own address. Without the setting every client behind a proxy shares one bucket, so a flood from one address blocks the sign-in for all. |
| `WINDKRAFT_INSECURE_COOKIES` | `false` | no | Local development only. Turns the `__Host-` prefix and the `Secure` flag of the cookies off, so they work over plain `http` (the cookies are then named `windkraft_session` and `windkraft_login-<id>`), and allows `http` URLs for the three GitHub endpoints when their host is a loopback address or a name without dots, such as a Compose service. It also keeps an `http` avatar URL. The server refuses to start unless every origin in `WINDKRAFT_ALLOWED_ORIGINS` and `WINDKRAFT_PUBLIC_API_URL` is a loopback address: `localhost`, `127.0.0.1` or `[::1]`. Never set it in production. |
| `WINDKRAFT_DATA_DIR` | none | with runners | Directory the server writes terminal recordings to, one file per run under `recordings/`. The server creates it. Put it on a volume: recordings live there, not in the database. Keep at most 50 MiB per run: output beyond that is counted and dropped. |
| `WINDKRAFT_RECORDING_RETENTION` | `720h` | no | How long a recording is kept after its last output, 30 days by default. A duration like `168h`, from `1h` to `87600h`. A job deletes older recordings every hour. |
| `WINDKRAFT_VAPID_PUBLIC_KEY` | none | no | The public key of the VAPID key pair for web push, in base64url. The web app reads it to subscribe. Without a key pair push is off. |
| `WINDKRAFT_VAPID_PRIVATE_KEY` | none | no | The private key of the pair. A secret: also readable from `WINDKRAFT_VAPID_PRIVATE_KEY_FILE`. Set both keys or neither. |
| `WINDKRAFT_VAPID_SUBJECT` | none | with push | Who sends the push messages: a `mailto:` or `https://` address. The push services may contact it. |
| `WINDKRAFT_SHUTDOWN_DRAIN_DELAY` | `0s` | no | How long the server waits between failing `/readyz` and closing the listener, up to `60s`. Set it to the time a load balancer needs to notice, for example `10s`. Running requests then get 25 seconds more to finish. |
| `WINDKRAFT_LOG_LEVEL` | `info` | no | `debug`, `info`, `warn` or `error`. |

The web app and the API may use different hosts, for example `app.example.com` and `api.example.com`. Both must end in the same registrable domain.

## Sign-in

A person signs in with GitHub. The server keeps the session in the database and sets one cookie, `__Host-session`: `HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/`, no `Domain`. While a sign-in is in progress a second cookie, `__Host-login-<id>`, binds it to the browser for ten minutes. Each started sign-in has its own, so two tabs do not disturb each other. The server deletes expired sessions and unfinished sign-ins every ten minutes. The cookie holds a random token. The database holds only its hash.

Every route under `/api/v1` needs the session, except the two login routes and the runner connection, which uses a bearer token. The login routes answer 429 `rate_limited` after 30 requests per minute from one client address.

For local development with plain `http`, `WINDKRAFT_INSECURE_COOKIES=true` renames the cookies to `windkraft_session` and `windkraft_login-<id>` and drops `Secure`. A browser only accepts the `__Host-` prefix over `https`. Use the same host name for the web app and the API, for example `http://localhost:3000` and `http://localhost:8080`: `localhost` and `127.0.0.1` are different sites for a `SameSite` cookie.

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
| `/api/v1/runner/connect` | API | The websocket a runner keeps. It needs no session and no `Origin`: the runner sends its token as `Authorization: Bearer <token>`. A token in the query string is refused. The server answers 429 after 10 failed token checks a minute from one client address. It closes the connection with code 4001 for a disabled runner that has no live run (one with live runs may connect and finish them), 4002 for a protocol it does not speak, 4003 when a newer connection of the same runner replaced it and 4004 when output is missing. |
| `/healthz` | API | The process lives. No sign-in. |
| `/readyz` | API | The database answers and the server is not shutting down. No sign-in. |
| `/metrics` | metrics | Prometheus metrics. |

Error answers and their statuses are listed in [errors](errors.md).

## Local ports

The local environment binds every port to `127.0.0.1`: PostgreSQL `5432`, API `8080`, metrics `9090`, GitHub stand-in `8081`. Set `POSTGRES_PORT`, `API_PORT`, `METRICS_PORT` or `GITHUB_STUB_PORT` to publish another host port.

`task dev` and `task up` start a stand-in for GitHub OAuth, so you can sign in without a GitHub App. It approves every sign-in as the user `octocat`. It exists only in the local environment and is not part of a release or of `task image`. It refuses to start unless its redirect URI points to localhost, a loopback address or a host name without dots. See [Sign in with GitHub](../guides/sign-in-with-github.md).
