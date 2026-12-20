# SPDX-License-Identifier: Elastic-2.0
"""The publish steps of a release: images, the binaries and the chart.

The binaries are the runner and the command line tool `windkraft`. Each has its own
archives, its own checksum file and its own signatures.

The release workflow calls these steps through the tasks `release:verify`,
`release:image`, `release:runner`, `release:runner-upload`, `release:cli`,
`release:cli-upload`, `release:chart` and `release:publish`. Without `--publish` a step builds
what it can without pushing, signing or uploading anything. With `--publish` it refuses to run
outside the workflow `release` of GitHub Actions.

The tag comes from RELEASE_TAG, for example `v1.2.3`. The registry owner comes
from REPO_OWNER and is written in lower case. The revision is the full commit
hash of the checkout.

A step completes what is missing and never overwrites: an image or a chart that
is already in the registry is only signed if it has no signature, and a runner
asset that is already on the release is not uploaded again.

Usage:
    python scripts/release.py verify
    python scripts/release.py verify-release
    python scripts/release.py [--publish] image api|app|docs
    python scripts/release.py [--publish] runner
    python scripts/release.py runner-upload
    python scripts/release.py [--publish] cli
    python scripts/release.py cli-upload
    python scripts/release.py [--publish] chart
    python scripts/release.py publish
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import io
import json
import os
import re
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
IMAGES = ("api", "app", "docs", "landing")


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
# The scanner of the build writes one SBOM attestation per platform into the image index. The
# signature of the index covers them. The scanner is pinned like every other image.
SBOM_SCANNER = (
    "docker/buildkit-syft-scanner:1.9.0@sha256:"
    "e930c2697be77cb7271d316ecfa78768b5eac73de3b16018ed38eb0ea0b5a7cb"
)
OIDC_ISSUER = "https://token.actions.githubusercontent.com"
TAG_PATTERN = re.compile(r"v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)")
DIGEST_PATTERN = re.compile(r"sha256:[0-9a-f]{64}")
# What a registry or a tool says about something that is not there. Any other error stops the run.
NOT_FOUND = re.compile(r"not found|manifest unknown|name unknown|no such manifest|\b404\b", re.I)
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
    return match.group(1)


def is_stable(version: str) -> bool:
    """A version with a pre-release part has a dash."""
    return "-" not in version


def registry_path(owner: str, *parts: str) -> str:
    """The lower case registry path below an owner."""
    if not owner:
        raise ValueError("the registry owner is empty")
    return "/".join([REGISTRY, owner.lower(), *parts]).lower()


def image_tags(reference: str, version: str) -> list[str]:
    """The version always, and latest for a stable release only."""
    tags = [f"{reference}:{version}"]
    if is_stable(version):
        tags.append(f"{reference}:latest")
    return tags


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
    metadata_file: str,
    publish: bool,
) -> list[str]:
    """The multi-platform build of one image. With publish it pushes and adds the SBOM."""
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
    if publish:
        command += ["--metadata-file", metadata_file, "--sbom", f"generator={SBOM_SCANNER}"]
        command += ["--push"]
    for tag in image_tags(reference, version):
        command += ["--tag", tag]
    return [*command, "."]


def digest_from_metadata(text: str) -> str:
    """Reads the digest of the pushed image from the metadata file of buildx."""
    digest = json.loads(text).get("containerimage.digest", "")
    if not DIGEST_PATTERN.fullmatch(digest):
        raise ValueError("the build metadata has no image digest")
    return digest


def digest_from_output(output: str) -> str:
    """Reads the digest from the output of `helm push` or `helm pull`."""
    found = DIGEST_PATTERN.findall(output)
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
    """The digest of an image version that is already in the registry, or None."""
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
    found = DIGEST_PATTERN.findall(output)
    return found[0] if found else None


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
    """Signs an image or a chart by digest, unless the workflow already did."""
    target = f"{reference}@{digest}"
    if not is_signed(run, target, repository):
        run(["cosign", "sign", "--yes", target], None, None)


def release_image(
    run: Runner,
    name: str,
    tag: str,
    owner: str,
    repository: str,
    revision: str,
    publish: bool,
    now: datetime,
) -> None:
    version = version_from_tag(tag)
    reference = registry_path(owner, f"windkraft-{name}")
    created = now.strftime("%Y-%m-%dT%H:%M:%SZ")
    if not publish:
        run(build_command(name, version, revision, owner, created, "", False), None, None)
        return
    digest = published_digest(run, owner, f"windkraft-{name}", version)
    if digest is None:
        with tempfile.TemporaryDirectory() as tmp:
            metadata = Path(tmp) / "metadata.json"
            command = build_command(name, version, revision, owner, created, str(metadata), True)
            run(command, None, None)
            digest = digest_from_metadata(metadata.read_text())
    sign_if_missing(run, reference, digest, repository)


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
    run: Runner, binary: Binary, tag: str, revision: str, publish: bool, dist: Path = DIST
) -> list[Path]:
    """Builds the archives and the checksum file of a program, and with publish signs them."""
    version = version_from_tag(tag)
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
    run: Runner, tag: str, revision: str, publish: bool, dist: Path = DIST
) -> list[Path]:
    """Builds the archives of the runner."""
    return release_binary(run, RUNNER, tag, revision, publish, dist)


def release_cli(
    run: Runner, tag: str, revision: str, publish: bool, dist: Path = DIST
) -> list[Path]:
    """Builds the archives of the command line tool."""
    return release_binary(run, CLI, tag, revision, publish, dist)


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


def publish_release(run: Runner, tag: str) -> None:
    """Makes the draft release public once every asset is there. Does nothing to a public one."""
    version_from_tag(tag)
    run(["gh", "release", "edit", tag, "--draft=false"], None, None)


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
    """Before anything is built: the tag is on main and matches the chart.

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
        listing = run(
            [
                "gh",
                "release",
                "list",
                "--limit",
                "1000",
                "--json",
                "tagName",
                "--jq",
                ".[].tagName",
            ],
            None,
            None,
        )
        if tag not in listing.split():
            raise ValueError(f"there is no GitHub release for {tag}")
    shown = run(["git", "show", f"refs/tags/{tag}:charts/windkraft/Chart.yaml"], None, None)
    check_chart_versions(shown, version)


