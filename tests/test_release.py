# SPDX-License-Identifier: Elastic-2.0
"""Tests of the release steps, with every command replaced."""

import gzip
import hashlib
import io
import json
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zipfile
from collections.abc import Mapping, Sequence
from datetime import UTC, datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import release  # noqa: E402

DIGEST = "sha256:" + "a" * 64
REVISION = "b" * 40
NOW = datetime(2026, 12, 17, 12, 0, 0, tzinfo=UTC)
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
        if "--metadata-file" in command:
            path = command[command.index("--metadata-file") + 1]
            Path(path).write_text(json.dumps({"containerimage.digest": DIGEST}))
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

    def test_latest_only_for_a_stable_release(self) -> None:
        ref = "ghcr.io/o/i"
        self.assertEqual(release.image_tags(ref, "1.0.0"), [f"{ref}:1.0.0", f"{ref}:latest"])
        self.assertEqual(release.image_tags(ref, "1.0.0-rc.1"), [f"{ref}:1.0.0-rc.1"])


class BuildCommandTest(unittest.TestCase):
    def test_publishing_builds_both_platforms_with_sbom_labels_and_tags(self) -> None:
        command = release.build_command("api", "1.0.0", REVISION, "Owner", "now", "m.json", True)
        joined = " ".join(command)
        self.assertIn("--platform linux/amd64,linux/arm64", joined)
        self.assertIn("--file build/api/Containerfile", joined)
        self.assertIn("--build-arg VERSION=1.0.0", joined)
        self.assertIn(f"--build-arg REVISION={REVISION}", joined)
        self.assertIn("--label org.opencontainers.image.created=now", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-api:1.0.0", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-api:latest", joined)
        self.assertIn("--sbom generator=docker/buildkit-syft-scanner:1.9.0@sha256:", joined)
        self.assertIn("--push", command)
        self.assertEqual(command[-1], ".")

    def test_every_image_has_a_containerfile(self) -> None:
        self.assertEqual(release.IMAGES, ("api", "app", "docs", "landing"))
        for name in release.IMAGES:
            self.assertTrue((release.ROOT / "build" / name / "Containerfile").is_file(), name)

    def test_the_docs_image_builds_from_its_own_containerfile(self) -> None:
        command = release.build_command("docs", "1.0.0", REVISION, "Owner", "now", "m.json", True)
        joined = " ".join(command)
        self.assertIn("--file build/docs/Containerfile", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-docs:1.0.0", joined)

    def test_the_landing_image_builds_from_its_own_containerfile(self) -> None:
        command = release.build_command(
            "landing", "1.0.0", REVISION, "Owner", "now", "m.json", True
        )
        joined = " ".join(command)
        self.assertIn("--file build/landing/Containerfile", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-landing:1.0.0", joined)

    def test_a_pre_release_gets_no_latest(self) -> None:
        command = release.build_command("app", "1.0.0-rc.1", "abc", "o", "now", "m", True)
        self.assertNotIn("latest", " ".join(command))

    def test_without_publish_nothing_is_pushed(self) -> None:
        command = release.build_command("app", "1.0.0", "abc", "o", "now", "", False)
        for flag in ("--push", "--sbom", "--metadata-file"):
            self.assertNotIn(flag, command)


class DigestTest(unittest.TestCase):
    def test_reads_the_build_metadata(self) -> None:
        text = json.dumps({"containerimage.digest": DIGEST})
        self.assertEqual(release.digest_from_metadata(text), DIGEST)

    def test_refuses_metadata_without_a_digest(self) -> None:
        with self.assertRaises(ValueError):
            release.digest_from_metadata("{}")

    def test_reads_the_digest_from_helm(self) -> None:
        self.assertEqual(release.digest_from_output(f"Pushed: x\nDigest: {DIGEST}\n"), DIGEST)
        with self.assertRaises(ValueError):
            release.digest_from_output("nothing")


class LookupTest(unittest.TestCase):
    def test_only_not_found_counts_as_absent(self) -> None:
        for output in (
            "not found",
            "MANIFEST_UNKNOWN: manifest unknown",
            "HTTP 404",
            "name unknown",
        ):
            with self.subTest(output=output), self.assertRaises(release.Missing):
                release.lookup(Recorder(fail={"x": output}), ["x"])

    def test_any_other_error_stops_the_run(self) -> None:
        for output in ("connection refused", "x509: certificate", "503"):
            with self.subTest(output=output), self.assertRaises(subprocess.CalledProcessError):
                release.lookup(Recorder(fail={"x": output}), ["x"])

    def test_an_image_lookup_returns_none_only_when_not_found(self) -> None:
        run = Recorder(fail={"docker buildx imagetools": "not found"})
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
            }
        )
        release.release_image(run, "api", "v1.0.0", "Owner", REPO, REVISION, True, NOW)
        self.assertTrue(any(c[:3] == ["docker", "buildx", "build"] for c in run.commands))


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
    def test_publish_builds_and_signs_the_digest(self) -> None:
        run = Recorder(fail=ABSENT)
        release.release_image(run, "api", "v1.0.0", "Owner", REPO, REVISION, True, NOW)
        lines = run.lines()
        build = next(c for c in run.commands if c[:3] == ["docker", "buildx", "build"])
        self.assertIn("--push", build)
        self.assertEqual(lines[-1], f"cosign sign --yes ghcr.io/owner/windkraft-api@{DIGEST}")

    def test_an_image_that_exists_is_signed_not_built_again(self) -> None:
        run = Recorder(
            {"docker buildx imagetools": DIGEST + "\n"}, {"cosign verify": "no signatures found"}
        )
        release.release_image(run, "api", "v1.0.0", "Owner", REPO, REVISION, True, NOW)
        self.assertFalse(any(c[:3] == ["docker", "buildx", "build"] for c in run.commands))
        self.assertEqual(run.lines()[-1], f"cosign sign --yes ghcr.io/owner/windkraft-api@{DIGEST}")

    def test_an_image_that_is_signed_needs_nothing(self) -> None:
        run = Recorder({"docker buildx imagetools": DIGEST + "\n"})
        release.release_image(run, "api", "v1.0.0", "Owner", REPO, REVISION, True, NOW)
        self.assertFalse(any(c[0] == "cosign" and c[1] == "sign" for c in run.commands))

    def test_without_publish_only_a_build_runs(self) -> None:
        run = Recorder()
        release.release_image(run, "app", "v1.0.0", "Owner", REPO, REVISION, False, NOW)
        self.assertEqual(len(run.commands), 1)
        self.assertNotIn("--push", run.commands[0])

    def test_a_bad_tag_runs_nothing(self) -> None:
        run = Recorder()
        with self.assertRaises(ValueError):
            release.release_image(run, "api", "main", "o", REPO, REVISION, True, NOW)
        self.assertEqual(run.commands, [])


