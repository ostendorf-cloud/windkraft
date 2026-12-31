# SPDX-License-Identifier: Elastic-2.0
"""Tests of the release steps, with every command replaced."""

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
import unittest
import zipfile
from collections.abc import Mapping, Sequence
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))
sys.path.insert(0, str(ROOT / "tests"))

import clean_environment  # noqa: E402, F401
import release  # noqa: E402

DIGEST = "sha256:" + "a" * 64
REVISION = "b" * 40
REPO = "Owner/windkraft"


class Recorder:
    """Records commands. A command that starts like a key of `fail` fails with its output.
    A command that starts like a key of `answers` returns that text."""

    def __init__(
        self, answers: dict[str, str] | None = None, fail: dict[str, str] | None = None
    ) -> None:
        self.commands: list[list[str]] = []
        self.envs: list[Mapping[str, str] | None] = []
        self.answers = answers or {}
        self.fail = fail or {}

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None
    ) -> str:
        command = list(command)
        line = " ".join(command)
        self.commands.append(command)
        self.envs.append(env)
        for prefix, output in self.fail.items():
            if line.startswith(prefix):
                raise subprocess.CalledProcessError(1, command, output=output)
        if command[0] == "go":
            Path(command[command.index("-o") + 1]).write_bytes(b"binary")
        for prefix, answer in self.answers.items():
            if line.startswith(prefix):
                return answer
        return ""

    def lines(self) -> list[str]:
        return [" ".join(c) for c in self.commands]


# A registry that has nothing, a signature check that finds none.
ABSENT = {
    "docker buildx imagetools": "ERROR: ghcr.io/o/i:1.0.0: not found",
    "helm pull": "Error: manifest unknown",
    "cosign verify": "Error: no signatures found",
}


class TagTest(unittest.TestCase):
    def test_a_release_tag_gives_the_version(self) -> None:
        self.assertEqual(release.version_from_tag("v1.2.3"), "1.2.3")
        self.assertEqual(release.version_from_tag("v1.2.3-rc.1"), "1.2.3-rc.1")

    def test_anything_else_is_refused(self) -> None:
        for tag in ("", "1.2.3", "v1.2", "v1.2.3;rm", "latest", "v1.2.3 ", "../v1.2.3", "v1.2.3\n"):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                release.version_from_tag(tag)

    def test_only_a_version_without_pre_release_is_stable(self) -> None:
        self.assertTrue(release.is_stable("1.2.3"))
        self.assertFalse(release.is_stable("1.2.3-rc.1"))


MAIN_VERSION = "0.7.2-main.42.g45f9680"
FULL_HASH = "45f9680" + "a" * 33


class MainVersionTest(unittest.TestCase):
    def test_the_version_is_the_next_patch_the_run_and_the_short_hash(self) -> None:
        self.assertEqual(release.main_version("0.7.1", "42", FULL_HASH), MAIN_VERSION)
        self.assertEqual(release.main_version("1.9.9", "7", FULL_HASH), "1.9.10-main.7.g45f9680")

    def test_a_hash_that_starts_with_a_digit_is_still_semver(self) -> None:
        # SemVer forbids a numeric identifier with a leading zero. The g avoids that.
        semver = re.compile(
            r"(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)"
            r"(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)"
            r"(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?"
        )
        for revision in ("0123456" + "a" * 33, "0000000" + "1" * 33, "1234567" + "f" * 33):
            version = release.main_version("0.7.1", "1", revision)
            with self.subTest(version=version):
                self.assertIsNotNone(semver.fullmatch(version))
                self.assertTrue(release.is_main_build(version))

    def test_it_is_never_stable_and_never_a_release_version(self) -> None:
        self.assertFalse(release.is_stable(MAIN_VERSION))

    def test_bad_input_is_refused(self) -> None:
        for chart_version in ("", "0.7", "0.7.1-rc.1", "v0.7.1"):
            with self.subTest(chart_version=chart_version), self.assertRaises(ValueError):
                release.main_version(chart_version, "42", FULL_HASH)
        for run_number in ("", "0", "x", "4 2", "042"):
            with self.subTest(run_number=run_number), self.assertRaises(ValueError):
                release.main_version("0.7.1", run_number, FULL_HASH)
        for revision in ("", "45f9680", "G" * 40, "A" * 40):
            with self.subTest(revision=revision), self.assertRaises(ValueError):
                release.main_version("0.7.1", "42", revision)

    def test_the_pattern_matches_only_a_main_build(self) -> None:
        for good in (MAIN_VERSION, "10.20.30-main.1.g0000000"):
            self.assertTrue(release.is_main_build(good))
        for bad in (
            "0.7.2",
            "0.7.2-rc.1",
            "0.7.2-main.42.45f9680",
            "0.7.2-main.42.g45f968",
            "0.7.2-main.42.g45f96800",
            "0.7.2-main.42.gABCDEF0",
            "0.7.2-main.42.g45f9680\n",
            "v0.7.2-main.42.g45f9680",
            "latest",
        ):
            self.assertFalse(release.is_main_build(bad), bad)


class BuildVersionTest(unittest.TestCase):
    def test_a_tag_gives_the_release_version(self) -> None:
        self.assertEqual(release.build_version({"RELEASE_TAG": "v1.2.3"}), "1.2.3")
        self.assertEqual(
            release.build_version({"RELEASE_TAG": "v1.2.3", "BUILD_VERSION": ""}), "1.2.3"
        )

    def test_a_build_version_gives_the_main_version(self) -> None:
        self.assertEqual(release.build_version({"BUILD_VERSION": MAIN_VERSION}), MAIN_VERSION)
        self.assertEqual(
            release.build_version({"BUILD_VERSION": MAIN_VERSION, "RELEASE_TAG": ""}), MAIN_VERSION
        )

    def test_a_build_version_that_is_not_a_main_build_is_refused(self) -> None:
        for build in ("1.2.3", "v1.2.3", "1.2.3-rc.1", "0.7.2-main.42", "x"):
            with self.subTest(build=build), self.assertRaises(ValueError):
                release.build_version({"BUILD_VERSION": build})

    def test_both_set_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.build_version({"BUILD_VERSION": MAIN_VERSION, "RELEASE_TAG": "v1.2.3"})

    def test_neither_set_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.build_version({})


class MainBuildTagTest(unittest.TestCase):
    def test_a_release_tag_never_looks_like_a_main_build(self) -> None:
        for tag in ("v0.7.2-main.42.g45f9680", "v1.0.0-main.1", "v1.0.0-rc.1-main.2"):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                release.version_from_tag(tag)

    def test_a_pre_release_with_main_in_a_word_is_not_refused_by_accident(self) -> None:
        self.assertEqual(release.version_from_tag("v1.0.0-mainline.1"), "1.0.0-mainline.1")


class MainVersionStepTest(unittest.TestCase):
    def run_step(self, run: Recorder, env: dict[str, str]) -> tuple[str, str]:
        with tempfile.TemporaryDirectory() as tmp:
            chart = Path(tmp) / "Chart.yaml"
            chart.write_text('version: 0.7.1\nappVersion: "0.7.1"\n')
            return release.main_build_version(run, env, chart)

    def test_the_head_of_main_gives_version_and_revision(self) -> None:
        run = Recorder(
            {
                "git rev-parse HEAD": FULL_HASH + "\n",
                "git rev-parse refs/remotes/origin/main": FULL_HASH,
            }
        )
        version, revision = self.run_step(run, {"GITHUB_RUN_NUMBER": "42"})
        self.assertEqual((version, revision), (MAIN_VERSION, FULL_HASH))

    def test_a_commit_that_is_not_the_head_of_main_is_refused(self) -> None:
        run = Recorder(
            {
                "git rev-parse HEAD": FULL_HASH + "\n",
                "git rev-parse refs/remotes/origin/main": REVISION,
            }
        )
        with self.assertRaises(ValueError):
            self.run_step(run, {"GITHUB_RUN_NUMBER": "42"})

    def test_a_missing_run_number_is_refused(self) -> None:
        run = Recorder(
            {
                "git rev-parse HEAD": FULL_HASH + "\n",
                "git rev-parse refs/remotes/origin/main": FULL_HASH,
            }
        )
        with self.assertRaises(ValueError):
            self.run_step(run, {})


class WorkflowGuardTest(unittest.TestCase):
    def test_publishing_needs_the_release_workflow_of_actions(self) -> None:
        release.require_workflow({"GITHUB_ACTIONS": "true", "GITHUB_WORKFLOW": "release"})
        for env in (
            {},
            {"GITHUB_ACTIONS": "true"},
            {"GITHUB_ACTIONS": "true", "GITHUB_WORKFLOW": "check"},
            {"GITHUB_WORKFLOW": "release"},
        ):
            with self.subTest(env=env), self.assertRaises(ValueError):
                release.require_workflow(env)

    def test_the_identity_names_the_workflow_on_main(self) -> None:
        self.assertEqual(
            release.signer_identity("ostendorf-cloud/windkraft"),
            "https://github.com/ostendorf-cloud/windkraft/.github/workflows/release.yaml@refs/heads/main",
        )
        with self.assertRaises(ValueError):
            release.signer_identity("no-slash")


