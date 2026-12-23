<div align="center">

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/wordmark-dark.svg">
    <img src=".github/assets/wordmark.svg" alt="windkraft" height="48">
  </picture>
</h1>

**Runs coding agents on your own hosts and takes a task from a description to a merged pull request**

[![Release](https://img.shields.io/github/v/release/ostendorf-cloud/windkraft?style=flat-square&labelColor=24292f&color=00656e)](https://github.com/ostendorf-cloud/windkraft/releases/latest)
[![License](https://img.shields.io/badge/license-Elastic--2.0-00656e?style=flat-square&labelColor=24292f)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/ostendorf-cloud/windkraft/check.yaml?label=CI&style=flat-square&labelColor=24292f)](https://github.com/ostendorf-cloud/windkraft/actions/workflows/check.yaml)
[![Scorecard](https://img.shields.io/ossf-scorecard/github.com/ostendorf-cloud/windkraft?label=scorecard&style=flat-square&labelColor=24292f&color=00656e)](https://scorecard.dev/viewer/?uri=github.com/ostendorf-cloud/windkraft)

**[📚 Documentation](https://docs.windkraft.dev)** · **[🤝 Contributing](CONTRIBUTING.md)** · **[🔒 Security](SECURITY.md)**

</div>

---

## ✨ Why windkraft

You create a task with a description. windkraft moves it through a workflow of steps. An agent step starts an agent session on a runner and a human step waits for you in the inbox. A check step waits for CI or merges the pull request.

The default workflow researches the task, asks you questions, writes a plan and waits for your approval. Then it implements, reviews, checks security, opens the pull request, waits for CI and merges. You answer questions and approve the plan. The rest runs without you.

- A runner is one binary on a machine or in a cluster of yours. It uses the `git`, `gh` and agent logins found there, and windkraft stores no agent logins. One command turns a machine into a host, also behind a router. For the hosts it sets up it can store one GitHub login, encrypted.
- The steps, what runs each of them and their prompts live in the database. You edit them in the web app and export them as YAML.
- Each runner has slots per agent type. The scheduler orders tasks by their priority and the priority group of their project, and pauses the runners of one agent account when it hits a usage limit.
- You host the API server, PostgreSQL 18 or newer and the web app yourself, with a Helm chart. The code is source available under the Elastic License 2.0, not open source.

### Next to other tools

- Claude Code GitHub Actions runs the agent in a workflow on GitHub-hosted runners, started by an `@claude` mention or a repository event ([documentation](https://code.claude.com/docs/en/github-actions)). It fits when one repository and GitHub's runners are enough and you want no server of your own.
- The GitHub Copilot cloud agent works in the background and opens pull requests in a GitHub-hosted environment ([documentation](https://docs.github.com/en/copilot/concepts/agents/coding-agent/about-coding-agent)). It fits when you already use Copilot and want to run nothing yourself.
- OpenHands is a self-hosted control center for coding agents under the MIT license. It runs its own agent and others such as Claude Code ([repository](https://github.com/All-Hands-AI/OpenHands)). It fits when you want an open source license.

windkraft adds a workflow with human steps, one queue across your runners and checks that merge for you. The runner starts Claude Code by default, and Codex, Antigravity and OpenCode when you set their program. [Agent programs](https://docs.windkraft.dev/reference/agent-programs) says what is verified for each. The [comparison](https://docs.windkraft.dev/getting-started/comparison) covers Kandev too, with a source for every cell.

## 📋 What you need

- A Kubernetes cluster, version 1.30 or newer, and Helm 3.14 or newer, for the server and the web app.
- PostgreSQL 18 or newer, reachable from the cluster.
- A GitHub OAuth App for the sign-in. windkraft has no passwords.
- A host or a Kubernetes pod for each runner. A host runs Linux or macOS, with `git`, the GitHub CLI `gh` and the CLI of at least one agent program, Claude Code by default, each logged in as the user who runs the runner. On Windows the runner starts only inside WSL 2, see [Run a runner on Windows](https://docs.windkraft.dev/guides/run-a-runner-on-windows).

The agent runs without permission prompts, on Linux in a box away from the logins of the runner, on macOS with the rights of the runner user. Read the [security model](https://docs.windkraft.dev/concepts/security-model) before you give a runner access to real repositories.

## 🚀 Quick start

Install the server and the web app. The [Helm guide](https://docs.windkraft.dev/guides/install-with-helm) lists the values that `values.yaml` needs.

```sh
helm install windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft \
  --version <version> --namespace windkraft --values values.yaml
```

Install the runner on Linux or macOS with Homebrew from 0.1.0 on:

```sh
brew install ostendorf-cloud/tap/windkraft-runner
```

Or download the runner archive for your host from the [releases page](https://github.com/ostendorf-cloud/windkraft/releases/latest), for example `windkraft-runner_<version>_linux_amd64.tar.gz`, and unpack it. Register a runner in the web app, save its token in a file, then start the runner:

```sh
windkraft-runner check
windkraft-runner run --server https://api.example.com --token-file ./token
```

In a Kubernetes cluster, install the runner with its chart instead, see [Run a runner in Kubernetes](https://docs.windkraft.dev/guides/run-a-runner-in-kubernetes):

```sh
helm install windkraft-runner oci://ghcr.io/ostendorf-cloud/charts/windkraft-runner \
  --version <version> --namespace windkraft-runner --values values.yaml
```

Create a project with your repository and a task. The [quick start](https://docs.windkraft.dev/getting-started/quick-start) walks through each step.

To file tasks from a terminal or from a Claude session, install the command line tool with `brew install ostendorf-cloud/tap/windkraft`, create an API token in the settings of the web app and read [Use API tokens](https://docs.windkraft.dev/guides/use-api-tokens). For Claude Code, Codex and Antigravity, [install the skills](https://docs.windkraft.dev/guides/connect-an-ai-client#install-the-skills) `windkraft` and `orchestrator`.

## 📚 Documentation

The documentation at [docs.windkraft.dev](https://docs.windkraft.dev) has guides, concepts and the reference of the server, the runner and the API, in English and German.

## 🛠️ Development

Building from source, the checks and the release process are in [CONTRIBUTING.md](CONTRIBUTING.md).

## 📄 License

[Elastic License 2.0](LICENSE).
