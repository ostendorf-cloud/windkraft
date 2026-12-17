# Contributing

## Set up

```sh
mise install
git config core.hooksPath hooks/git
```

The commit hook needs `python3` on the path.

## Checks

```sh
task check
```

Each check is its own task named `check:<name>`. CI runs one job per check, named like the check. Each job is a required status of `main`.

## Commits and pull requests

- Conventional Commit: `type(scope): subject`, at most 72 characters.
- Every commit is signed and has a `Signed-off-by` line: `git commit -s`.
- One feature per pull request, with its tests and its documentation.
- Pull requests are squash merged.

## Releases

Releases are cut with `release-me`. It keeps one release pull request open with the next version and the changelog. Merging that pull request tags the commit and creates the release. The workflow `release` then publishes, for that tag:

- the images `ghcr.io/<owner>/windkraft-api` and `ghcr.io/<owner>/windkraft-app` for `linux/amd64` and `linux/arm64`, signed with keyless `cosign` and with an SBOM attestation. `latest` moves only on a stable release.
- the runner archives for `linux/amd64`, `linux/arm64` and `darwin/arm64`, with checksums and signatures, attached to the GitHub release.
- the chart as `oci://ghcr.io/<owner>/charts/windkraft`, signed. The version of the chart and of its `appVersion` is the release version.

`task release:next` shows the next version. The workflow needs the variable `APP_CLIENT_ID` and the secret `APP_PRIVATE_KEY` of a GitHub App with write access to contents, pull requests and issues. To repeat a failed publish for an existing tag, run the workflow by hand on `main` with the tag. It never overwrites a published version.

