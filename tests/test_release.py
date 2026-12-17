# SPDX-License-Identifier: Elastic-2.0
"""Tests of the release steps, with every command replaced."""

import json
import subprocess
import sys
import tarfile
import tempfile
import unittest
from collections.abc import Sequence
from datetime import UTC, datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import release  # noqa: E402

DIGEST = "sha256:" + "a" * 64
NOW = datetime(2026, 12, 17, 12, 0, 0, tzinfo=UTC)


class Recorder:
    """Records commands. A command can answer with text."""

    def __init__(
        self,
        answers: dict[str, str] | None = None,
        missing: tuple[str, ...] = ("helm show", "docker buildx imagetools"),
    ) -> None:
        # Commands that start like one of these fail, as a lookup of something absent does.
        self.missing = missing
        self.commands: list[list[str]] = []
        self.envs: list[dict[str, str] | None] = []
        self.stdins: list[str | None] = []
        self.answers = answers or {}
        self.metadata_path: str | None = None

    def __call__(
        self, command: Sequence[str], env: dict[str, str] | None, stdin: str | None
    ) -> str:
        command = list(command)
        if any(" ".join(command).startswith(prefix) for prefix in self.missing):
            raise subprocess.CalledProcessError(1, command)
        self.commands.append(command)
        self.envs.append(env)
        self.stdins.append(stdin)
        if "--metadata-file" in command:
            path = command[command.index("--metadata-file") + 1]
            Path(path).write_text(json.dumps({"containerimage.digest": DIGEST}))
        if command[0] == "go":
            Path(command[command.index("-o") + 1]).write_bytes(b"binary")
        return self.answers.get(command[0], "")

    def lines(self) -> list[str]:
        return [" ".join(c) for c in self.commands]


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
    def test_builds_both_platforms_with_version_labels_and_tags(self) -> None:
        command = release.build_command("api", "1.0.0", "abc", "Owner", "now", "m.json")
        joined = " ".join(command)
        self.assertIn("--platform linux/amd64,linux/arm64", joined)
        self.assertIn("--file build/api/Containerfile", joined)
        self.assertIn("--build-arg VERSION=1.0.0", joined)
        self.assertIn("--build-arg REVISION=abc", joined)
        self.assertIn("--label org.opencontainers.image.created=now", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-api:1.0.0", joined)
        self.assertIn("--tag ghcr.io/owner/windkraft-api:latest", joined)
        self.assertEqual(command[-1], ".")

    def test_a_pre_release_gets_no_latest(self) -> None:
        command = release.build_command("app", "1.0.0-rc.1", "abc", "o", "now", "m.json")
        self.assertNotIn("latest", " ".join(command))


class DigestTest(unittest.TestCase):
    def test_reads_the_build_metadata(self) -> None:
        self.assertEqual(
            release.digest_from_metadata(json.dumps({"containerimage.digest": DIGEST})), DIGEST
        )

    def test_refuses_metadata_without_a_digest(self) -> None:
        with self.assertRaises(ValueError):
            release.digest_from_metadata("{}")

    def test_reads_the_digest_from_helm_push(self) -> None:
        output = f"Pushed: ghcr.io/o/charts/windkraft:1.0.0\nDigest: {DIGEST}\n"
        self.assertEqual(release.digest_from_push(output), DIGEST)
        with self.assertRaises(ValueError):
            release.digest_from_push("nothing")


class ReleaseImageTest(unittest.TestCase):
    def test_publish_builds_signs_and_attests_the_digest(self) -> None:
        run = Recorder()
        release.release_image(run, "api", "v1.0.0", "Owner", "abc", True, NOW)
        lines = run.lines()
        target = f"ghcr.io/owner/windkraft-api@{DIGEST}"
        self.assertIn("--push", run.commands[0])
        self.assertTrue(lines[1].startswith(f"syft scan {target}"))
        self.assertEqual(lines[2], f"cosign sign --yes {target}")
        self.assertIn("cosign attest --yes --type spdxjson --predicate", lines[3])
        self.assertTrue(lines[3].endswith(target))

    def test_without_publish_nothing_is_pushed_or_signed(self) -> None:
        run = Recorder()
        release.release_image(run, "app", "v1.0.0", "Owner", "abc", False, NOW)
        self.assertEqual(len(run.commands), 1)
        self.assertNotIn("--push", run.commands[0])
        self.assertNotIn("--metadata-file", run.commands[0])

    def test_a_bad_tag_runs_nothing(self) -> None:
        run = Recorder()
        with self.assertRaises(ValueError):
            release.release_image(run, "api", "main", "o", "abc", True, NOW)
        self.assertEqual(run.commands, [])


class ExistingVersionTest(unittest.TestCase):
    def test_an_image_that_exists_is_only_signed_never_built_again(self) -> None:
        run = Recorder({"docker": DIGEST + "\n"}, missing=())
        release.release_image(run, "api", "v1.0.0", "Owner", "abc", True, NOW)
        self.assertFalse(any("build" in c for c in run.commands))
        self.assertFalse(any("--push" in c for c in run.commands))
        self.assertTrue(any(c[:2] == ["cosign", "sign"] for c in run.commands))
        self.assertTrue(run.lines()[-1].endswith(f"windkraft-api@{DIGEST}"))

    def test_a_chart_that_exists_is_never_pushed_again(self) -> None:
        run = Recorder({"helm": "name: windkraft\n"}, missing=())
        with tempfile.TemporaryDirectory() as tmp, self.assertRaises(ValueError):
            release.release_chart(run, "v1.0.0", "o", True, "actor", "token", Path(tmp))
        self.assertFalse(any(c[:2] == ["helm", "push"] for c in run.commands))


class ReleaseRunnerTest(unittest.TestCase):
    def build(self, publish: bool) -> tuple[Recorder, list[Path], Path]:
        run = Recorder()
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        dist = Path(tmp.name)
        files = release.release_runner(run, "v1.0.0", "abc", publish, dist)
        return run, files, dist

    def test_builds_the_three_platforms_with_version_and_revision(self) -> None:
        run, files, _ = self.build(False)
        builds = [(e["GOOS"], e["GOARCH"]) for e in run.envs if e]
        self.assertEqual(builds, [("linux", "amd64"), ("linux", "arm64"), ("darwin", "arm64")])
        self.assertTrue(all(e and e["CGO_ENABLED"] == "0" for e in run.envs))
        self.assertIn("-X main.version=1.0.0 -X main.revision=abc", " ".join(run.commands[0]))
        names = [f.name for f in files]
        self.assertIn("windkraft-runner_1.0.0_linux_amd64.tar.gz", names)
        self.assertIn("windkraft-runner_1.0.0_darwin_arm64.tar.gz", names)
        self.assertIn("windkraft-runner_1.0.0_checksums.txt", names)

    def test_the_archive_holds_the_binary_and_the_licence(self) -> None:
        _, files, _ = self.build(False)
        with tarfile.open(files[0]) as archive:
            self.assertEqual(sorted(archive.getnames()), ["LICENSE", "windkraft-runner"])

    def test_the_checksum_file_lists_every_archive(self) -> None:
        _, files, _ = self.build(False)
        lines = files[-1].read_text().splitlines()
        self.assertEqual(len(lines), 3)
        self.assertTrue(all(len(line.split("  ")[0]) == 64 for line in lines))

    def test_without_publish_nothing_is_signed_or_uploaded(self) -> None:
        run, _, _ = self.build(False)
        self.assertFalse(any(c[0] in ("cosign", "gh") for c in run.commands))

    def test_publish_signs_every_file_and_uploads_files_and_bundles(self) -> None:
        run, files, _ = self.build(True)
        signs = [c for c in run.commands if c[:2] == ["cosign", "sign-blob"]]
        self.assertEqual(len(signs), 4)
        upload = next(c for c in run.commands if c[:3] == ["gh", "release", "upload"])
        self.assertEqual(upload[3], "v1.0.0")
        self.assertEqual(len(upload) - 4, 8)
        self.assertEqual(len(files), 8)


class ChecksumTest(unittest.TestCase):
    def test_uses_the_format_of_sha256sum(self) -> None:
        text = release.checksum_lines({"b": b"2", "a": b"1"})
        self.assertEqual(
            text,
            "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b  a\n"
            "d4735e3a265e16eee03f59718b9b5d03019c07d8b6c51f90da3a666eec13ab35  b\n",
        )


class ReleaseChartTest(unittest.TestCase):
    def run_chart(self, publish: bool) -> Recorder:
        run = Recorder({"helm": f"Digest: {DIGEST}\n"})
        with tempfile.TemporaryDirectory() as tmp:
            release.release_chart(run, "v1.0.0", "Owner", publish, "actor", "token", Path(tmp))
        return run

    def test_packages_with_version_and_app_version(self) -> None:
        run = self.run_chart(False)
        self.assertEqual(len(run.commands), 1)
        joined = " ".join(run.commands[0])
        self.assertIn("--version 1.0.0 --app-version 1.0.0", joined)

    def test_publish_pushes_to_the_lower_case_path_and_signs_the_digest(self) -> None:
        run = self.run_chart(True)
        lines = run.lines()
        self.assertTrue(any(line.startswith("helm registry login ghcr.io") for line in lines))
        push = next(line for line in lines if line.startswith("helm push"))
        self.assertTrue(push.endswith("oci://ghcr.io/owner/charts"))
        self.assertEqual(lines[-1], f"cosign sign --yes ghcr.io/owner/charts/windkraft@{DIGEST}")

    def test_the_token_goes_through_stdin_only(self) -> None:
        run = self.run_chart(True)
        self.assertEqual(run.stdins.count("token"), 1)
        self.assertFalse(any("token" in " ".join(c) for c in run.commands))


class MainTest(unittest.TestCase):
    def test_a_bad_tag_fails_with_one(self) -> None:
        import os

        old = os.environ.get("RELEASE_TAG")
        os.environ["RELEASE_TAG"] = "main"
        try:
            self.assertEqual(release.main(["release.py", "chart"]), 1)
        finally:
            if old is None:
                del os.environ["RELEASE_TAG"]
            else:
                os.environ["RELEASE_TAG"] = old


if __name__ == "__main__":
    unittest.main()
