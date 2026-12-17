# Runner

The runner is a program on the machine where agents work. It connects out to the windkraft server, so the machine needs no open port. It runs agent sessions in a pseudo terminal, runs the built-in checks with `gh`, and keeps the workspaces of the tasks. The server decides what runs and how much. The runner starts what it is told to start.

The runner stores no secrets of its own. Git, GitHub and the agent use the logins of the host user.

## Install

Build the binary from the repository and copy it to the host.

```
task build:runner
```

The binary is `bin/runner`. It runs on Linux and macOS. Create the runner in the web app first. The web app shows its token once.

## Commands

| Command | What it does |
|---|---|
| `runner run` | Connects to the server and works. This is the default without a command. |
| `runner check` | Verifies the host and prints the problems. Exit code 0 means ready, 1 means a problem. |

`runner check` looks for `git`, a git identity (`user.name` and `user.email`), a logged-in `gh` and the agent program. Run it after every change of the host.

## Configuration

A flag wins over the environment, the environment wins over the config file, the config file wins over the default. The runner reads the settings once at start and exits with a message when one is wrong.

| Flag | Environment | Config file key | Default | Description |
|---|---|---|---|---|
| `--config` | `WINDKRAFT_RUNNER_CONFIG` | none | none | Path of a YAML config file. |
| `--server` | `WINDKRAFT_RUNNER_SERVER` | `server` | none, required | Base URL of the server, for example `https://api.example.com`. Plain `http` works for `localhost` only. |
| none | `WINDKRAFT_RUNNER_TOKEN` | none | none | Token of the runner. Use this or the token file. |
| `--token-file` | `WINDKRAFT_RUNNER_TOKEN_FILE` | `token_file` | none | File that holds the token. White space around it is ignored. |
| `--work-dir` | `WINDKRAFT_RUNNER_WORK_DIR` | `work_dir` | `~/.windkraft-runner` | Directory for the clones, worktrees, run directories and the output spool. |
| `--log-level` | `WINDKRAFT_RUNNER_LOG_LEVEL` | `log_level` | `info` | `debug`, `info`, `warn` or `error`. |
| `--claude-binary` | `WINDKRAFT_RUNNER_CLAUDE_BINARY` | `claude_binary` | `claude` | Program of the agent type `claude`. |

The token has no flag on purpose: a command line is visible to every user of the host. The config file holds no token either, only the path of a token file. Keep the token file readable by the runner user only (`chmod 600`).

Example config file:

```yaml
server: https://api.example.com
token_file: /etc/windkraft-runner/token
work_dir: /var/lib/windkraft-runner
log_level: info
```

The runner writes JSON log lines to standard output. It never logs the token. The environment variables `WINDKRAFT_RUNNER_*` are not passed on to the agent.

## What the host needs

- `git` with an identity: `git config --global user.name` and `user.email`. The merge check signs off the squash commit with it.
- Access to the repositories. The runner clones with the URL of the project, in the SSH or the HTTPS form. SSH needs a key of the host user that GitHub accepts. HTTPS needs a credential helper, for example the one `gh auth setup-git` installs.
- `gh`, logged in with `gh auth login` as a user who may read the pull requests and merge them. The three checks `wait_for_ci`, `merge_pull_request` and `wait_for_merge` use it.
- The agent program, logged in. For `claude` start it once by hand as the runner user and sign in. The runner starts it with `--permission-mode bypassPermissions`, so that no permission prompt blocks a run. Claude Code asks for a confirmation the first time you use that mode: accept it once by hand with `claude --permission-mode bypassPermissions`.
- Signing: the runner makes no commit itself, the agent does. Configure commit signing for the host user in git if the repositories require it, for example `git config --global commit.gpgsign true` with a key the agent can use without a prompt.
- Disk space under the work directory. A run keeps its terminal output on disk until the server confirms the end of the run. A task keeps its worktree until it is done, canceled or rebound.

Agents run with the rights of the runner user and without permission prompts. Run the runner under its own user, on a machine you accept this for.

## What the runner does

- It connects to `<server>/api/v1/runner/connect` with `Authorization: Bearer`, announces protocol 1, its version, the agent types and problems it found, and what it holds. It sends a heartbeat at the interval the server names.
- It reconnects forever with a growing pause and jitter. The server closes the connection with a code when it refuses the runner: 4001 means the runner is disabled, 4002 means the protocol is too old, 4003 means a newer connection took over. The runner exits with a message in these three cases. It reconnects at once after 4004 and sends the missing output.
- A run happens in the worktree of its task, on the branch `windkraft/<task number>`. The brief and the result file lie in a run directory outside the worktree. The agent finds them in `WINDKRAFT_BRIEF_FILE` and `WINDKRAFT_RESULT_FILE`.
- When the process ends, or the result file stays unchanged for 5 seconds, the runner ends the process (SIGTERM to its process group, SIGKILL after 10 seconds), reads the result and pushes the branch when the result is valid. It then reports the end of the run and repeats the report after every reconnect until the server confirms it.
- On SIGTERM the runner takes no new work, ends the runs, reports them and closes the connection. A run that did not end within 30 seconds is killed.

## Work directory

```
<work dir>/repos/<owner>__<repository>/    bare clone, one per repository
<work dir>/tasks/<task id>/worktree/       git worktree of the task
<work dir>/tasks/<task id>/runs/<run id>/  brief, result, output spool, final report
<work dir>/tasks/<task id>/sessions/       mapping of session IDs to agent session IDs
```

The server asks for the removal of a task directory when the task is done, canceled or rebound.

## Run under systemd

Create `/etc/systemd/system/windkraft-runner.service`:

```ini
[Unit]
Description=windkraft runner
After=network-online.target
Wants=network-online.target

[Service]
User=windkraft
Environment=WINDKRAFT_RUNNER_SERVER=https://api.example.com
Environment=WINDKRAFT_RUNNER_TOKEN_FILE=/etc/windkraft-runner/token
Environment=WINDKRAFT_RUNNER_WORK_DIR=/var/lib/windkraft-runner
ExecStart=/usr/local/bin/runner run
Restart=on-failure
RestartSec=5
TimeoutStopSec=60

[Install]
WantedBy=multi-user.target
```

Enable it with `systemctl enable --now windkraft-runner`. The unit needs `HOME` of the `windkraft` user to find the git, `gh` and agent logins: systemd sets it for a unit with `User=`.

## Run under launchd

Create `~/Library/LaunchAgents/dev.windkraft.runner.plist`. A user agent runs in the login session of the user, so it sees the keychain and the logins of that user.

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.windkraft.runner</string>
  <key>ProgramArguments</key>
  <array>
    <string>/usr/local/bin/runner</string>
    <string>run</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>WINDKRAFT_RUNNER_SERVER</key><string>https://api.example.com</string>
    <key>WINDKRAFT_RUNNER_TOKEN_FILE</key><string>/Users/example/.config/windkraft-runner/token</string>
    <key>PATH</key><string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin</string>
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>StandardOutPath</key><string>/Users/example/Library/Logs/windkraft-runner.log</string>
  <key>StandardErrorPath</key><string>/Users/example/Library/Logs/windkraft-runner.log</string>
</dict>
</plist>
```

Load it with `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.windkraft.runner.plist`. Set `PATH` so that it finds `git`, `gh` and the agent program.