class ArchiveTest(unittest.TestCase):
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
        files = release.release_cli(run, "v1.0.0", REVISION, publish, dist)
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
        release.release_runner(run, "v1.0.0", REVISION, False, dist)
        release.release_cli(run, "v1.0.0", REVISION, False, dist)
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
        files = release.release_runner(run, "v1.0.0", REVISION, publish, dist)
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

    def test_publishing_the_release_edits_the_draft(self) -> None:
        run = Recorder()
        release.publish_release(run, "v1.0.0")
        self.assertEqual(run.commands, [["gh", "release", "edit", "v1.0.0", "--draft=false"]])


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


class VerifyTagTest(unittest.TestCase):
    CHART = 'version: 1.0.0\nappVersion: "1.0.0"\n'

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

    def test_a_manual_run_needs_a_release_for_the_tag(self) -> None:
        run = Recorder({"gh release list": "v0.9.0\nv1.0.0\n", "git show": self.CHART})
        release.verify_tag(run, "v1.0.0", True)
        run = Recorder({"gh release list": "v0.9.0\n", "git show": self.CHART})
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
    def run_chart(self, run: Recorder, publish: bool, chart_version: str = "1.0.0") -> None:
        self.sleeps: list[float] = []
        with tempfile.TemporaryDirectory() as tmp:
            chart = Path(tmp) / "Chart.yaml"
            chart.write_text(f"version: {chart_version}\nappVersion: {chart_version}\n")
            release.release_chart(
                run,
                "v1.0.0",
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
        finally:
            for key, value in keep.items():
                if value is not None:
                    os.environ[key] = value


if __name__ == "__main__":
    unittest.main()
