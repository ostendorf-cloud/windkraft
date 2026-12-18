<div align="center">

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/wordmark-dark.svg">
    <img src=".github/assets/wordmark.svg" alt="windkraft" height="48">
  </picture>
</h1>

**Takes tasks and works on them with coding agents, unattended, through a workflow of steps**

[![Licence](https://img.shields.io/badge/licence-Elastic--2.0-00656e?style=flat-square&labelColor=24292f)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/ostendorf-cloud/windkraft/check.yaml?label=CI&style=flat-square&labelColor=24292f)](https://github.com/ostendorf-cloud/windkraft/actions/workflows/check.yaml)
[![OpenSSF Scorecard](https://img.shields.io/ossf-scorecard/github.com/ostendorf-cloud/windkraft?label=OpenSSF%20Scorecard&style=flat-square&labelColor=24292f)](https://scorecard.dev/viewer/?uri=github.com/ostendorf-cloud/windkraft)

**[📚 Documentation](docs/01.getting-started/1.what-is-windkraft.md)** · **[🤝 Contributing](CONTRIBUTING.md)** · **[🔒 Security](SECURITY.md)**

</div>

---

## ✨ What it is

windkraft takes tasks and works on them with coding agents, unattended. A task runs through a workflow of steps: an agent step runs a session on a runner, a human step waits for you in the inbox, a check step waits for CI or merges.

windkraft is source available and self-hosted.

## 🚧 Status

Early development. The server, the runner and the web app work together on one machine.

## 🚀 Quick start

You need [mise](https://mise.jdx.dev), a container engine, and for a real run `git`, the GitHub CLI `gh` (logged in) and the Claude Code CLI (logged in). The server needs PostgreSQL 18 or newer.

```sh
mise install
task up      # build the images and run the server with PostgreSQL
task down    # stop
```

The web app, the documentation and the landing page have a development server each, with reload, and `task up` serves all three from the built images on the same ports:

```sh
task dev:web       # the web app on http://localhost:3000
task dev:docs      # the documentation on http://localhost:3100
task dev:landing   # the landing page on http://localhost:3200
```

The API listens on `http://localhost:8080`. Sign in locally at `http://localhost:8080/v1/auth/github/login`: a stand-in for GitHub approves you as `octocat`. For real GitHub see [Sign in with GitHub](docs/02.guides/1.sign-in-with-github.md). Set `COMPOSE="docker compose"` when you use Docker. All settings are in [the configuration reference](docs/04.reference/1.server-configuration.md).

### A first real run on one machine

A runner is a program on your machine that uses your git, `gh` and agent logins. Compose does not start one. Use one terminal for each long running command.

```sh
task dev                 # PostgreSQL, the sign-in stand-in and the server with reload
task dev:web             # the web app at http://localhost:3000
# sign in, register a runner in the app, then keep its token out of the shell history:
mkdir -p .tmp/runner; (umask 077; cat > .tmp/runner/token)   # paste the token, press Ctrl-D
task build:runner && bin/runner check
task dev:runner          # optional: RUNNER_ALLOWED_REPOSITORIES=owner/repository narrows the repositories
```

Accepting the trust dialog of the agent loads the settings and hooks of a repository, so only use repositories whose content you control. The default workflow merges the pull request by itself when review and CI passed. The full steps are in [the first run guide](docs/01.getting-started/2.first-run.md).

## 📄 Licence

[Elastic License 2.0](LICENSE).
