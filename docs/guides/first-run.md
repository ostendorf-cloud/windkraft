# A first real run on one machine

This guide takes you from a fresh checkout to the first task that an agent works on, on one machine.

You need `mise`, a container engine, `git`, the GitHub CLI `gh` and the Claude Code CLI. `gh` and the agent must be logged in as you.

1. Run `task dev`. It starts PostgreSQL and the stand-in for GitHub through Compose, applies the migrations and runs the server on the host with reload.
2. In a second terminal run `task dev:web`, and open `http://localhost:3000`.
3. Sign in. The stand-in for GitHub signs you in as its test login.
4. Open Runners and register a runner. Choose the agent type and the slots. The app shows the token once.
5. Put the token into a file without it reaching the shell history. Run the command, paste the token, press Ctrl-D:

   ```sh
   mkdir -p .tmp/runner; (umask 077; cat > .tmp/runner/token)
   ```

6. Run `task build:runner`, then `bin/runner check`. It lists what the host still lacks, for example a git identity or a login of `gh`.
7. Start the agent once by hand as yourself, in a repository you work on, and accept its first-run confirmations: the question whether you trust the folder, and the confirmation of the permission mode that skips prompts. The runner answers both on later runs. See [the runner reference](../reference/runner.md).
8. Run `task dev:runner` in a third terminal. It builds the runner and starts it against `http://localhost:8080` with the token file, and keeps its clones under `.tmp/runner/work`. Set `RUNNER_ALLOWED_REPOSITORIES` to `owner` or `owner/repository` (comma separated) to narrow the repositories the runner works on. Without it every repository is allowed.
9. In the app create a project with a repository that the `gh` login of this machine can push to. Create a task.

## Things to know

- Accepting the trust dialog of the agent loads the settings and hooks of the repository. Content of a repository can run commands on your machine, so only use repositories whose content you control, and narrow the allow list if you want to be sure.
- The default workflow merges the pull request by itself when review and CI passed. To merge by hand, replace the `merge` step by a `wait_for_merge` check in the workflow editor.
- A repository without any CI makes the check steps end with `check_error` and a detail that names `allow_merge_without_checks`. See [the runner reference](../reference/runner.md).
- Rotating the token of a runner ends its connection. Put the new token into the file and restart the runner within 15 minutes, and its live runs are kept.