def release_chart(
    run: Runner,
    tag: str,
    owner: str,
    repository: str,
    publish: bool,
    dist: Path = DIST,
    chart_file: Path = CHART_FILE,
    sleep: Callable[[float], None] = time.sleep,
) -> None:
    """Packages the chart and with publish pushes it as OCI and signs its digest."""
    version = version_from_tag(tag)
    check_chart_versions(chart_file.read_text(), version)
    dist.mkdir(parents=True, exist_ok=True)
    run(["helm", "package", str(chart_file.parent), "--destination", str(dist)], None, None)
    if not publish:
        return
    reference = registry_path(owner, "charts", "windkraft")
    env = registry_env()
    package = str(dist / f"windkraft-{version}.tgz")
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
                    run, pull, env, lambda: package_exists(run, owner, "charts/windkraft")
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


def git_revision(run: Runner) -> str:
    """The full hash of the commit that is checked out."""
    revision = run(["git", "rev-parse", "HEAD"], None, None).strip()
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("git gave no commit hash")
    return revision


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--publish", action="store_true", help="push, sign and upload")
    sub = parser.add_subparsers(dest="step", required=True)
    image = sub.add_parser("image")
    image.add_argument("name", choices=IMAGES)
    steps = ("runner", "runner-upload", "cli", "cli-upload", "chart", "verify", "verify-release")
    for step in (*steps, "publish"):
        sub.add_parser(step)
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
        ):
            require_workflow(env)
        if args.step == "image":
            revision = git_revision(run)
            release_image(
                run, args.name, tag, owner, repository, revision, args.publish, datetime.now(UTC)
            )
        elif args.step == "runner":
            release_runner(run, tag, git_revision(run), args.publish)
        elif args.step == "runner-upload":
            upload_runner(run, tag)
        elif args.step == "cli":
            release_cli(run, tag, git_revision(run), args.publish)
        elif args.step == "cli-upload":
            upload_cli(run, tag)
        elif args.step == "chart":
            release_chart(run, tag, owner, repository, args.publish)
        elif args.step in ("verify", "verify-release"):
            verify_tag(run, tag, args.step == "verify-release")
        else:
            publish_release(run, tag)
    except (ValueError, subprocess.CalledProcessError) as error:
        print(f"release: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