class RegistryTest(unittest.TestCase):
    def test_paths_are_lower_case(self) -> None:
        self.assertEqual(
            release.registry_path("Ostendorf-Cloud", "windkraft-api"),
            "ghcr.io/ostendorf-cloud/windkraft-api",
        )
        self.assertEqual(
            release.registry_path("Ostendorf-Cloud", "charts", "windkraft"),
            "ghcr.io/ostendorf-cloud/charts/windkraft",
        )

    def test_an_empty_owner_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.registry_path("", "x")


class BuildCommandTest(unittest.TestCase):
    def test_local_build_keeps_both_platforms_labels_and_version(self) -> None:
        command = release.build_command("api", "1.0.0", REVISION, "Owner", "now")
        joined = " ".join(command)
        self.assertIn("--platform linux/amd64,linux/arm64", joined)
        self.assertIn("--file build/api/Containerfile", joined)
        self.assertIn("--build-arg VERSION=1.0.0", joined)
        self.assertIn(f"--build-arg REVISION={REVISION}", joined)
        self.assertIn("--label org.opencontainers.image.created=now", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-api:1.0.0", joined)
        self.assertNotIn(":latest", joined)
        self.assertEqual(command[-1], ".")

    def test_every_image_has_a_containerfile(self) -> None:
        self.assertEqual(release.IMAGES, ("api", "app", "docs", "landing", "runner"))
        for name in release.IMAGES:
            self.assertTrue((release.ROOT / "build" / name / "Containerfile").is_file(), name)

    def test_the_docs_image_builds_from_its_own_containerfile(self) -> None:
        command = release.build_command("docs", "1.0.0", REVISION, "Owner", "now")
        joined = " ".join(command)
        self.assertIn("--file build/docs/Containerfile", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-docs:1.0.0", joined)

    def test_the_landing_image_builds_from_its_own_containerfile(self) -> None:
        command = release.build_command("landing", "1.0.0", REVISION, "Owner", "now")
        joined = " ".join(command)
        self.assertIn("--file build/landing/Containerfile", joined)
        self.assertIn("--build-arg ACTIVITY_OWNER=Owner", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-landing:1.0.0", joined)

    def test_without_latest_the_version_is_the_only_tag(self) -> None:
        command = release.build_command("app", "1.0.0", "abc", "o", "now")
        self.assertNotIn("latest", " ".join(command))

    def test_without_publish_nothing_is_pushed(self) -> None:
        command = release.build_command("app", "1.0.0", "abc", "o", "now")
        for flag in ("--push", "--sbom", "--metadata-file"):
            self.assertNotIn(flag, command)


class DigestTest(unittest.TestCase):
    def test_reads_the_digest_from_helm(self) -> None:
        self.assertEqual(release.digest_from_output(f"Pushed: x\nDigest: {DIGEST}\n"), DIGEST)
        with self.assertRaises(ValueError):
            release.digest_from_output("nothing")


class LookupTest(unittest.TestCase):
    def test_only_not_found_counts_as_absent(self) -> None:
        for output in (
            "ERROR: ghcr.io/ostendorf-cloud/windkraft-api:0.1.0: not found",
            f"ERROR: ghcr.io/o/windkraft-api:{MAIN_VERSION}: not found",
            'Error: failed to perform "FetchReference" on source: '
            "ghcr.io/ostendorf-cloud/charts/windkraft-runner:0.1.0: not found",
            "gh: Package not found. (HTTP 404)",
            "MANIFEST_UNKNOWN: manifest unknown",
            "name unknown",
        ):
            with self.subTest(output=output), self.assertRaises(release.Missing):
                release.lookup(Recorder(fail={"x": output}), ["x"])

    def test_any_other_error_stops_the_run(self) -> None:
        for output in (
            "connection refused",
            "x509: certificate",
            "503",
            "ERROR: ghcr.io/o/windkraft-api:1.2.404: connection reset by peer",
            'exec: "docker-credential-x": executable file not found in $PATH',
            "sh: docker: not found",
            f"ERROR: ghcr.io/o/windkraft-api@{DIGEST}: not found",
        ):
            with self.subTest(output=output), self.assertRaises(subprocess.CalledProcessError):
                release.lookup(Recorder(fail={"x": output}), ["x"])

    def test_an_image_lookup_returns_none_only_when_not_found(self) -> None:
        run = Recorder(fail=ABSENT)
        self.assertIsNone(release.published_digest(run, "o", "windkraft-api", "1.0.0"))
        run = Recorder(fail={"docker buildx imagetools": "connection reset"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.published_digest(run, "o", "windkraft-api", "1.0.0")


class DeniedLookupTest(unittest.TestCase):
    def test_denied_counts_as_absent_only_when_the_package_does_not_exist(self) -> None:
        run = Recorder(fail={"x": "denied: requested access to the resource is denied"})
        with self.assertRaises(release.Missing):
            release.lookup(run, ["x"], None, lambda: False)

    def test_denied_for_a_package_that_exists_is_an_error(self) -> None:
        run = Recorder(fail={"x": "denied: requested access to the resource is denied"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.lookup(run, ["x"], None, lambda: True)

    def test_denied_without_a_check_is_an_error(self) -> None:
        run = Recorder(fail={"x": "denied"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.lookup(run, ["x"])

    def test_status_codes_match_whole_words_only(self) -> None:
        for output in ("error 5404 upstream", "port 14040", "request id 1404abc"):
            with self.subTest(output=output), self.assertRaises(subprocess.CalledProcessError):
                release.lookup(Recorder(fail={"x": output}), ["x"])

    def test_the_package_is_asked_of_the_github_api(self) -> None:
        run = Recorder()
        self.assertTrue(release.package_exists(run, "Owner", "charts/windkraft"))
        self.assertEqual(
            run.commands[0],
            ["gh", "api", "orgs/owner/packages/container/charts%2Fwindkraft", "--silent"],
        )
        self.assertFalse(
            release.package_exists(Recorder(fail={"gh api": "HTTP 404: Not Found"}), "o", "p")
        )
        with self.assertRaises(subprocess.CalledProcessError):
            release.package_exists(Recorder(fail={"gh api": "HTTP 500"}), "o", "p")

    def test_a_first_push_of_an_image_package_is_not_blocked_by_denied(self) -> None:
        run = Recorder(
            fail={
                "docker buildx imagetools": "denied: requested access to the resource is denied",
                "gh api": "HTTP 404: Not Found",
                "cosign verify": "no signatures found",
            },
            answers={"git tag": "v1.0.0\n"},
        )
        self.assertIsNone(release.published_digest(run, "Owner", "windkraft-api", "1.0.0"))


class SigningTest(unittest.TestCase):
    def test_an_unsigned_digest_is_signed(self) -> None:
        run = Recorder(fail={"cosign verify": "Error: no signatures found"})
        release.sign_if_missing(run, "ghcr.io/o/i", DIGEST, REPO)
        self.assertEqual(run.lines()[-1], f"cosign sign --yes ghcr.io/o/i@{DIGEST}")

    def test_a_signed_digest_is_left_alone(self) -> None:
        run = Recorder()
        release.sign_if_missing(run, "ghcr.io/o/i", DIGEST, REPO)
        self.assertFalse(any(c[:2] == ["cosign", "sign"] for c in run.commands))
        self.assertIn(f"--certificate-identity {release.signer_identity(REPO)}", run.lines()[0])

    def test_another_error_of_the_check_stops_the_run(self) -> None:
        run = Recorder(fail={"cosign verify": "Error: unauthorized"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.sign_if_missing(run, "ghcr.io/o/i", DIGEST, REPO)


class ReleaseImageTest(unittest.TestCase):
    def test_a_lookup_without_exactly_one_digest_builds_nothing(self) -> None:
        for output in (
            "",
            "WARNING: no digest here\n",
            f"{DIGEST}\n{DIGEST}\n",
            DIGEST[:-1] + "\n",
            DIGEST + "a\n",
        ):
            run = Recorder({"docker buildx imagetools": output, "git tag": "v1.0.0\n"})
            with self.subTest(output=output):
                with self.assertRaises(ValueError):
                    release.published_digest(run, "Owner", "windkraft-api", "1.0.0")
                self.assertEqual(len(run.commands), 1)
                self.assertEqual(run.commands[0][:4], ["docker", "buildx", "imagetools", "inspect"])

    env = {
        "REPO_OWNER": "Owner",
        "GITHUB_REPOSITORY": REPO,
        "BUILD_SHA": REVISION,
        "RELEASE_TAG": "v1.0.0",
    }
    files = "\n".join(f"build/{name}/Containerfile" for name in release.IMAGES)

    def test_pr_and_stage_inputs(self) -> None:
        run = Recorder(
            {"git ls-tree": self.files}, {"docker buildx": "ERROR: ghcr.io/o/i:1.0.0: not found"}
        )
        pr = release.image_outputs(run, {**self.env, "GITHUB_SHA": REVISION}, "pr-images")
        self.assertEqual(len(json.loads(pr.split("=", 1)[1])), 5)
        stage = {**self.env, "RELEASE_TAG": "", "BUILD_VERSION": MAIN_VERSION}
        output = release.image_outputs(run, stage, "images")
        images, tags = (json.loads(line.split("=", 1)[1]) for line in output.splitlines())
        self.assertEqual(tags, [MAIN_VERSION])
        self.assertEqual(
            [x["name"] for x in images],
            [f"ghcr.io/owner/windkraft-{n}" for n in ("api", "app", "runner")],
        )
        self.assertIn(REVISION, run.commands[0])

    def test_only_a_tagged_dispatch_can_skip_a_missing_containerfile(self) -> None:
        path = "build/api/Containerfile"
        files = self.files.replace(path, "")
        dispatch = {**self.env, "GITHUB_EVENT_NAME": "workflow_dispatch"}
        for step, env in (
            ("pr-images", {**self.env, "GITHUB_SHA": REVISION}),
            ("images", {**dispatch, "RELEASE_TAG": "", "BUILD_VERSION": MAIN_VERSION}),
            ("images", {**self.env, "GITHUB_EVENT_NAME": "push"}),
        ):
            with self.subTest(step=step, env=env):
                run = Recorder({"git ls-tree": files, "docker buildx": DIGEST})
                with self.assertRaisesRegex(ValueError, path):
                    release.image_outputs(run, env, step)
                self.assertEqual(len(run.commands), 1)

        run = Recorder({"git ls-tree": files}, ABSENT)
        output = release.image_outputs(run, dispatch, "images")
        images = json.loads(output.splitlines()[0].split("=", 1)[1])
        self.assertEqual([image["file"] for image in images], files.split())

    def test_backfill_verifies_legacy_and_builds_only_missing_files_at_tag(self) -> None:
        files = "build/api/Containerfile\nbuild/landing/Containerfile"
        run = Recorder(
            {"git ls-tree": files, "docker buildx": DIGEST},
            {
                "docker buildx imagetools inspect ghcr.io/owner/windkraft-landing": ABSENT[
                    "docker buildx imagetools"
                ]
            },
        )
        with mock.patch.object(release, "IMAGE_SIGNER", "native"):
            run.fail[
                "cosign verify --certificate-oidc-issuer "
                + release.OIDC_ISSUER
                + " --certificate-github-workflow-repository "
                + REPO
                + " --certificate-github-workflow-ref refs/heads/main --certificate-identity native"
            ] = "wrong signer"
            dispatch = {**self.env, "GITHUB_EVENT_NAME": "workflow_dispatch"}
            output = release.image_outputs(run, dispatch, "images")
        self.assertIn(release.signer_identity(REPO), run.commands[3])
        self.assertEqual(
            json.loads(output.splitlines()[0].split("=", 1)[1]),
            [
                {
                    "name": "ghcr.io/owner/windkraft-landing",
                    "file": "build/landing/Containerfile",
                    "context": ".",
                    "args": f"VERSION=1.0.0\nREVISION={REVISION}\nACTIVITY_OWNER=Owner",
                }
            ],
        )
        self.assertIn('tags=["1.0.0"]', output)
        with self.assertRaises(subprocess.CalledProcessError):
            release.image_outputs(
                Recorder(fail={"git ls-tree": "lookup failed"}), self.env, "images"
            )

    def test_unsigned_or_unrelated_images_stop_without_signing(self) -> None:
        for error in ("no signatures found", "unexpected identity"):
            run = Recorder(
                {"git ls-tree": self.files, "docker buildx": DIGEST}, {"cosign verify": error}
            )
            with self.assertRaises(subprocess.CalledProcessError):
                release.image_outputs(run, self.env, "images")
            self.assertEqual(
                [cmd[1] for cmd in run.commands if cmd[0] == "cosign"], ["verify", "verify"]
            )

    def test_all_reused_and_promotion_rechecks_tags(self) -> None:
        run = Recorder({"git ls-tree": self.files, "docker buildx": DIGEST, "git tag": "v1.0.0"})
        self.assertTrue(release.image_outputs(run, self.env, "images").startswith("images=[]\n"))
        self.assertIn(release.IMAGE_SIGNER, run.commands[2])
        self.assertEqual(release.image_outputs(run, self.env, "promotions").count(DIGEST), 5)
        run.answers["git tag"] = "v1.0.0\nv1.0.1"
        self.assertEqual(release.image_outputs(run, self.env, "promotions"), "images=[]\n")
        self.assertEqual(
            release.image_outputs(run, {**self.env, "RELEASE_TAG": "v1.0.0-rc.1"}, "promotions"),
            "images=[]\n",
        )

    def test_publish_option_is_rejected_even_inside_release(self) -> None:
        with mock.patch.dict(
            os.environ, {"GITHUB_ACTIONS": "true", "GITHUB_WORKFLOW": "release"}, clear=True
        ):
            self.assertEqual(release.main(["release.py", "--publish", "image", "api"]), 1)


class ArchiveTest(unittest.TestCase):
    def test_installed_runner_commands(self) -> None:
        with tarfile.open(
            fileobj=io.BytesIO(release.archive_bytes(b"binary", b"license"))
        ) as archive:
            (binary,) = set(archive.getnames()) - {"LICENSE"}
        with zipfile.ZipFile(io.BytesIO(release.zip_bytes(b"binary", b"license"))) as windows:
            (executable,) = set(windows.namelist()) - {"LICENSE"}
        for language in ("", "de"):
            with self.subTest(language=language):
                page = ROOT / "docs" / language / "04.reference/5.runner-cli.md"
                text = page.read_text(encoding="utf-8")
                self.assertIn(f"`{executable}`", text)
                self.assertIn("`task build:runner`", text)
                self.assertIn("`bin/runner`", text)
                self.assertNotRegex(text, r"(?m)(?:^|`)runner[ `]")
                for example in ("[command]", "run --server", "check [", "sign-in claude"):
                    self.assertIn(f"\n{binary} {example}", text)

    def test_the_same_input_gives_the_same_bytes(self) -> None:
        first = release.archive_bytes(b"binary", b"license")
        self.assertEqual(first, release.archive_bytes(b"binary", b"license"))
        self.assertNotEqual(first, release.archive_bytes(b"other", b"license"))

    def test_no_time_and_no_owner_and_sorted_entries(self) -> None:
        data = release.archive_bytes(b"binary", b"license")
        self.assertEqual(data[4:8], b"\0\0\0\0")  # the time field of the gzip header
        with tarfile.open(fileobj=io.BytesIO(data)) as archive:
            members = archive.getmembers()
        self.assertEqual([m.name for m in members], ["LICENSE", "windkraft-runner"])
        for member in members:
            self.assertEqual((member.mtime, member.uid, member.gid, member.uname), (0, 0, 0, ""))
        self.assertEqual(members[1].mode, 0o755)

    def test_it_is_a_readable_gzip(self) -> None:
        self.assertTrue(gzip.decompress(release.archive_bytes(b"b", b"l")))

    def test_the_zip_is_the_same_for_the_same_input(self) -> None:
        first = release.zip_bytes(b"binary", b"license")
        self.assertEqual(first, release.zip_bytes(b"binary", b"license"))
        self.assertNotEqual(first, release.zip_bytes(b"other", b"license"))

    def test_the_zip_holds_the_exe_and_the_license_without_a_time(self) -> None:
        with zipfile.ZipFile(io.BytesIO(release.zip_bytes(b"binary", b"license"))) as archive:
            infos = archive.infolist()
            self.assertEqual([i.filename for i in infos], ["LICENSE", "windkraft-runner.exe"])
            self.assertTrue(all(i.date_time == (1980, 1, 1, 0, 0, 0) for i in infos))
            self.assertEqual(archive.read("windkraft-runner.exe"), b"binary")
            self.assertIsNone(archive.testzip())


class ArchiveOfTheCliTest(unittest.TestCase):
    def test_the_tar_holds_the_program_windkraft(self) -> None:
        data = release.archive_bytes(b"binary", b"license", release.CLI)
        with tarfile.open(fileobj=io.BytesIO(data)) as archive:
            self.assertEqual([m.name for m in archive.getmembers()], ["LICENSE", "windkraft"])

    def test_the_zip_holds_windkraft_exe(self) -> None:
        data = release.zip_bytes(b"binary", b"license", release.CLI)
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            self.assertEqual([i.filename for i in archive.infolist()], ["LICENSE", "windkraft.exe"])

    def test_the_names_of_the_two_programs_never_match_each_others_pattern(self) -> None:
        import fnmatch

        runner = [
            release.archive_name(release.RUNNER, "1.0.0", goos, goarch)
            for goos, goarch in release.RUNNER_PLATFORMS
        ] + [release.checksums_name("1.0.0", release.RUNNER)]
        cli = [
            release.archive_name(release.CLI, "1.0.0", goos, goarch)
            for goos, goarch in release.RUNNER_PLATFORMS
        ] + [release.checksums_name("1.0.0", release.CLI)]
        self.assertEqual(
            release.archive_name(release.CLI, "1.2.3", "darwin", "arm64"),
            "windkraft_1.2.3_darwin_arm64.tar.gz",
        )
        self.assertEqual(
            release.checksums_name("1.2.3", release.CLI), "windkraft_1.2.3_checksums.txt"
        )
        self.assertFalse(any(fnmatch.fnmatch(name, "windkraft_*") for name in runner))
        self.assertFalse(any(fnmatch.fnmatch(name, "windkraft-runner_*") for name in cli))
        self.assertTrue(all(fnmatch.fnmatch(name, "windkraft_*") for name in cli))
        self.assertTrue(all(fnmatch.fnmatch(name, "windkraft-runner_*") for name in runner))


class ReleaseCliTest(unittest.TestCase):
    def build(self, publish: bool) -> tuple[Recorder, list[Path], Path]:
        run = Recorder()
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        dist = Path(tmp.name)
        files = release.release_cli(run, "1.0.0", REVISION, publish, dist)
        return run, files, dist

    def test_builds_the_command_package_for_six_platforms(self) -> None:
        run, files, _ = self.build(False)
        self.assertEqual(len(run.commands), 6)
        self.assertTrue(all(c[-1] == "./cmd/windkraft" for c in run.commands))
        self.assertIn(
            f"-X main.version=1.0.0 -X main.revision={REVISION}", " ".join(run.commands[0])
        )
        self.assertTrue(run.commands[0][run.commands[0].index("-o") + 1].endswith("windkraft"))
        self.assertTrue(run.commands[4][run.commands[4].index("-o") + 1].endswith("windkraft.exe"))
        names = [f.name for f in files]
        self.assertEqual(
            names,
            [
                "windkraft_1.0.0_darwin_amd64.tar.gz",
                "windkraft_1.0.0_darwin_arm64.tar.gz",
                "windkraft_1.0.0_linux_amd64.tar.gz",
                "windkraft_1.0.0_linux_arm64.tar.gz",
                "windkraft_1.0.0_windows_amd64.zip",
                "windkraft_1.0.0_windows_arm64.zip",
                "windkraft_1.0.0_checksums.txt",
            ],
        )

    def test_the_checksums_name_only_the_archives_of_the_cli(self) -> None:
        _, files, _ = self.build(False)
        lines = files[-1].read_text().splitlines()
        self.assertEqual(len(lines), 6)
        self.assertTrue(all(line.split("  ")[1].startswith("windkraft_1.0.0_") for line in lines))
        for line, file in zip(lines, files, strict=False):
            digest = hashlib.sha256(file.read_bytes()).hexdigest()
            self.assertEqual(line, f"{digest}  {file.name}")

    def test_the_archives_hold_the_cli_and_are_reproducible(self) -> None:
        _, first, _ = self.build(False)
        _, second, _ = self.build(False)
        self.assertEqual(first[-1].read_text(), second[-1].read_text())
        with tarfile.open(first[2]) as archive:
            self.assertEqual([m.name for m in archive.getmembers()], ["LICENSE", "windkraft"])

    def test_publish_signs_every_file_and_uploads_nothing(self) -> None:
        run, _, _ = self.build(True)
        signed = [c[-1] for c in run.commands if c[:2] == ["cosign", "sign-blob"]]
        self.assertEqual(len(signed), 7)
        self.assertTrue(all("windkraft_1.0.0_" in name for name in signed))
        self.assertFalse(any(c[0] == "gh" for c in run.commands))

    def test_the_runner_and_the_cli_do_not_share_a_file(self) -> None:
        run = Recorder()
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        dist = Path(tmp.name)
        release.release_runner(run, "1.0.0", REVISION, False, dist)
        release.release_cli(run, "1.0.0", REVISION, False, dist)
        names = sorted(p.name for p in dist.iterdir())
        self.assertEqual(len(names), 14)
        self.assertEqual(len([n for n in names if n.startswith("windkraft-runner_")]), 7)
        self.assertEqual(len([n for n in names if n.startswith("windkraft_")]), 7)


class UploadCliTest(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dist = Path(tmp.name)
        self.names = [
            *(
                release.archive_name(release.CLI, "1.0.0", o, a)
                for o, a in release.RUNNER_PLATFORMS
            ),
            release.checksums_name("1.0.0", release.CLI),
        ]
        for name in self.names:
            (self.dist / name).write_text("x")
            (self.dist / (name + ".sigstore.json")).write_text("x")

    def test_uploads_the_files_of_the_cli_only(self) -> None:
        run = Recorder()
        uploaded = release.upload_cli(run, "v1.0.0", self.dist)
        self.assertEqual(len(uploaded), 14)
        self.assertTrue(all(name.startswith("windkraft_1.0.0_") for name in uploaded))

    def test_a_present_runner_asset_does_not_count_as_a_cli_asset(self) -> None:
        run = Recorder({"gh release view": "windkraft-runner_1.0.0_checksums.txt\n"})
        self.assertEqual(len(release.upload_cli(run, "v1.0.0", self.dist)), 14)

    def test_the_cli_does_not_need_the_runner_archives(self) -> None:
        # Only the files of the cli are in the directory.
        self.assertEqual(len(release.upload_cli(Recorder(), "v1.0.0", self.dist)), 14)

    def test_a_missing_build_result_is_an_error(self) -> None:
        (self.dist / self.names[0]).unlink()
        with self.assertRaises(ValueError):
            release.upload_cli(Recorder(), "v1.0.0", self.dist)


class ReleaseRunnerTest(unittest.TestCase):
    def build(self, publish: bool) -> tuple[Recorder, list[Path], Path]:
        run = Recorder()
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        dist = Path(tmp.name)
        files = release.release_runner(run, "1.0.0", REVISION, publish, dist)
        return run, files, dist

    def test_builds_the_six_platforms_with_version_and_revision(self) -> None:
        run, files, _ = self.build(False)
        builds = [(e["GOOS"], e["GOARCH"]) for e in run.envs if e]
        self.assertEqual(
            builds,
            [
                ("linux", "amd64"),
                ("linux", "arm64"),
                ("darwin", "amd64"),
                ("darwin", "arm64"),
                ("windows", "amd64"),
                ("windows", "arm64"),
            ],
        )
        self.assertTrue(all(e and e["CGO_ENABLED"] == "0" for e in run.envs))
        self.assertIn(
            f"-X main.version=1.0.0 -X main.revision={REVISION}", " ".join(run.commands[0])
        )
        names = [f.name for f in files]
        self.assertIn("windkraft-runner_1.0.0_linux_amd64.tar.gz", names)
        self.assertIn("windkraft-runner_1.0.0_darwin_amd64.tar.gz", names)
        self.assertIn("windkraft-runner_1.0.0_darwin_arm64.tar.gz", names)
        self.assertIn("windkraft-runner_1.0.0_windows_amd64.zip", names)
        self.assertIn("windkraft-runner_1.0.0_windows_arm64.zip", names)
        self.assertIn("windkraft-runner_1.0.0_checksums.txt", names)
        self.assertTrue(run.commands[4][run.commands[4].index("-o") + 1].endswith(".exe"))

    def test_two_builds_of_the_same_commit_have_the_same_checksums(self) -> None:
        _, first, _ = self.build(False)
        _, second, _ = self.build(False)
        self.assertEqual(first[-1].read_text(), second[-1].read_text())

    def test_the_checksum_file_lists_every_archive(self) -> None:
        _, files, _ = self.build(False)
        lines = files[-1].read_text().splitlines()
        self.assertEqual(len(lines), 6)
        self.assertTrue(all(len(line.split("  ")[0]) == 64 for line in lines))

    def test_without_publish_nothing_is_signed(self) -> None:
        run, _, _ = self.build(False)
        self.assertFalse(any(c[0] == "cosign" for c in run.commands))

    def test_publish_signs_every_file_and_uploads_nothing(self) -> None:
        run, _, _ = self.build(True)
        self.assertEqual(len([c for c in run.commands if c[:2] == ["cosign", "sign-blob"]]), 7)
        self.assertFalse(any(c[0] == "gh" for c in run.commands))


class UploadRunnerTest(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dist = Path(tmp.name)
        self.names = [
            *(release.runner_archive_name("1.0.0", o, a) for o, a in release.RUNNER_PLATFORMS),
            release.checksums_name("1.0.0"),
        ]
        for name in self.names:
            (self.dist / name).write_text("x")
            (self.dist / (name + ".sigstore.json")).write_text("x")

    def test_uploads_everything_to_a_release_without_assets(self) -> None:
        run = Recorder()
        uploaded = release.upload_runner(run, "v1.0.0", self.dist)
        self.assertEqual(len(uploaded), 14)
        self.assertEqual(run.commands[-1][:4], ["gh", "release", "upload", "v1.0.0"])

    def test_uploads_only_what_is_missing(self) -> None:
        present = "\n".join(self.names) + f"\n{self.names[0]}.sigstore.json\n"
        run = Recorder({"gh release view": present})
        uploaded = release.upload_runner(run, "v1.0.0", self.dist)
        self.assertEqual(len(uploaded), 6)
        self.assertNotIn(self.names[0], uploaded)
        self.assertTrue(all(name.endswith(".sigstore.json") for name in uploaded))

    def test_uploads_nothing_when_everything_is_there(self) -> None:
        listing = "\n".join(self.names + [n + ".sigstore.json" for n in self.names])
        run = Recorder({"gh release view": listing})
        self.assertEqual(release.upload_runner(run, "v1.0.0", self.dist), [])
        self.assertFalse(any(c[:3] == ["gh", "release", "upload"] for c in run.commands))

    def test_a_missing_build_result_is_an_error(self) -> None:
        (self.dist / self.names[0]).unlink()
        with self.assertRaises(ValueError):
            release.upload_runner(Recorder(), "v1.0.0", self.dist)


class NotesRecorder(Recorder):
    """Keeps the file of `--notes-file`, which is gone after the publish."""

    notes: str | None = None

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None
    ) -> str:
        if "--notes-file" in command:
            path = command[list(command).index("--notes-file") + 1]
            self.notes = Path(path).read_text(encoding="utf-8")
        return super().__call__(command, env, stdin)


class PublishTest(unittest.TestCase):
    SECTION = "<!-- after-the-upgrade -->\n\n## After the upgrade\n\n### A\n"
    CHANGELOG = "## 1.0.0\n\n* a change\n"
    PUBLISH = ["gh", "release", "edit", "v1.0.0", "--draft=false", "--latest=true"]

    def publish(self, body: str, section: str) -> NotesRecorder:
        run = NotesRecorder({"gh release view": json.dumps({"body": body})})
        with mock.patch.object(release.upgrade_notes, "render", return_value=section):
            release.publish_release(run, "v1.0.0")
        return run

    def test_the_section_stands_above_the_changelog_in_one_edit(self) -> None:
        run = self.publish(self.CHANGELOG, self.SECTION)
        self.assertEqual(run.notes, f"{self.SECTION}\n{self.CHANGELOG}")
        self.assertEqual(len(run.commands), 3)
        self.assertEqual(run.commands[2][:6], self.PUBLISH)
        self.assertEqual(run.commands[2][6], "--notes-file")

    def test_a_second_publish_changes_no_notes(self) -> None:
        first = self.publish(self.CHANGELOG, self.SECTION)
        second = self.publish(first.notes or "", self.SECTION)
        self.assertEqual(second.commands[2], self.PUBLISH)

    def test_a_release_without_notes_keeps_its_body(self) -> None:
        run = self.publish(self.CHANGELOG, "")
        self.assertEqual(run.commands[2], self.PUBLISH)

    def edit_of(self, tag: str, public: str) -> list[str]:
        run = Recorder({"gh release view": json.dumps({"body": ""}), "gh release list": public})
        with mock.patch.object(release.upgrade_notes, "render", return_value=""):
            release.publish_release(run, tag)
        return run.commands[-1]

    def test_an_older_release_is_not_marked_latest(self) -> None:
        self.assertIn("--latest=false", self.edit_of("v0.9.0", "v0.10.0\nv0.8.0\n"))

    def test_the_highest_release_is_marked_latest(self) -> None:
        for public in ("v0.10.0\nv0.9.0\n", "v0.9.0\n", "v0.11.0-rc.1\n", ""):
            with self.subTest(public=public):
                self.assertIn("--latest=true", self.edit_of("v0.10.0", public))

    def test_a_pre_release_has_no_latest_flag(self) -> None:
        edit = self.edit_of("v1.0.0-rc.1", "v0.10.0\n")
        self.assertFalse(any(part.startswith("--latest") for part in edit))

    def test_a_failed_release_list_leaves_the_draft(self) -> None:
        run = Recorder(
            {"gh release view": json.dumps({"body": ""})}, {"gh release list": "HTTP 500"}
        )
        with (
            mock.patch.object(release.upgrade_notes, "render", return_value=""),
            self.assertRaises(subprocess.CalledProcessError),
        ):
            release.publish_release(run, "v1.0.0")
        self.assertFalse(any(c[:3] == ["gh", "release", "edit"] for c in run.commands))

    def test_a_failure_leaves_the_draft(self) -> None:
        run = Recorder({"gh release view": json.dumps({"body": ""})})
        failure = subprocess.CalledProcessError(128, ["git"])
        with (
            mock.patch.object(release.upgrade_notes, "render", side_effect=failure),
            self.assertRaises(subprocess.CalledProcessError),
        ):
            release.publish_release(run, "v1.0.0")
        unreadable = Recorder(fail={"gh release view": "HTTP 500"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.publish_release(unreadable, "v1.0.0")
        for recorder in (run, unreadable):
            self.assertFalse(any(c[:3] == ["gh", "release", "edit"] for c in recorder.commands))


class HighestStepTest(unittest.TestCase):
    def step(self, tag: str) -> str:
        run = Recorder({"gh release list": "v0.10.0\nv0.9.0\n"})
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "output"
            env = {
                "GITHUB_ACTIONS": "true",
                "GITHUB_WORKFLOW": "release",
                "GITHUB_OUTPUT": str(output),
                "RELEASE_TAG": tag,
            }
            with (
                mock.patch.dict(os.environ, env),
                mock.patch.object(release, "subprocess_runner", run),
            ):
                self.assertEqual(release.main(["release.py", "highest"]), 0)
            return output.read_text(encoding="utf-8")

    def test_it_says_whether_the_tag_is_the_highest_public_release(self) -> None:
        self.assertEqual(self.step("v0.9.0"), "highest=false\n")
        self.assertEqual(self.step("v0.10.0"), "highest=true\n")


def job_steps(job: str) -> list[str]:
    """The steps of a job of release.yaml, read as text."""
    text = (ROOT / ".github" / "workflows" / "release.yaml").read_text(encoding="utf-8")
    block = re.split(rf"^  {job}:\n", text, flags=re.M)[1]
    block = re.split(r"^  (?=\S)", block, flags=re.M)[0]
    return re.split(r"^      - ", block.split("\n    steps:\n")[1], flags=re.M)[1:]


SCRIPTS_STEP = "name: Take the release scripts from the commit of the run"


class ReleaseWorkflowTest(unittest.TestCase):
    def test_the_scripts_of_the_run_come_right_after_the_checkout(self) -> None:
        steps = job_steps("publish")
        self.assertIn("actions/checkout@", steps[0])
        self.assertIn(SCRIPTS_STEP, steps[1])
        self.assertTrue(any("task release:" in step for step in steps[2:]))

    def test_the_images_job_has_every_tag(self) -> None:
        checkout = job_steps("image-plan")[0]
        self.assertIn("fetch-depth: 0", checkout)
        self.assertIn("fetch-tags: true", checkout)

    def test_native_workflow_contracts(self) -> None:
        root = ROOT / ".github/workflows"
        text = (root / "release.yaml").read_text()
        check = (root / "check.yaml").read_text()

        def job(name: str, workflow: str = text) -> str:
            return re.split(r"^  [^ ]", workflow.split(f"\n  {name}:\n", 1)[1], flags=re.M)[0]

        build = job("images")
        promote = job("promote")
        pr = job("native-images", check)
        for block, suffix, extra in (
            (build, "", ["packages: write", "id-token: write"]),
            (pr, "-build", []),
            (promote, "-promote", ["packages: write"]),
        ):
            self.assertIn(
                f"ostendorf-cloud/workflows/.github/workflows/common-image{suffix}.yaml@"
                "276a8791650b0023834d02d721ac3f2cc8f06e9b # v0.3.0",
                block,
            )
            self.assertEqual(
                [
                    line.strip()
                    for line in block.split("permissions:\n")[1].split("    uses:")[0].splitlines()
                ],
                ["contents: read", *extra],
            )
            self.assertNotIn("secrets", block)
        self.assertIn("ref: ${{ github.sha }}", pr)
        self.assertIn("needs.pr-images.result == 'success'", pr)
        self.assertIn("ref: ${{ needs.image-plan.outputs.revision }}", build)
        self.assertIn("publish: true", build)
        self.assertIn("latest: false", build)
        self.assertIn("needs.image-plan.outputs.images != '[]'", build)
        self.assertNotIn("setup-qemu", text)
        self.assertNotIn("run_attempt", build)
        self.assertIn(
            "needs.main-build.outputs.revision || needs.preflight.outputs.revision",
            job("image-plan"),
        )
        self.assertIn("needs.image-plan.outputs.tags", build)
        self.assertIn(release.IMAGE_SIGNER.removeprefix("https://github.com/"), build)
        self.assertNotIn("ref:", job_steps("image-plan")[0])
        for name in ("chart", "publish"):
            self.assertIn(
                "needs.image-plan.result == 'success' &&\n"
                "      (needs.images.result == 'success' ||\n"
                "      (needs.images.result == 'skipped' && "
                "needs.image-plan.outputs.images == '[]'))",
                job(name),
            )
        self.assertIn("needs.publish.result == 'success'", job("promotion-plan"))
        self.assertIn("fetch-depth: 0", job("promotion-plan"))
        self.assertIn("digest: ${{ matrix.digest }}", promote)

    def test_the_formulas_are_written_only_for_the_highest_release(self) -> None:
        steps = job_steps("homebrew")
        asks = [i for i, step in enumerate(steps) if "task release:highest" in step]
        self.assertEqual(len(asks), 1)
        first = asks[0]
        self.assertIn("id: highest", steps[first])
        # The checkout of this repository takes the commit of the run, not the tag.
        self.assertIn("actions/checkout@", steps[0])
        self.assertNotIn("ref:", steps[0])
        for step in steps[:first]:
            self.assertNotIn("app-token", step)
        after = steps[first + 1 :]
        self.assertEqual(len(after), 4)
        for step in after:
            self.assertIn("if: steps.highest.outputs.highest == 'true'", step)

    def test_the_step_takes_the_scripts_and_leaves_head_on_the_tag(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            self.check_scripts_step("publish", Path(tmp))

    def check_scripts_step(self, job: str, root: Path) -> None:
        step = next((s for s in job_steps(job) if SCRIPTS_STEP in s), "")
        line = re.search(r"^        run: (.+)$", step, re.M)
        self.assertIsNotNone(line, "the job has no step for the release scripts")
        env = {
            **os.environ,
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_AUTHOR_NAME": "t",
            "GIT_AUTHOR_EMAIL": "t@example.com",
            "GIT_COMMITTER_NAME": "t",
            "GIT_COMMITTER_EMAIL": "t@example.com",
        }

        def sh(*command: str, **extra: str) -> str:
            return subprocess.run(
                command,
                cwd=root,
                env={**env, **extra},
                check=True,
                capture_output=True,
                text=True,
            ).stdout

        def commit(files: dict[str, str]) -> str:
            for name, text in files.items():
                path = root / name
                path.parent.mkdir(exist_ok=True)
                path.write_text(text, encoding="utf-8")
            sh("git", "add", "--all")
            sh("git", "commit", "-m", "c")
            return sh("git", "rev-parse", "HEAD").strip()

        sh("git", "init", "-b", "main")
        old = commit({"Taskfile.yaml": "old", "scripts/release.py": "old"})
        sh("git", "tag", "v0.1.0")
        new = {
            "Taskfile.yaml": "new",
            "scripts/release.py": "new",
            "scripts/upgrade_notes.py": "new",
        }
        run_commit = commit(new)
        sh("git", "checkout", "v0.1.0")
        sh("bash", "-e", "-c", line.group(1), GITHUB_SHA=run_commit)
        for name, text in new.items():
            self.assertEqual((root / name).read_text(encoding="utf-8"), text)
        self.assertEqual(sh("git", "rev-parse", "HEAD").strip(), old)


class ChartVersionTest(unittest.TestCase):
    CHART = 'apiVersion: v2\nname: windkraft\nversion: 1.0.0\nappVersion: "1.0.0"\n'

    def test_reads_both_versions(self) -> None:
        self.assertEqual(release.chart_versions(self.CHART), ("1.0.0", "1.0.0"))

    def test_the_tag_must_equal_both(self) -> None:
        release.check_chart_versions(self.CHART, "1.0.0")
        with self.assertRaises(ValueError):
            release.check_chart_versions(self.CHART, "1.0.1")
        with self.assertRaises(ValueError):
            release.check_chart_versions(self.CHART.replace('"1.0.0"', '"0.9.0"'), "1.0.0")

    def test_a_chart_without_versions_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.chart_versions("name: x\n")


class RunnerChartTest(unittest.TestCase):
    def test_the_runner_chart_has_a_package_and_a_path_of_its_own(self) -> None:
        run = Recorder({"helm push": f"Digest: {DIGEST}\n"}, ABSENT)
        with tempfile.TemporaryDirectory() as tmp:
            chart = Path(tmp) / "Chart.yaml"
            chart.write_text("version: 1.0.0\nappVersion: 1.0.0\n")
            release.release_chart(
                run,
                "1.0.0",
                "Owner",
                REPO,
                True,
                Path(tmp) / "dist",
                chart,
                name="windkraft-runner",
            )
        lines = run.lines()
        push = next(line for line in lines if line.startswith("helm push"))
        self.assertIn("windkraft-runner-1.0.0.tgz", push)
        self.assertEqual(
            lines[-1], f"cosign sign --yes ghcr.io/owner/charts/windkraft-runner@{DIGEST}"
        )

    def test_every_chart_and_its_image_are_in_the_repository_and_cleaned_up(self) -> None:
        for name in release.CHARTS:
            self.assertTrue((release.ROOT / "charts" / name / "Chart.yaml").is_file())
            self.assertIn(f"charts/{name}", release.MAIN_BUILD_PACKAGES)
        self.assertIn("windkraft-runner", release.MAIN_BUILD_PACKAGES)
        self.assertTrue((release.ROOT / "build" / "runner" / "Containerfile").is_file())


class VerifyTagTest(unittest.TestCase):
    CHART = 'version: 1.0.0\nappVersion: "1.0.0"\n'

    def test_the_runner_chart_must_match_the_tag_when_the_tag_has_it(self) -> None:
        answers = {
            "git ls-tree": "charts/windkraft\ncharts/windkraft-runner\n",
            "git show refs/tags/v1.0.0:charts/windkraft-runner": "version: 0.9\nappVersion: 0.9\n",
            "git show": self.CHART,
        }
        with self.assertRaises(ValueError):
            release.verify_tag(Recorder(answers), "v1.0.0")
        run = Recorder({"git ls-tree": "charts/windkraft\n", "git show": self.CHART})
        release.verify_tag(run, "v1.0.0")
        self.assertFalse(any("windkraft-runner" in line for line in run.lines()))

    def test_a_good_tag_passes_without_looking_for_the_release(self) -> None:
        run = Recorder({"git show": self.CHART})
        release.verify_tag(run, "v1.0.0")
        self.assertEqual(run.commands[0][:3], ["git", "merge-base", "--is-ancestor"])
        self.assertFalse(any(c[0] == "gh" for c in run.commands))

    def test_a_tag_that_is_not_on_main_is_refused_before_anything_else(self) -> None:
        run = Recorder(fail={"git merge-base": ""})
        with self.assertRaises(ValueError):
            release.verify_tag(run, "v1.0.0", True)
        self.assertEqual(run.lines(), ["git merge-base --is-ancestor refs/tags/v1.0.0 origin/main"])

    def test_preflight_pins_the_validated_tag_commit(self) -> None:
        run = Recorder({"git show": self.CHART, "git rev-parse": REVISION})
        env = {"RELEASE_TAG": "v1.0.0", "GITHUB_ACTIONS": "true", "GITHUB_WORKFLOW": "release"}
        with (
            mock.patch.dict(os.environ, env, clear=True),
            mock.patch.object(release, "subprocess_runner", run),
            mock.patch.object(release, "write_outputs") as outputs,
        ):
            self.assertEqual(release.main(["release.py", "verify"]), 0)
            outputs.assert_called_once_with(os.environ, f"revision={REVISION}\n")
        self.assertEqual(run.commands[-1], ["git", "rev-parse", "refs/tags/v1.0.0^{commit}"])

    def test_a_manual_run_needs_a_public_release_for_the_tag(self) -> None:
        run = Recorder(
            {
                "gh release view": json.dumps({"tagName": "v1.0.0", "isDraft": False}),
                "git show": self.CHART,
            }
        )
        release.verify_tag(run, "v1.0.0", True)
        run = Recorder(
            {
                "gh release view": json.dumps({"tagName": "v1.0.0", "isDraft": True}),
                "git show": self.CHART,
            }
        )
        with self.assertRaises(ValueError):
            release.verify_tag(run, "v1.0.0", True)

    def test_a_chart_that_does_not_match_the_tag_is_refused(self) -> None:
        run = Recorder({"git show": "version: 0.0.0\nappVersion: 0.0.0\n"})
        with self.assertRaises(ValueError):
            release.verify_tag(run, "v1.0.0")


class FailingPushes(Recorder):
    """A registry that refuses the first `count` pushes of a chart, as ghcr does for the first
    push of a new package. After a refused push the chart is still not there."""

    def __init__(self, count: int, answers: dict[str, str], fail: dict[str, str]) -> None:
        super().__init__(answers, fail)
        self.refusals = count

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None
    ) -> str:
        if list(command)[:2] == ["helm", "push"] and self.refusals > 0:
            self.refusals -= 1
            self.commands.append(list(command))
            self.envs.append(env)
            raise subprocess.CalledProcessError(1, list(command), output="Error: not found")
        return super().__call__(command, env, stdin)


class ReleaseChartTest(unittest.TestCase):
    def run_chart(
        self,
        run: Recorder,
        publish: bool,
        chart_version: str = "1.0.0",
        version: str = "1.0.0",
    ) -> None:
        self.sleeps: list[float] = []
        with tempfile.TemporaryDirectory() as tmp:
            chart = Path(tmp) / "Chart.yaml"
            chart.write_text(f"version: {chart_version}\nappVersion: {chart_version}\n")
            release.release_chart(
                run,
                version,
                "Owner",
                REPO,
                publish,
                Path(tmp) / "dist",
                chart,
                self.sleeps.append,
            )

    def test_packages_without_overriding_the_versions(self) -> None:
        run = Recorder()
        self.run_chart(run, False)
        self.assertEqual(len(run.commands), 1)
        self.assertNotIn("--version", run.commands[0])

    def test_a_main_build_packages_a_copy_and_leaves_the_chart_alone(self) -> None:
        run = Recorder()
        packaged: list[str] = []

        def spy(command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None) -> str:
            if list(command)[:2] == ["helm", "package"]:
                packaged.append((Path(command[2]) / "Chart.yaml").read_text())
                self.package_dir = command[2]
            return run(command, env, stdin)

        with tempfile.TemporaryDirectory() as tmp:
            source = Path(tmp) / "windkraft"
            source.mkdir()
            original = 'name: windkraft\nversion: 0.7.1\nappVersion: "0.7.1"\nkubeVersion: x\n'
            (source / "Chart.yaml").write_text(original)
            (source / "values.yaml").write_text("a: 1\n")
            release.release_chart(
                spy, MAIN_VERSION, "Owner", REPO, False, Path(tmp) / "dist", source / "Chart.yaml"
            )
            self.assertEqual((source / "Chart.yaml").read_text(), original)
        self.assertEqual(
            packaged,
            [
                "name: windkraft\nversion: 0.7.2-main.42.g45f9680\n"
                'appVersion: "0.7.2-main.42.g45f9680"\nkubeVersion: x\n'
            ],
        )
        self.assertNotEqual(self.package_dir, str(source))

    def test_a_main_build_is_pushed_and_signed_like_a_release(self) -> None:
        run = Recorder({"helm push": f"Digest: {DIGEST}\n"}, ABSENT)
        self.run_chart(run, True, "0.7.1", MAIN_VERSION)
        lines = run.lines()
        pull = next(line for line in lines if line.startswith("helm pull"))
        self.assertIn(f"--version {MAIN_VERSION}", pull)
        self.assertEqual(lines[-1], f"cosign sign --yes ghcr.io/owner/charts/windkraft@{DIGEST}")

    def test_a_chart_that_does_not_match_the_tag_is_never_packaged(self) -> None:
        run = Recorder()
        with self.assertRaises(ValueError):
            self.run_chart(run, False, "0.0.0")
        self.assertEqual(run.commands, [])

    def test_publish_pushes_to_the_lower_case_path_and_signs_the_digest(self) -> None:
        run = Recorder({"helm push": f"Digest: {DIGEST}\n"}, ABSENT)
        self.run_chart(run, True)
        lines = run.lines()
        push = next(line for line in lines if line.startswith("helm push"))
        self.assertTrue(push.endswith("oci://ghcr.io/owner/charts"))
        self.assertEqual(lines[-1], f"cosign sign --yes ghcr.io/owner/charts/windkraft@{DIGEST}")

    def test_the_login_of_the_docker_action_is_used_and_no_token_is_handled(self) -> None:
        run = Recorder({"helm push": f"Digest: {DIGEST}\n"}, ABSENT)
        self.run_chart(run, True)
        self.assertFalse(any(c[:3] == ["helm", "registry", "login"] for c in run.commands))
        helm_envs = [
            e
            for c, e in zip(run.commands, run.envs, strict=True)
            if c[0] == "helm" and c[1] in ("pull", "push")
        ]
        self.assertTrue(helm_envs)
        self.assertTrue(
            all(e and e["HELM_REGISTRY_CONFIG"].endswith(".docker/config.json") for e in helm_envs)
        )

    def test_a_chart_that_exists_is_only_signed_when_unsigned(self) -> None:
        run = Recorder(
            {"helm pull": f"Pulled: x\nDigest: {DIGEST}\n"},
            {"cosign verify": "no signatures found"},
        )
        self.run_chart(run, True)
        self.assertFalse(any(c[:2] == ["helm", "push"] for c in run.commands))
        self.assertEqual(
            run.lines()[-1], f"cosign sign --yes ghcr.io/owner/charts/windkraft@{DIGEST}"
        )

    def test_a_chart_that_is_signed_needs_nothing(self) -> None:
        run = Recorder({"helm pull": f"Digest: {DIGEST}\n"})
        self.run_chart(run, True)
        self.assertFalse(any(c[:2] == ["cosign", "sign"] for c in run.commands))

    def test_another_error_of_the_registry_stops_the_run(self) -> None:
        run = Recorder(fail={"helm pull": "Error: unauthorized"})
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_chart(run, True)
        self.assertFalse(any(c[:2] == ["helm", "push"] for c in run.commands))

    def test_a_refused_first_push_is_tried_again_after_a_wait(self) -> None:
        run = FailingPushes(1, {"helm push": f"Digest: {DIGEST}\n"}, ABSENT)
        self.run_chart(run, True)
        self.assertEqual(len([c for c in run.commands if c[:2] == ["helm", "push"]]), 2)
        self.assertEqual(self.sleeps, [release.CHART_PUSH_WAIT_SECONDS])
        self.assertEqual(
            run.lines()[-1], f"cosign sign --yes ghcr.io/owner/charts/windkraft@{DIGEST}"
        )

    def test_a_push_that_is_refused_every_time_fails_the_run(self) -> None:
        run = FailingPushes(99, {}, ABSENT)
        with self.assertRaises(subprocess.CalledProcessError):
            self.run_chart(run, True)
        pushes = [c for c in run.commands if c[:2] == ["helm", "push"]]
        self.assertEqual(len(pushes), release.CHART_PUSH_ATTEMPTS)
        self.assertFalse(any(c[:2] == ["cosign", "sign"] for c in run.commands))


def digest_of(number: int) -> str:
    return "sha256:" + f"{number:064x}"


def api_line(
    number: int, digest: str, tags: list[str], created: str = "2026-12-01T00:00:00Z"
) -> str:
    return json.dumps([number, digest, tags, created])


class CleanupRunner(Recorder):
    """A registry with one package. `versions` are the lines of the API, `indexes` map the
    digest of an index to the digests it lists."""

    def __init__(self, versions: list[str], indexes: dict[str, list[str]]) -> None:
        super().__init__()
        self.versions = versions
        self.indexes = indexes

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None
    ) -> str:
        super().__call__(command, env, stdin)
        command = list(command)
        if command[:2] == ["gh", "api"] and "--paginate" in command:
            return "\n".join(self.versions) + "\n"
        if command[:4] == ["docker", "buildx", "imagetools", "inspect"]:
            digest = command[-1].split("@")[1]
            children = self.indexes.get(digest, [])
            return json.dumps({"manifests": [{"digest": child} for child in children]})
        return ""

    def deleted(self) -> list[str]:
        return [c[-1] for c in self.commands if "DELETE" in c]


def main_tag(number: int) -> str:
    return f"0.7.2-main.{number}.g{number:07x}"


def main_build(number: int, children: int = 2) -> tuple[list[str], dict[str, list[str]]]:
    """The lines of one main build: the index, its signature and its children. The ids are
    number * 100 + n, and the creation time rises with the number."""
    digest = digest_of(number * 100)
    created = f"2026-12-01T00:{number:02d}:00Z"
    kids = [digest_of(number * 100 + 10 + n) for n in range(children)]
    signature = digest_of(number * 100 + 1)
    bundle = digest_of(number * 100 + 20)
    lines = [
        api_line(number * 100, digest, [main_tag(number)], created),
        # The signature of cosign 3 on ghcr: the fallback tag without a suffix, an index that
        # lists one bundle manifest.
        api_line(number * 100 + 1, signature, [f"sha256-{digest[7:]}"], created),
        api_line(number * 100 + 20, bundle, [], created),
    ]
    lines += [api_line(number * 100 + 10 + n, kid, [], created) for n, kid in enumerate(kids)]
    return lines, {digest: kids, signature: [bundle]}


class CleanupMainTest(unittest.TestCase):
    def registry(self, numbers: list[int], extra: list[str] | None = None) -> CleanupRunner:
        lines: list[str] = list(extra or [])
        indexes: dict[str, list[str]] = {}
        for number in numbers:
            built, listed = main_build(number)
            lines += built
            indexes.update(listed)
        return CleanupRunner(lines, indexes)

    def clean(self, run: Recorder, publish: bool) -> list[str]:
        printed: list[str] = []
        release.cleanup_main(run, "Owner", publish, ("windkraft-api",), 5, printed.append)
        return printed

    def test_it_keeps_the_newest_five_and_deletes_the_older_with_signature_and_children(
        self,
    ) -> None:
        run = self.registry(list(range(1, 9)))
        self.clean(run, True)
        base = "orgs/owner/packages/container/windkraft-api/versions/"
        expected = sorted(f"{base}{n * 100 + k}" for n in (1, 2, 3) for k in (0, 1, 10, 11, 20))
        self.assertEqual(sorted(run.deleted()), expected)

    def test_fewer_than_six_builds_delete_nothing(self) -> None:
        run = self.registry([1, 2, 3, 4, 5])
        self.clean(run, True)
        self.assertEqual(run.deleted(), [])

    def test_a_release_a_pre_release_and_latest_are_never_deleted(self) -> None:
        extra = [
            api_line(9001, digest_of(9001), ["0.7.1", "latest"], "2020-01-01T00:00:00Z"),
            api_line(9002, digest_of(9002), ["0.8.0-rc.1"], "2020-01-02T00:00:00Z"),
            api_line(9003, digest_of(9003), ["0.7.0"], "2020-01-03T00:00:00Z"),
            api_line(9004, digest_of(9004), [main_tag(50), "latest"], "2020-01-04T00:00:00Z"),
            api_line(9005, digest_of(9005), [main_tag(51), "0.7.2"], "2020-01-05T00:00:00Z"),
        ]
        run = self.registry(list(range(1, 9)), extra)
        self.clean(run, True)
        ids = {int(d.rsplit("/", 1)[1]) for d in run.deleted()}
        self.assertFalse(ids & {9001, 9002, 9003, 9004, 9005})
        self.assertTrue(ids)

    def test_an_untagged_version_is_not_a_main_build(self) -> None:
        extra = [api_line(9001, digest_of(9001), [], "2020-01-01T00:00:00Z")]
        run = self.registry(list(range(1, 7)), extra)
        self.clean(run, True)
        ids = {int(d.rsplit("/", 1)[1]) for d in run.deleted()}
        self.assertNotIn(9001, ids)

    def test_preview_keeps_shared_platform_attestation_and_signature_manifests(self) -> None:
        run = self.registry(list(range(1, 7)))
        run.indexes[digest_of(600)].extend([digest_of(110), digest_of(111)])
        run.indexes[digest_of(601)].append(digest_of(120))
        preview = self.clean(run, False)
        self.assertEqual(len(preview), 2)
        self.assertTrue(all("would delete" in line for line in preview))
        self.assertEqual(run.deleted(), [])

    def test_a_child_that_a_version_that_stays_lists_too_is_kept(self) -> None:
        run = self.registry(list(range(1, 8)))
        shared = digest_of(1 * 100 + 10)
        # The newest build lists a child of the oldest one, and so does a release.
        run.indexes[digest_of(7 * 100)].append(shared)
        release_digest = digest_of(9001)
        run.versions.append(api_line(9001, release_digest, ["0.7.1"], "2020-01-01T00:00:00Z"))
        shared2 = digest_of(2 * 100 + 10)
        run.indexes[release_digest] = [shared2]
        self.clean(run, True)
        ids = {int(d.rsplit("/", 1)[1]) for d in run.deleted()}
        self.assertNotIn(110, ids)
        self.assertNotIn(210, ids)
        self.assertIn(111, ids)
        self.assertIn(211, ids)
        self.assertIn(100, ids)
        self.assertIn(200, ids)

    def test_the_signature_index_and_its_bundle_go_with_the_build(self) -> None:
        run = self.registry(list(range(1, 7)))
        self.clean(run, True)
        ids = {int(d.rsplit("/", 1)[1]) for d in run.deleted()}
        # Build 1 is the only old one: index 100, signature index 101, bundle manifest 120.
        self.assertIn(101, ids)
        self.assertIn(120, ids)
        self.assertFalse(ids & {201, 220, 601, 620})

    def test_a_signature_with_the_old_suffix_is_still_selected(self) -> None:
        run = self.registry(list(range(1, 7)))
        digest = digest_of(100)
        run.versions = [
            api_line(101, digest_of(101), [f"sha256-{digest[7:]}.sig"], "2026-12-01T00:01:00Z")
            if f"{digest_of(101)}" in line
            else line
            for line in run.versions
        ]
        self.assertTrue(any(".sig" in line for line in run.versions))
        self.clean(run, True)
        ids = {int(d.rsplit("/", 1)[1]) for d in run.deleted()}
        self.assertIn(101, ids)

    def test_a_signature_whose_build_is_gone_stays_with_its_bundle(self) -> None:
        orphan = digest_of(9100)
        extra = [
            api_line(9101, digest_of(9101), [f"sha256-{orphan[7:]}"], "2020-01-01T00:00:00Z"),
            api_line(9102, digest_of(9102), [], "2020-01-01T00:00:00Z"),
        ]
        run = self.registry(list(range(1, 8)), extra)
        run.indexes[digest_of(9101)] = [digest_of(9102)]
        self.clean(run, True)
        ids = {int(d.rsplit("/", 1)[1]) for d in run.deleted()}
        self.assertFalse(ids & {9101, 9102})

    def test_a_bundle_that_a_signature_that_stays_lists_is_kept(self) -> None:
        run = self.registry(list(range(1, 8)))
        # The signature of the newest build lists the bundle of the oldest one too.
        run.indexes[digest_of(701)].append(digest_of(120))
        self.clean(run, True)
        ids = {int(d.rsplit("/", 1)[1]) for d in run.deleted()}
        self.assertNotIn(120, ids)
        self.assertIn(101, ids)

    def test_the_signature_of_a_build_that_stays_is_never_deleted(self) -> None:
        run = self.registry(list(range(1, 8)))
        self.clean(run, True)
        ids = {int(d.rsplit("/", 1)[1]) for d in run.deleted()}
        for number in range(3, 8):
            self.assertFalse(ids & {number * 100, number * 100 + 1, number * 100 + 10})

    def test_a_dry_run_deletes_nothing_and_says_what_it_would_delete(self) -> None:
        run = self.registry(list(range(1, 8)))
        printed = self.clean(run, False)
        self.assertEqual(run.deleted(), [])
        self.assertFalse(any("DELETE" in line for line in run.lines()))
        self.assertEqual(len(printed), 10)
        self.assertTrue(all(line.startswith("would delete ") for line in printed))

    def test_nothing_to_delete_says_so(self) -> None:
        printed = self.clean(self.registry([1]), False)
        self.assertEqual(printed, ["no main build to delete"])

    def test_a_lookup_that_fails_deletes_nothing(self) -> None:
        run = self.registry(list(range(1, 8)))
        broken = digest_of(7 * 100)

        def fail(command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None) -> str:
            if broken in " ".join(command) and command[0] == "docker":
                raise subprocess.CalledProcessError(1, list(command), output="Error: unauthorized")
            return run(command, env, stdin)

        with self.assertRaises(subprocess.CalledProcessError):
            release.cleanup_main(fail, "Owner", True, ("windkraft-api",))
        self.assertEqual(run.deleted(), [])

    def test_the_package_of_the_chart_is_asked_with_an_encoded_path(self) -> None:
        run = self.registry([1])
        release.cleanup_main(run, "Owner", False, ("charts/windkraft",))
        listing = next(c for c in run.commands if "--paginate" in c)
        self.assertTrue(
            any(
                part.startswith("orgs/owner/packages/container/charts%2Fwindkraft/versions")
                for part in listing
            )
        )

    def test_the_versions_are_sorted_newest_first(self) -> None:
        run = self.registry([3, 1, 2])
        versions = release.list_versions(run, "Owner", "windkraft-api")
        self.assertEqual(
            [v.created for v in versions], sorted((v.created for v in versions), reverse=True)
        )

    def test_the_packages_are_the_three_images_and_the_two_charts(self) -> None:
        self.assertEqual(
            release.MAIN_BUILD_PACKAGES,
            (
                "windkraft-api",
                "windkraft-app",
                "windkraft-runner",
                "charts/windkraft",
                "charts/windkraft-runner",
            ),
        )
        self.assertEqual(release.MAIN_BUILDS_KEPT, 5)


class RevisionTest(unittest.TestCase):
    def test_the_revision_is_the_full_hash(self) -> None:
        self.assertEqual(
            release.git_revision(Recorder({"git rev-parse": REVISION + "\n"})), REVISION
        )
        with self.assertRaises(ValueError):
            release.git_revision(Recorder({"git rev-parse": "abc1234\n"}))


class MainTest(unittest.TestCase):
    def test_publishing_outside_the_workflow_fails_with_one(self) -> None:
        import os

        keep = {k: os.environ.pop(k, None) for k in ("GITHUB_ACTIONS", "GITHUB_WORKFLOW")}
        try:
            self.assertEqual(release.main(["release.py", "--publish", "chart"]), 1)
            self.assertEqual(release.main(["release.py", "runner-upload"]), 1)
            self.assertEqual(release.main(["release.py", "cli-upload"]), 1)
            self.assertEqual(release.main(["release.py", "--publish", "cli"]), 1)
            self.assertEqual(release.main(["release.py", "verify-release"]), 1)
            self.assertEqual(release.main(["release.py", "main-version"]), 1)
            self.assertEqual(release.main(["release.py", "highest"]), 1)
            self.assertEqual(release.main(["release.py", "--publish", "cleanup-main"]), 1)
        finally:
            for key, value in keep.items():
                if value is not None:
                    os.environ[key] = value

    def test_a_build_with_both_versions_fails_with_one(self) -> None:
        import os

        keep = {k: os.environ.get(k) for k in ("BUILD_VERSION", "RELEASE_TAG")}
        os.environ["BUILD_VERSION"] = MAIN_VERSION
        os.environ["RELEASE_TAG"] = "v1.2.3"
        try:
            self.assertEqual(release.main(["release.py", "runner"]), 1)
            self.assertEqual(release.main(["release.py", "chart"]), 1)
        finally:
            for key, value in keep.items():
                if value is None:
                    os.environ.pop(key, None)
                else:
                    os.environ[key] = value


if __name__ == "__main__":
    unittest.main()
