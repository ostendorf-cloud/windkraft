# Errors

An error is `application/problem+json` with a stable `code`. The status of each code is fixed:

| Code | Status | Meaning |
|---|---|---|
| `unauthenticated` | 401 | No valid session. |
| `login_not_allowed` | 403 | The GitHub login is not on the list of allowed logins. |
| `origin_not_allowed` | 403 | A writing request or a websocket upgrade of the web app without an allowed `Origin`. |
| `not_found` | 404 | The resource does not exist. Also used with status 405 when the method is not allowed, with an `Allow` header. |
| `validation_failed` | 400 | The request does not match the contract. `errors[]` names the fields. A rejected `Host` uses this code with status 421. |
| `conflict` | 409 | The request conflicts with the current state of a resource. |
| `invalid_state` | 409 | The action is not valid in the current state of the task. |
| `payload_too_large` | 413 | The request body is larger than 1 MiB. |
| `rate_limited` | 429 | Too many requests. |
| `internal` | 500 | The server failed. Also used with status 501 for an operation that is not implemented yet, and 503 when the server is not ready. |

The answer never contains internal text, a stack trace or SQL. The cause goes to the log with the request ID.

## Validation

The server checks every request against `api/openapi.yaml` before a handler runs: path and query parameters and the body. A failure answers `validation_failed` with one entry per field in `errors[]`. `field` is the parameter name or the path in the body, such as `steps[2].name`. `code` is one of `required`, `invalid_format`, `too_long`, `too_short` and `out_of_range`.
