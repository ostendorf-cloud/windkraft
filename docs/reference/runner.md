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

`runner check` looks for `git`, a git identity (`user.name` and `user.email`), a logged-in `gh` that prints the bucket of a check (`gh pr checks --json bucket`) and the agent program. Run it after every change of the host.

## Rotating the token

Rotating the token of a runner in the app ends its live connection at once, and the old token is refused. Live runs are not lost at that moment: put the new token into the token file and restart the runner within 15 minutes. Its hello then lists the runs it still has, and the server keeps them. After 15 minutes without a connection the server loses the live runs of the runner.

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
| `--allowed-agent-argument` (repeatable) | `WINDKRAFT_RUNNER_ALLOWED_AGENT_ARGUMENTS` (comma separated) | `allowed_agent_arguments` | none | Option names a start frame may pass to the agent besides the defaults. See "Agent arguments". |
| `--allowed-agent-flag` (repeatable) | `WINDKRAFT_RUNNER_ALLOWED_AGENT_FLAGS` (comma separated) | `allowed_agent_flags` | none | Option names without a value a start frame may pass to the agent. |
| `--allow-merge-without-checks` | `WINDKRAFT_RUNNER_ALLOW_MERGE_WITHOUT_CHECKS` | `allow_merge_without_checks` | `false` | Lets `merge_pull_request` merge a pull request that has no check. See "wait_for_ci". |
| `--allowed-repository` (repeatable) | `WINDKRAFT_RUNNER_ALLOWED_REPOSITORIES` (comma separated) | `allowed_repositories` | none, every repository | `owner` or `owner/repository`. The runner refuses a start or a check for any other repository. |
| `--max-output-mib` | `WINDKRAFT_RUNNER_MAX_OUTPUT_MIB` | `max_output_mib` | `256` | Most terminal output a run keeps. A run that passes it ends with an error. |

The token has no flag on purpose: a command line is visible to every user of the host. The config file holds no token either, only the path of a token file. Keep the token file readable by the runner user only (`chmod 600`).

Example config file:

```yaml
server: https://api.example.com
token_file: /etc/windkraft-runner/token
work_dir: /var/lib/windkraft-runner
log_level: info
```

Example with the lists:

```yaml
allowed_repositories: [example/shop, example/docs]
allowed_agent_arguments: ["--max-turns"]
```

The runner writes JSON log lines to standard output. It never logs the token. The environment variables `WINDKRAFT_RUNNER_*` are not passed on to the agent.

## What the host needs

- `git` with an identity: `git config --global user.name` and `user.email`. The merge check signs off the squash commit with it.
- Access to the repositories. Nothing may ask a question: the runner sets `GIT_TERMINAL_PROMPT=0` and, when `GIT_SSH_COMMAND` is unset, `ssh -oBatchMode=yes`, so an SSH key needs no passphrase prompt (use an agent or an unencrypted key of the dedicated user). The runner clones with the URL of the project, in the SSH or the HTTPS form. SSH needs a key of the host user that GitHub accepts. HTTPS needs a credential helper, for example the one `gh auth setup-git` installs.
- `gh`, logged in with `gh auth login` as a user who may read the pull requests and merge them. The three checks `wait_for_ci`, `merge_pull_request` and `wait_for_merge` use it.
- The agent program, logged in. For `claude` start it once by hand as the runner user and sign in. The runner starts it with `--permission-mode bypassPermissions`, so that no permission prompt blocks a run. Claude Code asks for a confirmation the first time you use that mode: accept it once by hand with `claude --permission-mode bypassPermissions`.
- Signing: the runner makes no commit itself, the agent does. Configure commit signing for the host user in git if the repositories require it, for example `git config --global commit.gpgsign true` with a key the agent can use without a prompt.
- Disk space under the work directory. A run keeps its terminal output on disk until the server confirms the end of the run. A task keeps its worktree until it is done, canceled or rebound.

Agents run with the rights of the runner user and without permission prompts. Run the runner under its own user, on a machine you accept this for.

## Agent arguments

A start frame carries the extra arguments of the agent profile. The runner passes only these options, each with one value, as `--name value` or `--name=value`:

- `--effort`
- `--fallback-model`
- `--append-system-prompt`

The runner refuses every other option, a literal `--`, a word that is no option, a value that starts with a dash and every option the runner sets itself (`--model`, `--permission-mode`, `--session-id`, `--resume`, `--dangerously-skip-permissions`). The run then ends at once with an error that names the argument, and the server shows it as a failed start. Extend the list with `allowed_agent_arguments` (option names that take one value) and `allowed_agent_flags` (option names that take none). Two lists keep a flag from letting a free word through.

One argument is at most 200 bytes. The value of `--append-system-prompt` may be up to 4000 bytes.

The list limits the profile, not the agent. The brief still steers an agent that runs without permission prompts. See "Risks".

## Risks

The agent runs unattended, without permission prompts, with the rights of the runner user. It can read and do everything this user can:

