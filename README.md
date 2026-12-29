<div align="center">

<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/wordmark-dark.svg">
    <img src=".github/assets/wordmark.svg" alt="Windkraft" height="48">
  </picture>
</h1>

**You approve one concept, and coding agents on your own hosts plan, build, review and merge it**

[![Release](https://img.shields.io/github/v/release/ostendorf-cloud/windkraft?style=flat-square&labelColor=24292f&color=00656e)](https://github.com/ostendorf-cloud/windkraft/releases/latest)
[![License](https://img.shields.io/badge/license-Elastic--2.0-00656e?style=flat-square&labelColor=24292f)](LICENSE)
[![CI](https://img.shields.io/github/actions/workflow/status/ostendorf-cloud/windkraft/check.yaml?label=CI&style=flat-square&labelColor=24292f)](https://github.com/ostendorf-cloud/windkraft/actions/workflows/check.yaml)
[![Scorecard](https://img.shields.io/ossf-scorecard/github.com/ostendorf-cloud/windkraft?label=scorecard&style=flat-square&labelColor=24292f&color=00656e)](https://scorecard.dev/viewer/?uri=github.com/ostendorf-cloud/windkraft)

**[📚 Documentation](https://docs.windkraft.dev)** · **[🤝 Contributing](CONTRIBUTING.md)** · **[🔒 Security](SECURITY.md)**

</div>

---

## ✨ Why Windkraft

You state an idea in the chat. The orchestrator, off until you switch it on, makes a concept task of it. An agent reads your code, `AGENTS.md` and decision records and asks its questions in one round. After you approve the concept, the orchestrator creates the build tasks and approves their plans within limits you set, and each change is reviewed, checked for security and merged when CI passed.

- You approve once per concept. A plan with a decision about scope, cost, a public interface or something that cannot be undone still comes to you.
- Agents use the Claude Code and Codex subscriptions logged in on your runner host. Windkraft stores no agent login.
- The usage page shows input, output and cache tokens by model, project and account, and what is left of the five hour and weekly limits a program reports. The cost is an estimate at list price. Windkraft estimates it for Codex and Antigravity, which report none.
- Review and security review are agent runs of their own. With the setting Independent review, which is off by default and needs a second provider, they run on another model family than the one that wrote the change.
- The rules of the steps come with the release. Your conventions stay in your repository, for example in `AGENTS.md`, or in plugins of the agent program.

Release, deployment and a check of the live function are planned. Today the flow ends at the merged pull request.

Windkraft is source available under the Elastic License 2.0 and self-hosted.

### Next to other tools

When you want a hosted service and nothing to run, the Copilot cloud agent or Claude Code in the cloud fits better. When you need an MIT license, OpenHands fits better. The [comparison](https://docs.windkraft.dev/getting-started/comparison) has a source for every cell.

## 📋 What you need

- A Kubernetes cluster, version 1.30 or newer, and Helm 3.14 or newer, for the server and the web app.
- PostgreSQL 18 or newer, reachable from the cluster.
- A GitHub OAuth App for the sign-in. Windkraft has no passwords.
- A host or a Kubernetes pod for each runner. A host runs Linux or macOS, with `git`, the GitHub CLI `gh` and the CLI of Claude Code, the default, or Codex, each logged in as the user who runs the runner. See [Agent programs](https://docs.windkraft.dev/reference/agent-programs).

The agent runs without permission prompts, in a bubblewrap box on Linux hosts with user namespaces. On macOS agents run with the rights of the runner user. The runner chart allows runs without a box by default, so agents can read the credentials in the pod. Read the [security model](https://docs.windkraft.dev/concepts/security-model) before you give a runner access to real repositories.

## 🚀 Quick start

Create the Secrets and `values.yaml` as the [quick start guide](https://docs.windkraft.dev/getting-started/quick-start) shows. Replace `<version>` with the stable chart version without the leading `v`. The Homebrew command installs the latest stable runner.

```sh
helm install windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft \
  --version <version> --namespace windkraft --values values.yaml --wait --wait-for-jobs
helm test windkraft --namespace windkraft
brew install ostendorf-cloud/tap/windkraft-runner
```

Register a runner in the web app, save its token in the file `token`, then check the host and start the runner:

```sh
windkraft-runner check
windkraft-runner run --server https://api.example.com --token-file ./token
```

Create a project with your repository and a first task. To hand over whole ideas, [switch the orchestrator on](https://docs.windkraft.dev/getting-started/quick-start#hand-over-a-whole-idea).

Other ways: the [runner archive](https://github.com/ostendorf-cloud/windkraft/releases/latest), the [runner chart](https://docs.windkraft.dev/guides/run-a-runner-in-kubernetes) and [Windows with WSL 2](https://docs.windkraft.dev/guides/run-a-runner-on-windows). To file tasks from a terminal or an AI client, use the [command line tool](https://docs.windkraft.dev/guides/use-api-tokens) and the [client skills](https://docs.windkraft.dev/guides/connect-an-ai-client#install-the-skills).

## 📚 Documentation

The documentation at [docs.windkraft.dev](https://docs.windkraft.dev) has guides, concepts and the reference of the server, the runner and the API, in English and German.

## 🛠️ Development

Building from source, the checks and the release process are in [CONTRIBUTING.md](CONTRIBUTING.md).

## 📄 License

[Elastic License 2.0](LICENSE).
