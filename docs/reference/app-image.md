# App image

The image `build/app/Containerfile` holds the web app as static files and a small file server written in Go. It starts from `scratch`, runs as user 65532 with a read-only file system and listens on port 3000. It needs no volume.

## Settings

The file server reads its settings from environment variables once at start. It validates them and exits with a message when one is wrong. Every variable has the prefix `WINDKRAFT_APP_`.

| Variable | Default | Required | Description |
|---|---|---|---|
| `WINDKRAFT_APP_LISTEN_ADDR` | `:3000` | no | Address of the file server, as `host:port` or `:port`. |
| `WINDKRAFT_APP_DIR` | `/public` | no | Directory with the built app. It must hold an `index.html`. The image sets it. |
| `WINDKRAFT_APP_API_URL` | none | yes | The public origin of the API as the browser reaches it, for example `https://api.example.com`. No path. Also the source of the `connect-src` entry of the policy. |
| `WINDKRAFT_APP_BEHIND_TLS_PROXY` | `false` | no | Set it to `true` when a proxy ends TLS in front of the server. The server then sends `Strict-Transport-Security` on every answer. |
| `WINDKRAFT_APP_LOG_LEVEL` | `info` | no | `debug`, `info`, `warn` or `error`. |

Commands: `static serve` (the default of the image), `static healthcheck` (calls `/healthz` on its own listen address, the container health check uses it) and `static version`. On `SIGTERM` the server stops accepting and gives running requests ten seconds to finish.

## The API URL at runtime

The build does not contain the address of the API. The app loads `/config.json` before it starts. The file server generates the file from `WINDKRAFT_APP_API_URL` at start:

```json
{"api_url":"https://api.example.com"}
```

A file named `config.json` in the app directory is ignored. One image therefore serves every environment: change the variable and restart.

## Serving rules

- A path that is no file and has no file extension gets `index.html`. The app routes on the client under `/<locale>/...`. A missing file with an extension answers 404.
- Only `GET` and `HEAD` are allowed. Everything else answers 405 with `Allow: GET, HEAD`.
- The server serves files only below the app directory. It cleans the path, refuses every path with a segment that starts with a dot and does not follow a link out of the directory. There is no directory listing.
- Files below `/_nuxt/` carry a content hash in their name and get `Cache-Control: public, max-age=31536000, immutable`. The exception is `/_nuxt/builds/`. Everything else, including `index.html` and `config.json`, gets `no-cache` and is revalidated with `ETag` or `Last-Modified`.
- A file `name.br` or `name.gz` next to a text file is served as is to a client that accepts it. Otherwise the server compresses text files with gzip on the fly and keeps the result in memory.
- Header size is limited to 16 KiB. The server sets read, write and idle time-outs.
- `/healthz` answers `{"status":"ok"}`. Logs are JSON lines on stdout with a request ID, which is also in the header `X-Request-ID`.

## Security headers

Every answer carries these headers.

| Header | Value |
|---|---|
| `Content-Security-Policy` | `default-src 'self'`, `script-src 'self'` plus a SHA-256 hash for each inline script of the HTML document, `style-src 'self'` plus a hash for each inline style, `img-src 'self' data: https://avatars.githubusercontent.com`, `connect-src 'self'` plus the API origin and its websocket form (`ws://` or `wss://`), `font-src 'self'`, `object-src 'none'`, `frame-ancestors 'none'`, `base-uri 'self'`, `form-action 'self'`. Never `unsafe-inline` or `unsafe-eval`. |
| `X-Content-Type-Options` | `nosniff` |
| `Referrer-Policy` | `same-origin` |
| `Cross-Origin-Opener-Policy` | `same-origin` |
| `Strict-Transport-Security` | `max-age=31536000; includeSubDomains`, only when the request arrived over TLS or `WINDKRAFT_APP_BEHIND_TLS_PROXY` is `true`. |

The server parses every HTML file of the app directory at start with an HTML tokenizer and computes the hashes. A new build needs no change in the code. A document that is served gets the policy with its own hashes. Every other answer gets the policy without script hashes.

## Same registrable domain

The session cookie of the API is `SameSite=Lax`. The app and the API must therefore end in the same registrable domain, for example `app.example.com` and `api.example.com`. The API must list the origin of the app in `WINDKRAFT_ALLOWED_ORIGINS` and the host of the API in `WINDKRAFT_ALLOWED_HOSTS`.

Locally, open the app at `http://localhost:3000`: `task up` points the app at `http://localhost:8080`. The address `http://127.0.0.1:3000` would call the API across sites and lose the cookie.

## Local run

`task up` builds both images and starts PostgreSQL, the server and the app. The app listens on `127.0.0.1:3000`, the variable `APP_PORT` changes the port. `task image:app` builds only this image and `task build:static` builds the file server into `bin/static`.