- the token file of the runner and the work directory,
- the `gh` login and everything it can do on GitHub: push, open and merge pull requests, read private repositories,
- SSH keys, the credential helper and the agent login of the user,
- every repository these logins can push to or merge in.

Text steers the agent: the description of a task, comments, the content of the repository and every page the agent reads. Treat all of it as input of someone who can run commands as the runner user.

Recommendations:

- Run the runner as a dedicated user on a dedicated machine or virtual machine that holds nothing else.
- Give that user a GitHub login with a narrow scope: a fine-grained token or a bot account that reaches only the repositories of windkraft, with the lowest rights that still allow a push and a merge. Require reviews or status checks in the repositories, so a push alone changes nothing important.
- Keep the token file readable by that user only and out of the work directory. Prefer the token file over the environment variable: on Linux the initial environment of a process stays readable for the same user in `/proc/<pid>/environ`, although the runner removes its own settings from the environment of git, `gh` and the agent. The agent can still read any file the user can read.
- Set `allowed_repositories` to the repositories the runner serves.
- Do not put other secrets on the machine: other SSH keys, cloud credentials, password stores.

Start-up dialogs: the first time the agent starts in a directory, Claude Code asks whether you trust the folder, and the first time it runs in the permission mode `bypassPermissions`, it asks for a confirmation. The runner answers both dialogs with "yes", each at most once per run, during the first 60 seconds. This is acceptable because the runner created the directory itself, from a repository on its allow list (`allowed_repositories`). Without that list the runner trusts every repository the server names, so set the list. When a dialog is still shown after the answer, or an unknown prompt waits for input at the start, the run ends at once with the error "the agent waits for input at start" and the first line of the prompt. The runner reads the texts of Claude Code 2.1.345. Another version can show other texts and end the run with that error.

Accepting the trust dialog loads the `.claude/settings.json`, the hooks and the MCP configuration of the cloned repository. Content of a repository can therefore run commands on the host without the model taking part. The repository allow list of the runner (`allowed_repositories`) is the boundary: it should hold only repositories whose content the owner controls.

A repository whose `.mcp.json` or plugins raise an approval prompt fails its runs with "the agent waits for input at start". Approve it once by hand as the runner user in the work directory of the task (`<work dir>/tasks/<task id>/worktree`), or remove the cause of the prompt from the repository.

The runner reads the last 15 rows of the screen to find a dialog. The runner cuts the output at the last erase of the screen, so a dialog that left the screen is no longer seen. An answered dialog counts as stuck only when it is still the newest thing on the screen 15 seconds after the answer and the terminal has been quiet for 1 second. An unknown prompt ends the run after 3 seconds of silence. When the 60 second watch ends while the last reading was a dialog or a prompt, the run ends with the same error.

Limits of the runner: it ends the process group of an agent. A process the agent starts outside that group, for example with `setsid`, survives the end of the run. The runner does not use a container, a cgroup or a systemd scope per run. A systemd unit with `KillMode=control-group` ends such processes when the runner stops.

## Usage limit

When the agent stops at a usage limit, the runner can report it, and the server pauses the account until the reset time. The detection reads whole lines of the terminal output while the agent runs. It is not verified against a real limit screen: it matches the lines Claude Code has been known to print, and it is tolerant about the glyphs in front of a line. When the runner does not recognise the screen, the run fails like any other failed run. It counts as a failure and is repeated once. After the repeat the task goes to needs attention.

## wait_for_ci

The check `wait_for_ci` asks `gh pr checks` for the checks of the pull request every 15 seconds.

- It looks at the required checks. When the pull request has no required checks, it looks at all checks.
- A check passes when its bucket is `pass` or `skipping`. A skipped check counts as passed.
- The bucket `fail` and `cancel` are red. Any other bucket is pending.
- The check ends when no check is pending. It answers `ok` when none is red, and `failed` with the names of the red checks otherwise.
- A pull request without any check is looked at again for 90 seconds. Then the answer is `error` and the detail names the setting `allow_merge_without_checks`, unless that setting is on: then it is `ok` with the note that there are no checks. The answer is not `failed`, because `failed` sends the task back to the agent, which cannot add a CI to the repository. The task needs attention with `check_error`.
- A closed pull request is `failed`, a merged one is `ok`.
- The check answers `timeout` after `timeout_seconds` and `error` after five failed calls of `gh` in a row.

For a repository without any CI both checks agree: after the grace period they answer `error` with "no checks reported", and the task needs attention. Set `allow_merge_without_checks` to `true` to let `wait_for_ci` answer `ok` and `merge_pull_request` merge such a pull request. The default is `false`.

The check `merge_pull_request` needs the same state: all checks passed and at least one check reported, with the same wait for the first check, otherwise it answers `error` with "no checks reported" (unless `allow_merge_without_checks` is set). It squash merges, pinned to the head commit it looked at, with the body of the pull request and a `Signed-off-by` line of the git identity of the host. It removes lines that name an AI tool as author and keeps the sign-offs of people. It deletes the branch after the merge. It reads the pull request again and answers `ok` only when its state is merged.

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
