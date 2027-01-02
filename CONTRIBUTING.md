# Contributing

## Set up

```sh
mise install
git config core.hooksPath hooks/git
```

The commit hook needs `python3` on the path.

## Run it locally

You need a container engine, `git`, the GitHub CLI `gh` (logged in) and the Claude Code CLI (logged in) for a real run. On Linux the runner needs bubblewrap and user namespaces for the runner user. See [Prepare the host](docs/02.guides/3.run-a-runner.md#prepare-the-host). The server needs PostgreSQL 18 or newer. Compose runs it.

```sh
mise install
task up      # build the images and run the server with PostgreSQL
task down    # stop
```

The web app, the documentation and the landing page have a development server each, with reload. `task up` serves all three from the built images on the same ports.

```sh
task dev:web       # the web app on http://localhost:3000
task dev:docs      # the documentation on http://localhost:3100
task dev:landing   # the landing page on http://localhost:3200
```

To look at the web app without a server, an account or a runner, run `task web:preview`. It builds the app and serves it with invented data on a free port of 127.0.0.1, already signed in. It prints links in both languages to the overview, an approval and a question in the panel, a task on its own page, both views of the tasks, the runners and the hosts. Every entry of the menu works. Your answers and priorities are kept until you stop it with Ctrl+C.

- Language and theme: open the menu below your name in the sidebar.
- Save a page: wait until it is complete, press Ctrl+S (Cmd+S on macOS) and choose "Webpage, Complete". The saved file opens without the preview and shows the same content. Its links and buttons do nothing.

The API listens on `http://localhost:8080`. Sign in locally at `http://localhost:8080/v1/auth/github/login`: a stand-in for GitHub approves you as `octocat`. Set `COMPOSE="docker compose"` when you use Docker. The settings are in [the configuration reference](docs/04.reference/1.server-configuration.md).

To try the sources locally, `task dev` and the sign-in stand-in on port 8081 also stand in for the GitHub App. The hook answers 404 until the server has the App settings, so export them before `task dev`. The stand-in accepts any key and any App ID, so make a key for this purpose and keep it out of the repository:

```sh
mkdir -p .tmp && openssl genrsa -out .tmp/app-key.pem 2048
export WINDKRAFT_GITHUB_APP_ID=1 WINDKRAFT_GITHUB_API_URL=http://localhost:8081 \
  WINDKRAFT_GITHUB_APP_PRIVATE_KEY_FILE=$PWD/.tmp/app-key.pem WINDKRAFT_GITHUB_WEBHOOK_SECRET=local-secret
task dev
```

Add a GitHub source under Settings, tab Connections, card Sources, for a repository that has a project, then send a signed delivery. The item shows in the Triage inbox. Start it and the stand-in receives one status comment, and later changes of the task edit it. `curl http://localhost:8081/stub/comments` lists it with the count of its edits.

```sh
body='{"action":"opened","repository":{"full_name":"owner/repo"},"issue":{"node_id":"I_1","number":1,"html_url":"https://github.com/owner/repo/issues/1","title":"Try it","body":"text","state":"open","user":{"login":"octocat"},"labels":[]}}'
sig=$(printf '%s' "$body" | openssl dgst -sha256 -hmac local-secret | sed 's/^.* //')
curl -i -H 'X-GitHub-Event: issues' -H "X-Hub-Signature-256: sha256=$sig" -H 'Content-Type: application/json' -d "$body" http://localhost:8080/v1/hooks/github
```

The answer is `204`. A wrong signature answers `401`, and `404` means the App settings are not set.

Compose does not start a runner. For a first real run on one machine, use one terminal for each long running command:

```sh
task dev                 # PostgreSQL, the sign-in stand-in and the server with reload
task dev:web             # the web app at http://localhost:3000
# sign in, register a runner in the app, then keep its token out of the shell history:
mkdir -p .tmp/runner; (umask 077; cat > .tmp/runner/token)   # paste the token, press Ctrl-D
task build:runner && bin/runner check
task dev:runner          # RUNNER_ALLOWED_REPOSITORIES=owner/repository narrows the repositories
```

Accepting the trust dialog of the agent loads the settings and hooks of a repository, so use only repositories whose content you control. The default workflow merges the pull request by itself when review and CI passed. The full steps are in [the first run guide](docs/01.getting-started/3.first-run.md).

## Checks

For a database lock test, use `dbtest.WaitForWaiter` for a row in your transaction or `dbtest.WaitForBlocked` for a named query and a specific blocker. Use `dbtest.WaitForLocks` to count the queue behind a transaction. These helpers live in `internal/db/dbtest/locks.go`.

When a test reads logs while a worker writes them, pass a pointer to a `testutil.LogBuffer` from `internal/runner/testutil`. Its zero value is ready to use.

```sh
task check
```

Each check is its own task named `check:<name>`. CI usually runs one job per check, named like the check. Each check job is a required status of `main`, except `host-setup` and the parts of `go-test` and `web-e2e`. The jobs of `check` and `codeql` also run for the merge queue of `main`. `commit-signoff`, `commit-subjects` and `dependency-review` are skipped there, because they read the pull request.

A pull request runs only the checks its changed files can affect, and the other jobs are skipped, which counts as passed. The release pull request is the exception: a pull request from the branch `release-me/main` of this repository runs every check, and one from a fork with that branch name does not. The merge queue runs every check. A push to `main` leaves out `go-test-macos` and `runner-smoke-macos` when their jobs succeeded in the merge queue run of the same commit, and runs every other check. A commit that did not come through the queue runs them too. The first job, `affected`, makes the list with `scripts/affected_checks.py` from `.github/affected-checks.json`. When it fails, every check runs. `task check` on your machine always runs everything.

The required job `scripts-lint` shares three steps to limit parallel jobs. Run `task check:scripts-lint` for Ruff, `task check:actions-lint` for actionlint and ShellCheck, and `task check:scripts-typecheck` for strict mypy on `scripts/` and `tests/`. Changes to any workflow, Python file, `ruff.toml` or `mypy.ini` select the job. Changes to `mise.toml`, `Taskfile.yaml` or the check workflow select every job. `task check:scripts-test` runs for every change.

CodeQL and Scorecard group runs by workflow and event. Pushes use the commit SHA, so each push to `main` keeps its scan. Other events use the ref. Only CodeQL cancels a running scan, and only for a newer run of the same pull request.

`task check:image-build check:chart-install check:runner-chart-install` builds each image once per invocation. Either chart check also builds the images it needs when run alone.

A new check needs its job, the `if` of the other jobs with its own name and its entry in `.github/affected-checks.json`. A check that starts to read another path needs that path in the map. When in doubt, add the path: an extra run costs minutes, a missed one removes the pull request from the merge queue. `check:scripts-test` fails when a job and the map do not agree, when a path of the map matches no file, when an image copies a file the map misses, and when the runner or the command line tool imports a package that the lists of the macOS checks miss.

The Go tests run in four jobs side by side in CI. `go-test-runner` covers `cmd/runner` and `internal/runner` with their subpackages. `go-test-resources-1` and `go-test-resources-2` cover one half of `internal/httpserver/resourcetest` each. `go-test-packages` covers all other packages. The job `go-test` is their result and fails unless each of them passed. The parts have no entry in `.github/affected-checks.json`, because the entry `go-test` decides for all of them. The halves are split by the first letter of the test name (`RESOURCETEST_FIRST_HALF` in `Taskfile.yaml`), and the second half has every test that is not in the first. A new package or test needs no change. When one half takes much longer than the other, move the letter. `task check:go-test` runs everything at once on your machine.

The browser tests against the mock API run in four jobs side by side in CI, `web-e2e-1` to `web-e2e-4`. Each runs one quarter of the suite with `--shard` of Playwright, which keeps the tests of one spec file together. A new test needs no change. The job `web-e2e` is their result and fails unless each of them passed. Only `web-e2e` is a required status. The parts have no entry in `.github/affected-checks.json`, because the entry `web-e2e` decides for all of them. Run one part again on your machine with its task, for example `task check:web-e2e-2`, and the full suite with `task check:web-e2e`. Run the parts one after another, because each one builds the app in the same folder. When a layout test fails in CI, its part uploads the pictures as an artifact with its own number, for example `layout-failures-2` from `web-e2e-2`.

`check:seo` builds each site in a copy of its app below `.task/seo-build`, so it runs next to the other checks. A new check that needs another build of an app must not build in the app folder.

`check:gitignore` fails when the `.gitignore` differs from the stacks in its managed region. `task gitignore:sync` renders the region again after a tool update. Add own lines below the region, with a comment that says why.

`check:chart-kubeconform` compares the rendered charts with the schemas in `charts/schemas` and needs no network. When a chart gets a new kind, the check fails with `could not find schema`. Add the file to `fetch:chart-schemas`, run `task fetch:chart-schemas` and commit the result. When the Kubernetes version moves, change it in both tasks, run the download and delete the folder of the old version.

`check:runner-chart-install` builds the runner image, installs `charts/windkraft-runner` into k3s and looks inside the pod. It needs a container engine that may run a privileged container and downloads the agent programs from their vendors.

`check:go-e2e` runs the real server, the real runner and a fake agent from a new task to done in one test binary (`internal/e2e`, build tag `e2e`). It needs PostgreSQL and `git`. The agent and `gh` are fakes. The cases where an agent helps the runner publish a pull request need bubblewrap on Linux. Run it alone with `task check:go-e2e`.

The tests of the box around an agent need Linux, bubblewrap and user namespaces. A host without them skips these tests, CI fails on them.

`check:go-test`, `check:go-e2e` and `check:web-e2e-real` start PostgreSQL through Compose when the container engine, the program named first in `COMPOSE` (default `podman`, for `web-e2e-real` without `task` `docker`), is installed. Otherwise they start a private PostgreSQL from `mise install` in a temporary directory and remove it afterwards. PostgreSQL refuses to run as root, so the private server needs an ordinary user.

Set `WINDKRAFT_TEST_DATABASE_URL` to a `postgres://` URL to use a server from outside for the two Go checks, `check:go-test` and `check:go-e2e`, instead. Its user needs `CREATEDB`. An interrupted run can leave databases named `t_*` and `windkraft_template_*` on that server.

`check:go-test` also applies the migrations in the order in which `main` got them and compares the schema with the one of the version order. It reads that order from the git history. Without the whole history (a shallow clone, no git) this test is skipped, and with `CI` set it fails.

Run `task check:docs-e2e` to test language switches and English links on the static documentation site in Chromium.

`check:web-e2e-real` runs the static build of the web app in Chromium against the real server (`bin/server`), with PostgreSQL and the real GitHub sign-in through the GitHub stand-in (`bin/githubstub`). It covers the smoke path and the admin views, so it tests the contract between app and API. It starts a PostgreSQL of its own with an empty database and removes it at the end. It uses free ports on 127.0.0.1 for the app, the API, the stand-in, the metrics and the PostgreSQL of Compose, and the private server uses a socket and no port, so it runs next to `task dev`. `check:web-e2e`, `check:landing-e2e` and `check:docs-e2e` pick free ports too, so the suites of several worktrees run side by side. When another process takes a port before its server uses it, the four browser suites start again with new ports, at most 3 times in total. Before the first test each suite checks that the servers are its own, by a value of the run. A failed test is never repeated. The specs are in `apps/app/e2e-real`. Their tests start signed in, with one session that the worker shares (`fixtures.ts`). A test about the sign-in itself starts with `test.use({ storageState: signedOut })` and calls `signIn()`. No other test calls it, because the server limits sign-ins per minute. The mock suite `check:web-e2e` stays for edge cases the real server cannot produce on demand, such as conflicts and errors of the server, and for the landing page screenshots. In the mock suite the event stream of the app stays closed (`apps/app/e2e/fixtures.ts`), and a test that needs events sets `test.use({ liveEvents: true })`. Run the real suite alone with `task check:web-e2e-real`. A spec of the mock suite scans for accessibility with `accessibilityFindings` from `apps/app/e2e/fixtures.ts`, which turns animations off first.

`check:host-setup` adds a runner host with its command and runs the operations of the host on a real system (`internal/e2e/hostsetup`, build tag `hostsetup`). The host is Ubuntu 24.04 with systemd and sshd in a privileged container, the server runs in the test process, and the setup uses the real downloads of the agent programs and of `gh`. The runner is the one of the checked-out code: the test builds it and puts it where the script of the command expects it, so server and runner are of one version. It runs the command, checks the host, sets it up with every agent program, waits until the runner is connected and sets it up again. The second setup must write no file: the test compares inode, time, mode and owner of the files the setup writes before and after it. After the first setup a login with a key must work and a login with a password must not. Then it updates the host and removes the runner. It needs a container engine that may run a privileged container, PostgreSQL through Compose and network access. The setup logs `gh` in with `GITHUB_TOKEN`. Without that variable the check of the runner must fail with `gh is not logged in`, and the start of the service is not tested. When `CI` is set, the variable is required. Run it alone with `task check:host-setup`.

An outage of an apt repository or of a download fails the job `host-setup` without a fault in the pull request. The script of a real host downloads the runner of the server's release from GitHub, which the command test replaces with a local build. A separate test, `TestUpdateToARealRelease`, downloads a published release and checks that the updater accepts only the expected signing identity. A unit test in `internal/hosts` holds that address and the file name, and `tests/test_release.py` the names and checksum files a release builds.

In CI, `chart-install`, `image-run` and `image-build` read the layers of the app, documentation and landing images from the cache of GitHub Actions through `compose.cache.yaml`. Only `image-build` writes it, and only on `main`, through `compose.cache-write.yaml`. Pull requests and the merge queue read the cache of `main`. Every push to `main` has a run of its own.

In CI, `go-test-packages`, `go-e2e`, `go-lint` and `runner-cross` each restore their own Go build and module cache, `go-lint` also the cache of `golangci-lint`. `go-test-runner`, `go-test-resources-1` and `go-test-resources-2` read the cache of `go-test-packages` and save none. Only a push to `main` saves a cache. The key changes with `mise.toml` and `go.sum`. Without an entry for the new key, a job starts from an older one. The tests run in every case, because their tasks use `-count=1`.

## Commits and pull requests

- Conventional Commit: `type(scope): subject`, at most 72 characters.
- Every commit is signed and has a `Signed-off-by` line: `git commit -s`.
- Three checks guard this: `commit-subjects` (the subject form), `commit-signoff` (the `Signed-off-by` line) and `commit-signatures` (GitHub reports every commit as verified).
- One feature per pull request, with its tests and its documentation.
- Pull requests are squash merged.
- No `#<n>` and no number in brackets in a commit subject or a pull request title. The squash merge adds the number of the pull request.

## Upgrade notes

A change that needs an action from the person who runs Windkraft brings a note in [`upgrade-notes/`](upgrade-notes/README.md), also when it is not breaking. The note says what to do, where, and what happens otherwise. It is one new file per change.

A breaking change must add a note. Breaking is what release-me reads as breaking: `!` before the colon of the subject, a line that starts with `BREAKING CHANGE:` or `BREAKING-CHANGE:`, or a line with `!` in a `release-me` block. When nobody has to do anything, the note has one line, `**Do:** Nothing. <why>`.

`check:upgrade-notes` reads the title and the body of the pull request, which become the squash commit, and in the merge queue each commit on its own. On your machine it reads the commits of `origin/main..HEAD`. An edit of a title or body alone starts no run, so the merge queue reads them again.

`task release:upgrade-notes` prints the section "After the upgrade" of the next release. The workflow `release` puts it above the changelog when it publishes the release. `CHANGELOG.md` and the release pull request do not show it.

## Releases

Releases are cut with `release-me`. It keeps one release pull request open with the next version and the changelog. Merging that pull request tags the commit and creates the release as a draft. The workflow `release` then publishes, for that tag:

- the images `ghcr.io/<owner>/windkraft-api`, `ghcr.io/<owner>/windkraft-app`, `ghcr.io/<owner>/windkraft-docs`, `ghcr.io/<owner>/windkraft-landing` and `ghcr.io/<owner>/windkraft-runner` for `linux/amd64` and `linux/arm64`, signed with keyless `cosign`, with an SBOM per platform in the image index.
- the archives of the runner and of the command line tool `windkraft` for Linux, macOS and Windows on `amd64` and `arm64`, named `windkraft-runner_<version>_<os>_<arch>` and `windkraft_<version>_<os>_<arch>`, each set with its own checksums and signatures, attached to the GitHub release. The archives are reproducible: the same commit gives the same checksums.
- the formulas `windkraft-runner` and `windkraft` in the Homebrew tap `ostendorf-cloud/homebrew-tap`, after the release is public.
- the charts as `oci://ghcr.io/<owner>/charts/windkraft` and `oci://ghcr.io/<owner>/charts/windkraft-runner`, signed. The version of each chart and of its `appVersion` is the release version, and the release pull request sets both.

The image tag `latest`, the Homebrew formulas and the mark "Latest" of GitHub move only for the highest stable release, by version number. A repeat of an older tag completes that release and leaves all three where they are.

Pull requests selected for `image-build` also run `native-images` with read access only. Compose still checks the local build and runtime. For releases and main builds, `image-plan` verifies existing versions and sends missing images to `images`. Each platform builds on a native runner with an SBOM and provenance. One job per image joins both digests and signs the index. Charts wait for these jobs. After publication, `promotion-plan` checks the highest stable tag again and `promote` checks GitHub Latest before moving each native image's `latest` tag.

For a failed draft use **Re-run failed jobs** on the original release run while both platform digest artifacts exist. After they expire, release a new patch version. A fresh dispatch cannot finish a draft or sign an existing unsigned image.

`task release:next` shows the next version. Releases start once the variable and the secret exist. Until then the release job is skipped. The workflow needs the variable `GH_APP_RELEASE_CLIENT_ID` and the secret `GH_APP_RELEASE_PRIVATE_KEY` of a GitHub App with write access to contents, pull requests and issues.

After the first release the owner makes the packages `windkraft-api`, `windkraft-app`, `windkraft-docs`, `windkraft-landing`, `windkraft-runner`, `charts/windkraft` and `charts/windkraft-runner` public in the package settings, because the charts pull without a pull secret.

To backfill a public release, run the workflow on `main` with its tag. The tag must be on `main`. The workflow skips components absent from that commit and keeps verified older images unchanged. See [Verify a release](docs/02.guides/2.install-with-helm.md#verify-a-release) for both signing identities. Use `task release:image` for local builds only.

A run of the workflow by hand on `main` with an empty tag is a main build: it builds and signs the images `api`, `app` and `runner`, both charts and the runner archives from the head of `main` under the version `X.Y.(Z+1)-main.<run>.g<commit>`, and creates no tag, release, `latest` or formula. Its cleanup job only prints which old main builds it would delete. `server demo-data` fills an empty database of a test instance with invented data when `WINDKRAFT_DEMO_DATA=true`. Both are described in [Pre-release builds and demo data](docs/05.operations/6.pre-release-builds-and-demo-data.md).
