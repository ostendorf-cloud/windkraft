# Sign in with GitHub

windkraft has no passwords. A person signs in with a GitHub account, and only the GitHub logins you list may sign in. This guide shows how to set it up for local use and for a real domain.

How it works: the browser goes to GitHub, GitHub sends it back to the API with a one-time code, the API reads the GitHub login, checks it against your list and sets a session cookie. The API then sends the browser to the web app. windkraft asks GitHub for no scopes and reads only the public profile.

## Local use

You need no GitHub App. `task dev` and `task up` start a stand-in for GitHub that approves every sign-in as the user `octocat`.

1. Run `task up` (or `task dev`).
2. Open `http://localhost:8080/api/v1/auth/github/login` in the browser. The stand-in approves at once and sends you to the web app at `http://localhost:3000`.
3. Open `http://localhost:8080/api/v1/me`. It shows the user `octocat`.

The settings are in `compose.yaml` and `Taskfile.yaml`. The stand-in listens on `127.0.0.1:8081` by default, needs `GITHUBSTUB_REDIRECT_URI`, and signs in as `octocat`. To use another login, set `GITHUBSTUB_LOGIN` for the `github-stub` service and the same value in `WINDKRAFT_ALLOWED_LOGINS`.

The local setup uses plain `http`. Browsers only accept the `__Host-` cookie prefix and the `Secure` flag over `https`, so the local setup sets `WINDKRAFT_INSECURE_COOKIES=true`. The server accepts that only when every allowed origin and the public API URL are loopback addresses. Use `localhost` for both the web app and the API: `localhost` and `127.0.0.1` count as different sites for the cookie.

## Your own domain

This example has the web app on `app.example.com` and the API on `api.example.com`. Both must end in the same registrable domain (`example.com`), because the session cookie is `SameSite=Lax`.

### 1. Create the GitHub OAuth App

1. Open GitHub, then Settings, Developer settings, OAuth Apps, New OAuth App. For an organisation use the settings of the organisation.
2. Application name: `windkraft` (any name).
3. Homepage URL: `https://app.example.com`.
4. Authorization callback URL, exactly: `https://api.example.com/api/v1/auth/github/callback`. The path is `/api/v1/auth/github/callback` after the public URL of the API. GitHub refuses a different URL.
5. Leave Device Flow off. Register the application.
6. Copy the Client ID. Choose Generate a new client secret and copy it. GitHub shows the secret once.

Use an OAuth App, not a GitHub App.

### 2. Put the secret into a file

Never write the secret into a command line, a Compose file or a repository. Store it in a file only the server can read, and point the server at the file:

```sh
install -m 0400 /dev/null /etc/windkraft/github-client-secret
$EDITOR /etc/windkraft/github-client-secret   # paste the secret, save
```

On Kubernetes use a Secret mounted as a file. In both cases the server reads the file named in `WINDKRAFT_GITHUB_CLIENT_SECRET_FILE` and trims white space around the content.

### 3. Set the server

| Setting | Value in the example |
|---|---|
| `WINDKRAFT_GITHUB_CLIENT_ID` | the Client ID from step 1 |
| `WINDKRAFT_GITHUB_CLIENT_SECRET_FILE` | `/etc/windkraft/github-client-secret` |
| `WINDKRAFT_ALLOWED_GITHUB_IDS` | your numeric GitHub ID. Find it with `gh api users/your-github-login --jq .id`. Use this list: an ID never changes, a login can be renamed and taken by someone else |
| `WINDKRAFT_ALLOWED_LOGINS` | `your-github-login` (a comma separated list, case does not matter). A login is pinned to the account that signs in under it first. A login that nobody has used on this instance is not pinned yet: whoever owns it on GitHub can sign in. After you rename your account, remove the old login from this list |
| `WINDKRAFT_PUBLIC_API_URL` | `https://api.example.com` |
| `WINDKRAFT_ALLOWED_ORIGINS` | `https://app.example.com` |
| `WINDKRAFT_ALLOWED_HOSTS` | `api.example.com` |

The first origin in `WINDKRAFT_ALLOWED_ORIGINS` is where the API sends the browser after the sign-in. The server refuses to start without the client ID, the secret, a login on the list and the public URL. Optional settings such as the session lifetime are in the [configuration reference](../reference/configuration.md).

Behind a proxy, set `WINDKRAFT_CLIENT_IP_HEADER` to the header your proxy fills with the client address, for example `CF-Connecting-IP`, and only when the server is reachable through that proxy alone. Without it the limit on the login routes counts the proxy as one client, so one flood blocks the sign-in for everyone.

### 4. Check

Open `https://api.example.com/api/v1/auth/github/login`. GitHub asks you to authorise the app. After that you land on `https://app.example.com`, and `https://api.example.com/api/v1/me` shows your GitHub login.

If the web app opens with `?error=<code>`:

| Code | Meaning |
|---|---|
| `login_not_allowed` | The GitHub login is not on `WINDKRAFT_ALLOWED_LOGINS`. |
| `unauthenticated` | The sign-in was cancelled, took longer than 10 minutes, or the browser lost its cookie. Try again. |
| `internal` | The server could not reach GitHub or failed. Check its log. A wrong client secret or callback URL shows up here. |

## Sessions

A session lasts 30 days and ends after 7 days without use. Signing out deletes it on the server. Removing a person from both lists ends the session at the next request.
