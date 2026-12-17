# SPDX-License-Identifier: Elastic-2.0
"""The publish steps of a release: images, runner binaries and the chart.

The release workflow calls these steps through the tasks `release:image`,
`release:runner` and `release:chart`. Without `--publish` a step builds what it
can without pushing, signing or uploading anything.

The tag comes from RELEASE_TAG, for example `v1.2.3`. The registry owner comes
from REPO_OWNER and is written in lower case. The revision comes from REVISION.

Usage:
    python scripts/release.py image api|app [--publish]
    python scripts/release.py runner [--publish]
    python scripts/release.py chart [--publish]
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
import tarfile
import tempfile
from collections.abc import Callable, Sequence
from datetime import UTC, datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DIST = ROOT / "dist"
REGISTRY = "ghcr.io"
IMAGE_PLATFORMS = ("linux/amd64", "linux/arm64")
RUNNER_PLATFORMS = (("linux", "amd64"), ("linux", "arm64"), ("darwin", "arm64"))
IMAGES = ("api", "app")
TAG_PATTERN = re.compile(r"v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)")
DIGEST_PATTERN = re.compile(r"sha256:[0-9a-f]{64}")

Runner = Callable[[Sequence[str], dict[str, str] | None, str | None], str]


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


def build_command(
    name: str, version: str, revision: str, owner: str, created: str, metadata_file: str
) -> list[str]:
    """The multi-platform build and push of one image."""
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
        "--metadata-file",
        metadata_file,
        "--push",
    ]
    for tag in image_tags(reference, version):
        command += ["--tag", tag]
    return [*command, "."]


def digest_from_metadata(text: str) -> str:
    """Reads the digest of the pushed image from the metadata file of buildx."""
    digest = json.loads(text).get("containerimage.digest", "")
    if not DIGEST_PATTERN.fullmatch(digest):
        raise ValueError("the build metadata has no image digest")
    return digest


def digest_from_push(output: str) -> str:
    """Reads the digest from the output of `helm push`."""
    found = DIGEST_PATTERN.findall(output)
    if not found:
        raise ValueError("helm push printed no digest")
    return found[-1]


def runner_archive_name(version: str, goos: str, goarch: str) -> str:
    return f"windkraft-runner_{version}_{goos}_{goarch}.tar.gz"


def checksums_name(version: str) -> str:
    return f"windkraft-runner_{version}_checksums.txt"


def checksum_lines(files: dict[str, bytes]) -> str:
    """The lines of a checksum file in the format of sha256sum, sorted by name."""
    return "".join(
        f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in sorted(files.items())
    )


def runner_build_command(version: str, revision: str, output: str) -> list[str]:
    ldflags = f"-s -w -X main.version={version} -X main.revision={revision}"
    return ["go", "build", "-trimpath", "-ldflags", ldflags, "-o", output, "./cmd/runner"]


def subprocess_runner(
    command: Sequence[str], env: dict[str, str] | None = None, stdin: str | None = None
) -> str:
    """Runs a command, lets its output through and returns it."""
    merged = {**os.environ, **(env or {})}
    result = subprocess.run(  # noqa: S603
        list(command),
        check=True,
        env=merged,
        input=stdin,
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
    )
    print(result.stdout, end="")
    return result.stdout


def sign_and_attest(run: Runner, reference: str, digest: str, sbom: Path) -> None:
    """Signs an image by digest and attaches its SBOM as a signed attestation."""
    target = f"{reference}@{digest}"
    run(["syft", "scan", target, "--output", f"spdx-json={sbom}"], None, None)
    run(["cosign", "sign", "--yes", target], None, None)
    run(
        [
            "cosign",
            "attest",
            "--yes",
            "--type",
            "spdxjson",
            "--predicate",
            str(sbom),
            target,
        ],
        None,
        None,
    )


def published_digest(run: Runner, reference: str, version: str) -> str | None:
    """The digest of an image version that is already in the registry, or None."""
    try:
        output = run(
            [
                "docker",
                "buildx",
                "imagetools",
                "inspect",
                f"{reference}:{version}",
                "--format",
                "{{.Manifest.Digest}}",
            ],
            None,
            None,
        )
    except subprocess.CalledProcessError:
        return None
    found = DIGEST_PATTERN.findall(output)
    return found[0] if found else None


def chart_published(run: Runner, owner: str, version: str) -> bool:
    """Whether the chart version is already in the registry."""
    try:
        run(
            [
                "helm",
                "show",
                "chart",
                f"oci://{registry_path(owner, 'charts', 'windkraft')}",
                "--version",
                version,
            ],
            None,
            None,
        )
    except subprocess.CalledProcessError:
        return False
    return True


def release_image(
    run: Runner, name: str, tag: str, owner: str, revision: str, publish: bool, now: datetime
) -> None:
    version = version_from_tag(tag)
    reference = registry_path(owner, f"windkraft-{name}")
    with tempfile.TemporaryDirectory() as tmp:
        if publish:
            # A published version is never overwritten. A repeat after a failure that came
            # later, in the signing, only signs what is there.
            existing = published_digest(run, reference, version)
            if existing:
                sign_and_attest(run, reference, existing, Path(tmp) / "sbom.spdx.json")
                return
        metadata = Path(tmp) / "metadata.json"
        command = build_command(
            name, version, revision, owner, now.strftime("%Y-%m-%dT%H:%M:%SZ"), str(metadata)
        )
        if not publish:
            command.remove("--push")
            command.remove("--metadata-file")
            command.remove(str(metadata))
        run(command, None, None)
        if publish:
            digest = digest_from_metadata(metadata.read_text())
            sign_and_attest(run, reference, digest, Path(tmp) / "sbom.spdx.json")


def release_runner(
    run: Runner, tag: str, revision: str, publish: bool, dist: Path = DIST
) -> list[Path]:
    """Builds the archives and the checksum file, and with publish signs and uploads them."""
    version = version_from_tag(tag)
    dist.mkdir(parents=True, exist_ok=True)
    archives: dict[str, bytes] = {}
    for goos, goarch in RUNNER_PLATFORMS:
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp) / "windkraft-runner"
            run(
                runner_build_command(version, revision, str(binary)),
                {"CGO_ENABLED": "0", "GOOS": goos, "GOARCH": goarch},
                None,
            )
            name = runner_archive_name(version, goos, goarch)
            path = dist / name
            with tarfile.open(path, "w:gz") as archive:
                archive.add(binary, arcname="windkraft-runner")
                archive.add(ROOT / "LICENSE", arcname="LICENSE")
            archives[name] = path.read_bytes()
    checksums = dist / checksums_name(version)
    checksums.write_text(checksum_lines(archives))
    files = [dist / name for name in sorted(archives)] + [checksums]
    if publish:
        bundles: list[Path] = []
        for file in files:
            bundle = file.with_name(file.name + ".sigstore.json")
            run(["cosign", "sign-blob", "--yes", "--bundle", str(bundle), str(file)], None, None)
            bundles.append(bundle)
        run(["gh", "release", "upload", tag, *map(str, files), *map(str, bundles)], None, None)
        files += bundles
    return files


def release_chart(
    run: Runner,
    tag: str,
    owner: str,
    publish: bool,
    actor: str,
    token: str,
    dist: Path = DIST,
) -> None:
    """Packages the chart and with publish pushes it as OCI and signs its digest."""
    version = version_from_tag(tag)
    dist.mkdir(parents=True, exist_ok=True)
    run(
        [
            "helm",
            "package",
            "charts/windkraft",
            "--version",
            version,
            "--app-version",
            version,
            "--destination",
            str(dist),
        ],
        None,
        None,
    )
    if not publish:
        return
    run(
        ["helm", "registry", "login", REGISTRY, "--username", actor, "--password-stdin"],
        None,
        token,
    )
    if chart_published(run, owner, version):
        raise ValueError(f"the chart {version} is already published and is never overwritten")
    destination = f"oci://{registry_path(owner, 'charts')}"
    pushed = run(["helm", "push", str(dist / f"windkraft-{version}.tgz"), destination], None, None)
    digest = digest_from_push(pushed)
    run(
        ["cosign", "sign", "--yes", f"{registry_path(owner, 'charts', 'windkraft')}@{digest}"],
        None,
        None,
    )


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--publish", action="store_true", help="push, sign and upload")
    sub = parser.add_subparsers(dest="step", required=True)
    image = sub.add_parser("image")
    image.add_argument("name", choices=IMAGES)
    sub.add_parser("runner")
    sub.add_parser("chart")
    args = parser.parse_args(argv[1:])

    tag = os.environ.get("RELEASE_TAG", "")
    owner = os.environ.get("REPO_OWNER", "")
    revision = os.environ.get("REVISION", "") or "unknown"
    try:
        if args.step == "image":
            release_image(
                subprocess_runner, args.name, tag, owner, revision, args.publish, datetime.now(UTC)
            )
        elif args.step == "runner":
            release_runner(subprocess_runner, tag, revision, args.publish)
        else:
            release_chart(
                subprocess_runner,
                tag,
                owner,
                args.publish,
                os.environ.get("REGISTRY_ACTOR", ""),
                os.environ.get("REGISTRY_TOKEN", ""),
            )
    except (ValueError, subprocess.CalledProcessError) as error:
        print(f"release: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
