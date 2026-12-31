# SPDX-License-Identifier: Elastic-2.0
"""The publish steps of a release: images, the binaries and the charts.

The binaries are the runner and the command line tool `windkraft`. Each has its own
archives, its own checksum file and its own signatures.

The release workflow calls these steps through the tasks `release:verify`,
`release:images`, `release:runner`, `release:runner-upload`, `release:cli`,
`release:cli-upload`, `release:chart`, `release:publish` and `release:highest`. Without
`--publish` a step builds what it can without pushing, signing or uploading anything. With
`--publish` it refuses to run outside the workflow `release` of GitHub Actions.

The tag comes from RELEASE_TAG, for example `v1.2.3`. The registry owner comes
from REPO_OWNER and is written in lower case. The revision is the full commit
hash of the checkout.

A main build is the same build without a release: a manual run of the workflow on main with no
tag. Its version comes from BUILD_VERSION, for example `0.7.2-main.42.g45f9680`. RELEASE_TAG is
empty.
The step `main-version` makes that version. It has a pre-release part, so it gets no `latest`, no
formula and no release. The step `cleanup-main` deletes the main builds in the registry beyond the
newest few. Without `--publish` it only prints what it would delete.

The image tag `latest`, the mark "Latest" of GitHub and the Homebrew formulas belong to the highest
stable release, by version number. Promotion checks the tags again after publication.
Existing images must already have a trusted signature.

Usage:
    python scripts/release.py images|pr-images|promotions
    python scripts/release.py verify
    python scripts/release.py verify-release
    python scripts/release.py image api|app|docs|landing|runner
    python scripts/release.py [--publish] runner
    python scripts/release.py runner-upload
    python scripts/release.py [--publish] cli
    python scripts/release.py cli-upload
    python scripts/release.py [--publish] chart [windkraft|windkraft-runner]
    python scripts/release.py publish
    python scripts/release.py highest
    python scripts/release.py main-version
    python scripts/release.py [--publish] cleanup-main
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import time
import zipfile
from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path
from urllib.parse import quote

import upgrade_notes

ROOT = Path(__file__).resolve().parent.parent
DIST = ROOT / "dist"
CHART_FILE = ROOT / "charts" / "windkraft" / "Chart.yaml"
REGISTRY = "ghcr.io"
IMAGE_PLATFORMS = ("linux/amd64", "linux/arm64")
RUNNER_PLATFORMS = (
    ("linux", "amd64"),
    ("linux", "arm64"),
    ("darwin", "amd64"),
    ("darwin", "arm64"),
    ("windows", "amd64"),
    ("windows", "arm64"),
)
IMAGES = ("api", "app", "docs", "landing", "runner")


@dataclass(frozen=True)
class Binary:
    """A program the release ships as archives."""

    # The name of the program and the start of the names of its archives.
    name: str
    # The Go package that builds it.
    package: str


RUNNER = Binary("windkraft-runner", "./cmd/runner")
CLI = Binary("windkraft", "./cmd/windkraft")

WORKFLOW = "release"
IMAGE_SIGNER = (
    "https://github.com/ostendorf-cloud/workflows/.github/workflows/"
    "common-image.yaml@276a8791650b0023834d02d721ac3f2cc8f06e9b"
)
OIDC_ISSUER = "https://token.actions.githubusercontent.com"
TAG_PATTERN = re.compile(r"v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)")
# The version of a main build: the next patch version, `main`, the number of the run and the
# first seven characters of the commit behind a `g`.
MAIN_BUILD_PATTERN = re.compile(r"\d+\.\d+\.\d+-main\.\d+\.g[0-9a-f]{7}")
PLAIN_VERSION_PATTERN = re.compile(r"(\d+)\.(\d+)\.(\d+)")
# The packages a main build writes to, as the GitHub API names them, and how many builds stay.
MAIN_BUILD_PACKAGES = (
    "windkraft-api",
    "windkraft-app",
    "windkraft-runner",
    "charts/windkraft",
    "charts/windkraft-runner",
)
# The charts, each in charts/<name>. The first one has been in every release.
CHARTS = ("windkraft", "windkraft-runner")
MAIN_BUILDS_KEPT = 5
# cosign stores a signature as an OCI referrer. A registry without the referrers API, such as ghcr,
# gets the fallback tag `sha256-<hex>` of the signed digest: an index that lists the bundle
# manifests. Older signatures have the suffix `.sig`.
SIGNATURE_TAG = re.compile(r"sha256-([0-9a-f]{64})(?:\.sig)?")
DIGEST_PATTERN = re.compile(r"sha256:[0-9a-f]{64}\b")
# What a registry or a tool says about something that is not there. Any other error stops the run.
# buildx and helm print the reference with its tag before "not found", gh prints "HTTP 404". A bare
# "not found" or 404 is not enough: a missing program or the tag 1.2.404 would match.
NOT_FOUND = re.compile(
    rf"{re.escape(REGISTRY)}/[\w./-]+:[\w.-]+: not found"
    r"|manifest unknown|name unknown|no such manifest|\bHTTP 404\b",
    re.I,
)
# ghcr answers like this for a package that does not exist yet, and for one it refuses.
DENIED = re.compile(r"\bdenied\b|\bunauthorized\b|\b40[13]\b", re.I)
NO_SIGNATURE = re.compile(r"no signatures found|no matching signatures", re.I)
# The first push of a chart creates its package, and the registry can answer "not found" for the
# manifest it has just received. The next try finds the package. Every try starts with a lookup,
# so a chart that arrived is never pushed again.
CHART_PUSH_ATTEMPTS = 3
CHART_PUSH_WAIT_SECONDS = 15

Runner = Callable[[Sequence[str], Mapping[str, str] | None, str | None], str]


class Missing(Exception):
    """A lookup found nothing."""


def version_from_tag(tag: str) -> str:
    """Returns the version of a release tag, without the v. Refuses anything else."""
    match = TAG_PATTERN.fullmatch(tag)
    if not match:
        raise ValueError(f"{tag!r} is not a release tag like v1.2.3")
    if "-main." in match.group(1):
        raise ValueError(f"{tag!r} looks like a main build, which has no tag")
    return match.group(1)


def is_main_build(version: str) -> bool:
    """Whether a version is the version of a main build."""
    return MAIN_BUILD_PATTERN.fullmatch(version) is not None


def main_version(chart_version: str, run_number: str, revision: str) -> str:
    """The version of a main build: the patch version after the last release, the run, the commit.

    The `g` before the hash keeps the identifier valid SemVer when the hash starts with a digit.
    """
    match = PLAIN_VERSION_PATTERN.fullmatch(chart_version)
    if not match:
        raise ValueError(f"the chart version {chart_version!r} is not a release version like 1.2.3")
    if not re.fullmatch(r"[1-9]\d*", run_number):
        raise ValueError(f"{run_number!r} is not a run number")
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("the revision is not a full commit hash")
    major, minor, patch = match.groups()
    return f"{major}.{minor}.{int(patch) + 1}-main.{run_number}.g{revision[:7]}"


def build_version(env: Mapping[str, str]) -> str:
    """The version to build: BUILD_VERSION of a main build, else the version of RELEASE_TAG.

    Every publish step asks here, so none reads RELEASE_TAG on its own. Both set is an error: a
    step must never guess which one is meant.
    """
    build = env.get("BUILD_VERSION", "")
    tag = env.get("RELEASE_TAG", "")
    if build and tag:
        raise ValueError("BUILD_VERSION and RELEASE_TAG are both set")
    if build:
        if not is_main_build(build):
            raise ValueError(f"{build!r} is not the version of a main build")
        return build
    return version_from_tag(tag)


def is_stable(version: str) -> bool:
    """A version with a pre-release part has a dash."""
    return "-" not in version


def registry_path(owner: str, *parts: str) -> str:
    """The lower case registry path below an owner."""
    if not owner:
        raise ValueError("the registry owner is empty")
    return "/".join([REGISTRY, owner.lower(), *parts]).lower()


def is_highest_stable(version: str, tags: Sequence[str]) -> bool:
    """Whether no stable tag has a higher number than a stable version. False for any other.

    The three parts compare as numbers, so 0.10.0 is higher than 0.9.0. An equal version counts as
    highest. Pre-releases and tags that are no release tag do not count.
    """
    own = PLAIN_VERSION_PATTERN.fullmatch(version)
    if not own:
        return False
    found = (PLAIN_VERSION_PATTERN.fullmatch(t[1:]) for t in tags if t.startswith("v"))
    highest = tuple(map(int, own.groups()))
    return all(tuple(map(int, m.groups())) <= highest for m in found if m)


def highest_tag(run: Runner, version: str) -> bool:
    """Whether a version is the highest stable one of the tags of the checkout.

    The tag of the version must be among them: a shallow checkout has no other tags, and every
    version would look like the highest.
    """
    if not is_stable(version):
        return False
    tags = run(["git", "tag", "--list", "v*"], None, None).split()
    if f"v{version}" not in tags:
        raise ValueError(f"the checkout has no tag v{version}, so it cannot tell the highest one")
    return is_highest_stable(version, tags)


def highest_release(run: Runner, version: str) -> bool:
    """Whether a version is the highest of the public stable releases.

    Its own release need not be listed: GitHub may not list a release at once after its publish.
    """
    if not is_stable(version):
        return False
    listing = run(
        [
            "gh",
            "release",
            "list",
            "--limit",
            "1000",
            "--exclude-drafts",
            "--exclude-pre-releases",
            "--json",
            "tagName",
            "--jq",
            ".[].tagName",
        ],
        None,
        None,
    )
    return is_highest_stable(version, listing.split())


def require_workflow(env: Mapping[str, str]) -> None:
    """Publishing happens in the release workflow of GitHub Actions and nowhere else."""
    if env.get("GITHUB_ACTIONS") != "true" or env.get("GITHUB_WORKFLOW") != WORKFLOW:
        raise ValueError(f"this step runs only in the workflow {WORKFLOW!r} of GitHub Actions")


def signer_identity(repository: str) -> str:
    """The identity in the certificate of a signature made by the release workflow."""
    if not re.fullmatch(r"[\w.-]+/[\w.-]+", repository):
        raise ValueError(f"{repository!r} is not a repository like owner/name")
    return f"https://github.com/{repository}/.github/workflows/{WORKFLOW}.yaml@refs/heads/main"


def build_command(
    name: str,
    version: str,
    revision: str,
    owner: str,
    created: str,
) -> list[str]:
    """Build both platforms locally without publishing."""
    reference = registry_path(owner, f"windkraft-{name}")
    command = [
        "docker",
        "buildx",
        "build",
        "--platform",
        ",".join(IMAGE_PLATFORMS),
        "--file",
        f"build/{name}/Containerfile",
        "--build-arg",
        f"VERSION={version}",
        "--build-arg",
        f"REVISION={revision}",
        "--label",
        f"org.opencontainers.image.created={created}",
    ]
    if name == "landing":
        command += ["--build-arg", f"ACTIVITY_OWNER={owner}"]
    return [*command, "--tag", f"{reference}:{version}", "."]


def digest_from_output(output: str) -> str:
    """Reads the digest from the output of `helm push` or `helm pull`."""
    found = [match.group() for match in DIGEST_PATTERN.finditer(output)]
    if not found:
        raise ValueError("the command printed no digest")
    return found[-1]


def package_exists(run: Runner, owner: str, package: str) -> bool:
    """Whether the registry has this package at all, asked of the GitHub API."""
    path = f"orgs/{owner.lower()}/packages/container/{quote(package, safe='')}"
    try:
        run(["gh", "api", path, "--silent"], None, None)
    except subprocess.CalledProcessError as error:
        if NOT_FOUND.search(error.output or ""):
            return False
        raise
    return True


def lookup(
    run: Runner,
    command: Sequence[str],
    env: Mapping[str, str] | None = None,
    package_exists_check: Callable[[], bool] | None = None,
) -> str:
    """Runs a lookup. Only "not found" raises Missing. Any other error stops the run.

    The registry answers "denied" for a package that does not exist yet. That counts as absent
    only when the GitHub API confirms that the package does not exist. A denied answer for a
    package that exists is an error. A push cannot tell: the registry overwrites a tag silently,
    so trying the push first could replace a published version.
    """
    try:
        return run(command, env, None)
    except subprocess.CalledProcessError as error:
        output = error.output or ""
        if NOT_FOUND.search(output):
            raise Missing from error
        if DENIED.search(output) and package_exists_check and not package_exists_check():
            raise Missing from error
        raise


def published_digest(run: Runner, owner: str, name: str, version: str) -> str | None:
    """The digest of an image version that is already in the registry.

    None only when the registry says that the version is not there. A lookup that succeeds without
    exactly one digest raises ValueError.
    """
    reference = registry_path(owner, name)
    command = ["docker", "buildx", "imagetools", "inspect", f"{reference}:{version}"]
    try:
        output = lookup(
            run,
            [*command, "--format", "{{.Manifest.Digest}}"],
            None,
            lambda: package_exists(run, owner, name),
        )
    except Missing:
        return None
    found = [match.group() for match in DIGEST_PATTERN.finditer(output)]
    if len(found) != 1:
        raise ValueError(f"the lookup of {reference}:{version} did not print exactly one digest")
    return found[0]


def is_signed(run: Runner, target: str, repository: str) -> bool:
    """Whether the release workflow already signed this digest."""
    command = [
        "cosign",
        "verify",
        "--certificate-identity",
        signer_identity(repository),
        "--certificate-oidc-issuer",
        OIDC_ISSUER,
        target,
    ]
    try:
        run(command, None, None)
    except subprocess.CalledProcessError as error:
        if NO_SIGNATURE.search(error.output or ""):
            return False
        raise
    return True


def sign_if_missing(run: Runner, reference: str, digest: str, repository: str) -> None:
    """Signs a chart by digest, unless the workflow already did."""
    target = f"{reference}@{digest}"
    if not is_signed(run, target, repository):
        run(["cosign", "sign", "--yes", target], None, None)


def native_signature(run: Runner, target: str, repository: str) -> bool:
    """Return False only for a verified legacy signature."""
    command = [
        "cosign",
        "verify",
        "--certificate-oidc-issuer",
        OIDC_ISSUER,
        "--certificate-github-workflow-repository",
        repository,
        "--certificate-github-workflow-ref",
        "refs/heads/main",
        "--certificate-identity",
    ]
    try:
        run([*command, IMAGE_SIGNER, target], None, None)
    except subprocess.CalledProcessError:
        run([*command, signer_identity(repository), target], None, None)
        return False
    return True


def image_records(
    run: Runner,
    owner: str,
    version: str,
    revision: str,
    *,
    stage: bool = False,
    backfill: bool = False,
) -> list[dict[str, str]]:
    if not re.fullmatch("[0-9a-f]{40}", revision):
        raise ValueError("expected a full image commit")
    files = run(
        ["git", "ls-tree", "-r", "--name-only", revision, "build/"], None, None
    ).splitlines()
    records = []
    for name in ("api", "app", "runner") if stage else IMAGES:
        path = f"build/{name}/Containerfile"
        if path not in files:
            if backfill:
                continue
            raise ValueError(f"missing {path} at {revision}")
        args = f"VERSION={version}\nREVISION={revision}"
        if name == "landing":
            args += f"\nACTIVITY_OWNER={owner}"
        records.append(
            {
                "name": registry_path(owner, f"windkraft-{name}"),
                "context": ".",
                "file": path,
                "args": args,
            }
        )
    return records


def image_outputs(run: Runner, env: Mapping[str, str], step: str) -> str:
    owner = env["REPO_OWNER"]
    repository = env["GITHUB_REPOSITORY"]
    if step == "pr-images":
        records = image_records(run, owner, "dev", env["GITHUB_SHA"])
        return f"images={json.dumps(records)}\n"
    version = build_version(env)
    promoting = step == "promotions"
    if promoting and not highest_tag(run, version):
        return "images=[]\n"
    stage = bool(env.get("BUILD_VERSION"))
    revision = env["BUILD_SHA"]
    backfill = env.get("GITHUB_EVENT_NAME") == "workflow_dispatch" and bool(env.get("RELEASE_TAG"))
    records = image_records(run, owner, version, revision, stage=stage, backfill=backfill)
    selected = []
    for record in records:
        name = record["name"]
        digest = published_digest(run, owner, name.rsplit("/", 1)[1], version)
        if digest is None:
            if promoting:
                raise ValueError(f"missing published image {name}:{version}")
            selected.append(record)
        elif native_signature(run, f"{name}@{digest}", repository) and promoting:
            selected.append({"name": name, "digest": digest})
    return f"images={json.dumps(selected)}\ntags={json.dumps([version])}\n"


def archive_name(binary: Binary, version: str, goos: str, goarch: str) -> str:
    extension = "zip" if goos == "windows" else "tar.gz"
    return f"{binary.name}_{version}_{goos}_{goarch}.{extension}"


def runner_archive_name(version: str, goos: str, goarch: str) -> str:
    return archive_name(RUNNER, version, goos, goarch)


def binary_name(goos: str, binary: Binary = RUNNER) -> str:
    """The name of the program inside the archive."""
    return f"{binary.name}.exe" if goos == "windows" else binary.name


def checksums_name(version: str, binary: Binary = RUNNER) -> str:
    return f"{binary.name}_{version}_checksums.txt"


def checksum_lines(files: dict[str, bytes]) -> str:
    """The lines of a checksum file in the format of sha256sum, sorted by name."""
    return "".join(
        f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in sorted(files.items())
    )


def zip_bytes(binary: bytes, license: bytes, program: Binary = RUNNER) -> bytes:
    """A zip that is the same for the same input: sorted entries, the earliest time a zip holds."""
    raw = io.BytesIO()
    entries = sorted(
        [("LICENSE", license, 0o644), (binary_name("windows", program), binary, 0o755)]
    )
    with zipfile.ZipFile(
        raw, mode="w", compression=zipfile.ZIP_DEFLATED, compresslevel=9
    ) as zipped:
        for name, data, mode in entries:
            info = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
            info.create_system = 3
            info.external_attr = (0o100000 | mode) << 16
            info.compress_type = zipfile.ZIP_DEFLATED
            zipped.writestr(info, data, compresslevel=9)
    return raw.getvalue()


def archive_bytes(binary: bytes, license: bytes, program: Binary = RUNNER) -> bytes:
    """A tar.gz that is the same for the same input: sorted entries, no time, no owner."""
    raw = io.BytesIO()
    entries = sorted([("LICENSE", license, 0o644), (binary_name("linux", program), binary, 0o755)])
    with (
        gzip.GzipFile(filename="", mode="wb", fileobj=raw, compresslevel=9, mtime=0) as zipped,
        tarfile.open(fileobj=zipped, mode="w", format=tarfile.USTAR_FORMAT) as archive,
    ):
        for name, data, mode in entries:
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = mode
            info.mtime = 0
            info.uid = info.gid = 0
            info.uname = info.gname = ""
            archive.addfile(info, io.BytesIO(data))
    return raw.getvalue()


def build_binary_command(binary: Binary, version: str, revision: str, output: str) -> list[str]:
    ldflags = f"-s -w -X main.version={version} -X main.revision={revision}"
    return ["go", "build", "-trimpath", "-ldflags", ldflags, "-o", output, binary.package]


def runner_build_command(version: str, revision: str, output: str) -> list[str]:
    return build_binary_command(RUNNER, version, revision, output)


def subprocess_runner(
    command: Sequence[str], env: Mapping[str, str] | None = None, stdin: str | None = None
) -> str:
    """Runs a command, lets its output through and returns it. A failure keeps the output."""
    merged = {**os.environ, **(env or {})}
    result = subprocess.run(  # noqa: S603
        list(command),
        check=False,
        env=merged,
        input=stdin,
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
    )
    print(result.stdout, end="")
    if result.returncode != 0:
        raise subprocess.CalledProcessError(result.returncode, list(command), output=result.stdout)
    return result.stdout


def release_binary(
    run: Runner, binary: Binary, version: str, revision: str, publish: bool, dist: Path = DIST
) -> list[Path]:
    """Builds the archives and the checksum file of a program, and with publish signs them."""
    dist.mkdir(parents=True, exist_ok=True)
    license = (ROOT / "LICENSE").read_bytes()
    archives: dict[str, bytes] = {}
    for goos, goarch in RUNNER_PLATFORMS:
        with tempfile.TemporaryDirectory() as tmp:
            program = Path(tmp) / binary_name(goos, binary)
            run(
                build_binary_command(binary, version, revision, str(program)),
                {"CGO_ENABLED": "0", "GOOS": goos, "GOARCH": goarch},
                None,
            )
            pack = zip_bytes if goos == "windows" else archive_bytes
            data = pack(program.read_bytes(), license, binary)
            name = archive_name(binary, version, goos, goarch)
            (dist / name).write_bytes(data)
            archives[name] = data
    checksums = dist / checksums_name(version, binary)
    checksums.write_text(checksum_lines(archives))
    files = [dist / name for name in sorted(archives)] + [checksums]
    if publish:
        for file in files:
            bundle = file.with_name(file.name + ".sigstore.json")
            run(["cosign", "sign-blob", "--yes", "--bundle", str(bundle), str(file)], None, None)
    return files


def release_runner(
    run: Runner, version: str, revision: str, publish: bool, dist: Path = DIST
) -> list[Path]:
    """Builds the archives of the runner."""
    return release_binary(run, RUNNER, version, revision, publish, dist)


def release_cli(
    run: Runner, version: str, revision: str, publish: bool, dist: Path = DIST
) -> list[Path]:
    """Builds the archives of the command line tool."""
    return release_binary(run, CLI, version, revision, publish, dist)


def upload_binary(run: Runner, binary: Binary, tag: str, dist: Path = DIST) -> list[str]:
    """Uploads what is not on the release yet: archives, checksum file and signature bundles."""
    version = version_from_tag(tag)
    wanted = sorted(
        [dist / archive_name(binary, version, goos, goarch) for goos, goarch in RUNNER_PLATFORMS]
        + [dist / checksums_name(version, binary)]
    )
    wanted += [file.with_name(file.name + ".sigstore.json") for file in wanted]
    for file in wanted:
        if not file.is_file():
            raise ValueError(f"{file.name} was not built")
    listing = run(
        ["gh", "release", "view", tag, "--json", "assets", "--jq", ".assets[].name"], None, None
    )
    present = set(listing.split())
    missing = [file for file in wanted if file.name not in present]
    if missing:
        run(["gh", "release", "upload", tag, *map(str, missing)], None, None)
    return [file.name for file in missing]


def upload_runner(run: Runner, tag: str, dist: Path = DIST) -> list[str]:
    """Uploads the archives of the runner."""
    return upload_binary(run, RUNNER, tag, dist)


def upload_cli(run: Runner, tag: str, dist: Path = DIST) -> list[str]:
    """Uploads the archives of the command line tool."""
    return upload_binary(run, CLI, tag, dist)


def publish_release(run: Runner, tag: str, root: Path = ROOT) -> None:
    """Makes the draft release public once every asset is there, with the upgrade notes on top.

    One edit sets the notes and publishes, so nobody sees the release without them. A release
    that has the section already, or gets none, keeps its body. A failure leaves the draft.

    A stable release is marked "Latest" only when no public release is higher. Without the flag
    GitHub would mark an older release that is published late.
    """
    version = version_from_tag(tag)
    answer = run(["gh", "release", "view", tag, "--json", "body"], None, None)
    body = json.loads(answer)["body"]
    section = upgrade_notes.render(root, tag)
    edit = ["gh", "release", "edit", tag, "--draft=false"]
    if is_stable(version):
        edit.append(f"--latest={str(highest_release(run, version)).lower()}")
    if not section or upgrade_notes.MARKER in body:
        run(edit, None, None)
        return
    with tempfile.TemporaryDirectory() as directory:
        notes = Path(directory) / "notes.md"
        notes.write_text(f"{section}\n{body}", encoding="utf-8")
        run([*edit, "--notes-file", str(notes)], None, None)


def chart_versions(text: str) -> tuple[str, str]:
    """The `version` and the `appVersion` of a Chart.yaml."""
    version = re.search(r"^version:\s*[\"']?([^\s\"']+)", text, re.M)
    app_version = re.search(r"^appVersion:\s*[\"']?([^\s\"']+)", text, re.M)
    if not version or not app_version:
        raise ValueError("Chart.yaml has no version or no appVersion")
    return version.group(1), app_version.group(1)


def check_chart_versions(text: str, version: str) -> None:
    """The tag and both versions of the chart must agree. Nothing is overwritten to make them."""
    chart_version, app_version = chart_versions(text)
    if chart_version != version or app_version != version:
        raise ValueError(
            f"the tag is {version}, Chart.yaml has version {chart_version} "
            f"and appVersion {app_version}"
        )


def registry_env() -> dict[str, str]:
    """Helm reads the login that docker/login-action wrote."""
    return {"HELM_REGISTRY_CONFIG": str(Path.home() / ".docker" / "config.json")}


def verify_tag(run: Runner, tag: str, check_release: bool = False) -> None:
    """Before anything is built: the tag is on main and matches the charts.

    A manual run also looks for the release. A draft release is listed only to a token with push
    access, so a run that has just created the release does not look: it takes the tag from the
    release step instead.
    """
    version = version_from_tag(tag)
    try:
        run(["git", "merge-base", "--is-ancestor", f"refs/tags/{tag}", "origin/main"], None, None)
    except subprocess.CalledProcessError as error:
        raise ValueError(f"the tag {tag} is not an ancestor of main") from error
    if check_release:
        result = run(["gh", "release", "view", tag, "--json", "tagName,isDraft"], None, None)
        public = json.loads(result)
        if (
            not isinstance(public, dict)
            or public.get("tagName") != tag
            or public.get("isDraft") is not False
        ):
            raise ValueError(f"there is no public GitHub release for {tag}")
    # A tag from before a chart existed is checked without it, so its publish can be repeated.
    listing = run(["git", "ls-tree", "--name-only", f"refs/tags/{tag}", "charts/"], None, None)
    present = {line.removeprefix("charts/") for line in listing.split()}
    for name in CHARTS:
        if name == CHARTS[0] or name in present:
            shown = run(["git", "show", f"refs/tags/{tag}:charts/{name}/Chart.yaml"], None, None)
            check_chart_versions(shown, version)


def with_chart_version(text: str, version: str) -> str:
    """The text of a Chart.yaml with `version` and `appVersion` set to a version."""
    chart_versions(text)
    text = re.sub(r"^version:.*$", f"version: {version}", text, count=1, flags=re.M)
    return re.sub(r"^appVersion:.*$", f'appVersion: "{version}"', text, count=1, flags=re.M)


def release_chart(
    run: Runner,
    version: str,
    owner: str,
    repository: str,
    publish: bool,
    dist: Path = DIST,
    chart_file: Path = CHART_FILE,
    sleep: Callable[[float], None] = time.sleep,
    name: str = "windkraft",
) -> None:
    """Packages a chart and with publish pushes it as OCI and signs its digest.

    A release chart must carry the version of the tag. A main build packages a copy of the chart
    with the version of the build in `version` and `appVersion`: the file in the repository stays
    as it is.
    """
    dist.mkdir(parents=True, exist_ok=True)
    if is_main_build(version):
        with tempfile.TemporaryDirectory() as tmp:
            copy = Path(tmp) / chart_file.parent.name
            shutil.copytree(chart_file.parent, copy)
            target = copy / chart_file.name
            target.write_text(with_chart_version(target.read_text(), version))
            run(["helm", "package", str(copy), "--destination", str(dist)], None, None)
    else:
        check_chart_versions(chart_file.read_text(), version)
        run(["helm", "package", str(chart_file.parent), "--destination", str(dist)], None, None)
    if not publish:
        return
    reference = registry_path(owner, "charts", name)
    env = registry_env()
    package = str(dist / f"{name}-{version}.tgz")
    for attempt in range(1, CHART_PUSH_ATTEMPTS + 1):
        with tempfile.TemporaryDirectory() as tmp:
            pull = [
                "helm",
                "pull",
                f"oci://{reference}",
                "--version",
                version,
                "--destination",
                tmp,
            ]
            try:
                output = lookup(
                    run, pull, env, lambda: package_exists(run, owner, f"charts/{name}")
                )
                break
            except Missing:
                pass
        try:
            output = run(
                ["helm", "push", package, f"oci://{registry_path(owner, 'charts')}"], env, None
            )
            break
        except subprocess.CalledProcessError:
            if attempt == CHART_PUSH_ATTEMPTS:
                raise
            sleep(CHART_PUSH_WAIT_SECONDS)
    sign_if_missing(run, reference, digest_from_output(output), repository)


def git_revision(run: Runner, ref: str = "HEAD") -> str:
    """The full hash of the requested commit."""
    revision = run(["git", "rev-parse", ref], None, None).strip()
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("git gave no commit hash")
    return revision


def main_build_version(
    run: Runner, env: Mapping[str, str], chart_file: Path = CHART_FILE
) -> tuple[str, str]:
    """The version and the revision of a main build, for the head of main only.

    A newer commit on main means the run is stale: a later run builds that one.
    """
    revision = git_revision(run)
    head = run(["git", "rev-parse", "refs/remotes/origin/main"], None, None).strip()
    if head != revision:
        raise ValueError("the checked out commit is not the head of origin/main")
    chart_version, _ = chart_versions(chart_file.read_text())
    return main_version(chart_version, env.get("GITHUB_RUN_NUMBER", ""), revision), revision


@dataclass(frozen=True)
class PackageVersion:
    """One version of a package in the registry, as the GitHub API lists it."""

    id: int
    digest: str
    tags: tuple[str, ...]
    created: str


def list_versions(run: Runner, owner: str, package: str) -> list[PackageVersion]:
    """Every version of a package, all pages, newest first."""
    path = f"orgs/{owner.lower()}/packages/container/{quote(package, safe='')}/versions"
    output = run(
        [
            "gh",
            "api",
            "--paginate",
            f"{path}?per_page=100",
            "--jq",
            ".[] | [.id, .name, (.metadata.container.tags // []), .created_at] | @json",
        ],
        None,
        None,
    )
    versions = []
    for line in output.splitlines():
        if line.strip():
            number, digest, tags, created = json.loads(line)
            versions.append(PackageVersion(number, digest, tuple(tags), created))
    return sorted(versions, key=lambda v: (v.created, v.id), reverse=True)


def child_digests(run: Runner, reference: str, digest: str) -> set[str]:
    """The digests of the manifests an image index lists: the platform images and attestations.

    A manifest that is not an index, such as a chart, lists none.
    """
    raw = run(
        ["docker", "buildx", "imagetools", "inspect", "--raw", f"{reference}@{digest}"], None, None
    )
    manifests = json.loads(raw).get("manifests") or []
    return {m["digest"] for m in manifests if DIGEST_PATTERN.fullmatch(m.get("digest", ""))}


def all_tags_are_main_builds(version: PackageVersion) -> bool:
    return bool(version.tags) and all(is_main_build(tag) for tag in version.tags)


def select_main_deletions(
    run: Runner,
    owner: str,
    package: str,
    versions: list[PackageVersion],
    keep: int = MAIN_BUILDS_KEPT,
) -> list[PackageVersion]:
    """The versions to delete: main builds beyond the newest `keep`, with signatures and children.

    Only a version whose every tag is a main-build version counts as a main build. A version with
    any other tag, a release, a pre-release or `latest`, is never selected. A child manifest that a
    version that stays also lists is kept. Any lookup that fails stops the run before anything is
    selected, so nothing is deleted on a guess.
    """
    reference = registry_path(owner, *package.split("/"))
    main = [v for v in versions if all_tags_are_main_builds(v)]
    old = main[keep:]
    old_ids = {v.id for v in old}
    by_digest = {v.digest: v for v in versions}

    def subject(version: PackageVersion) -> str | None:
        """The digest a version is the signature of, or None for any other version."""
        found = [SIGNATURE_TAG.fullmatch(tag) for tag in version.tags]
        if not found or not all(found):
            return None
        subjects = {f"sha256:{m.group(1)}" for m in found if m}
        return subjects.pop() if len(subjects) == 1 else None

    signatures: dict[str, list[PackageVersion]] = {}
    for version in versions:
        target = subject(version)
        if target is not None:
            signatures.setdefault(target, []).append(version)

    # What the versions that stay hold: the children of every other version with a tag, and of the
    # signature of every digest that stays. A signature whose subject is gone stays too.
    shared: set[str] = set()
    for version in versions:
        if version.id in old_ids or not version.tags:
            continue
        target = subject(version)
        if target is not None and target in {v.digest for v in old}:
            continue
        shared |= child_digests(run, reference, version.digest)

    chosen: dict[int, PackageVersion] = {}
    for version in old:
        for signature in signatures.get(version.digest, []):
            chosen[signature.id] = signature
            for child in sorted(child_digests(run, reference, signature.digest) - shared):
                found = by_digest.get(child)
                if found is not None and not found.tags:
                    chosen[found.id] = found
        for child in sorted(child_digests(run, reference, version.digest) - shared):
            found = by_digest.get(child)
            if found is not None and not found.tags:
                chosen[found.id] = found
        chosen[version.id] = version
    return list(chosen.values())


def cleanup_main(
    run: Runner,
    owner: str,
    publish: bool,
    packages: Sequence[str] = MAIN_BUILD_PACKAGES,
    keep: int = MAIN_BUILDS_KEPT,
    out: Callable[[str], None] = print,
) -> list[tuple[str, PackageVersion]]:
    """Deletes the main builds beyond the newest `keep` of each package. Without publish it prints.

    Every package is looked at before one is changed, so a lookup that fails deletes nothing.
    """
    plan: list[tuple[str, PackageVersion]] = []
    for package in packages:
        versions = list_versions(run, owner, package)
        plan += [(package, v) for v in select_main_deletions(run, owner, package, versions, keep)]
    verb = "delete" if publish else "would delete"
    for package, version in plan:
        label = ", ".join(version.tags) or "untagged"
        out(f"{verb} {package} version {version.id} {version.digest} ({label})")
    if not plan:
        out("no main build to delete")
    if publish:
        for package, version in plan:
            path = f"orgs/{owner.lower()}/packages/container/{quote(package, safe='')}"
            run(["gh", "api", "--method", "DELETE", f"{path}/versions/{version.id}"], None, None)
    return plan


def write_outputs(env: Mapping[str, str], lines: str) -> None:
    """Prints name=value lines and adds them to the outputs of the step of the workflow."""
    if env.get("GITHUB_OUTPUT"):
        with open(env["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            output.write(lines)
    print(lines, end="")


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--publish", action="store_true", help="push, sign and upload")
    sub = parser.add_subparsers(dest="step", required=True)
    image = sub.add_parser("image")
    image.add_argument("name", choices=IMAGES)
    steps = (
        "images",
        "pr-images",
        "promotions",
        "runner",
        "runner-upload",
        "cli",
        "cli-upload",
        "chart",
        "verify",
        "verify-release",
        "main-version",
        "cleanup-main",
        "highest",
    )
    for step in (*steps, "publish"):
        parsed = sub.add_parser(step)
        if step == "chart":
            parsed.add_argument("name", nargs="?", choices=CHARTS, default=CHARTS[0])
    args = parser.parse_args(argv[1:])

    env = os.environ
    tag = env.get("RELEASE_TAG", "")
    owner = env.get("REPO_OWNER", "")
    repository = env.get("GITHUB_REPOSITORY", "")
    run = subprocess_runner
    try:
        if args.publish or args.step in (
            "runner-upload",
            "cli-upload",
            "publish",
            "verify",
            "verify-release",
            "main-version",
            "highest",
        ):
            require_workflow(env)
        if args.step == "image":
            if args.publish:
                raise ValueError("only the shared workflow publishes images")
            command = build_command(
                args.name,
                build_version(env),
                git_revision(run),
                owner,
                datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
            )
            run(command, None, None)
        elif args.step in ("images", "pr-images", "promotions"):
            write_outputs(env, image_outputs(run, env, args.step))
        elif args.step == "runner":
            release_runner(run, build_version(env), git_revision(run), args.publish)
        elif args.step == "runner-upload":
            upload_runner(run, tag)
        elif args.step == "cli":
            release_cli(run, build_version(env), git_revision(run), args.publish)
        elif args.step == "cli-upload":
            upload_cli(run, tag)
        elif args.step == "chart":
            release_chart(
                run,
                build_version(env),
                owner,
                repository,
                args.publish,
                chart_file=ROOT / "charts" / args.name / "Chart.yaml",
                name=args.name,
            )
        elif args.step == "main-version":
            version, revision = main_build_version(run, env)
            write_outputs(env, f"version={version}\nrevision={revision}\n")
        elif args.step == "highest":
            highest = highest_release(run, version_from_tag(tag))
            write_outputs(env, f"highest={str(highest).lower()}\n")
        elif args.step == "cleanup-main":
            cleanup_main(run, owner, args.publish)
        elif args.step in ("verify", "verify-release"):
            verify_tag(run, tag, args.step == "verify-release")
            if args.step == "verify":
                revision = git_revision(run, f"refs/tags/{tag}^{{commit}}")
                write_outputs(env, f"revision={revision}\n")
        else:
            publish_release(run, tag)
    except (ValueError, subprocess.CalledProcessError) as error:
        print(f"release: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
