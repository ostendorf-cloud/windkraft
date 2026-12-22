# SPDX-License-Identifier: Elastic-2.0
"""Tests of scripts/affected_checks.py."""

import contextlib
import io
import json
import os
import re
import subprocess
import sys
import tempfile
import unittest
import unittest.mock
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import affected_checks  # noqa: E402

CHECKS = {
    "always": ["Taskfile.yaml"],
    "lint": ["**/*.py"],
    "docs": ["docs/**"],
    "site": ["**", "!docs/**", "!*.md"],
}


class Glob(unittest.TestCase):
    def test_a_double_star_crosses_directories(self):
        self.assertTrue(affected_checks.matches("a/b/c.py", ["**/*.py"]))
        self.assertTrue(affected_checks.matches("c.py", ["**/*.py"]))

    def test_a_single_star_stays_in_one_directory(self):
        self.assertTrue(affected_checks.matches("docs/a.md", ["docs/*.md"]))
        self.assertFalse(affected_checks.matches("docs/x/a.md", ["docs/*.md"]))

    def test_a_negative_glob_takes_a_file_out(self):
        self.assertFalse(affected_checks.matches("docs/a.md", ["**", "!docs/**"]))
        self.assertTrue(affected_checks.matches("src/a.go", ["**", "!docs/**"]))

    def test_a_dot_is_not_a_wildcard(self):
        self.assertFalse(affected_checks.matches("aXpy", ["a.py"]))


class Affected(unittest.TestCase):
    def test_no_changed_list_means_every_check(self):
        self.assertEqual(affected_checks.affected(CHECKS, None), ["docs", "lint", "site"])

    def test_only_the_matching_checks(self):
        self.assertEqual(affected_checks.affected(CHECKS, ["scripts/a.py"]), ["lint", "site"])
        self.assertEqual(affected_checks.affected(CHECKS, ["docs/a.md"]), ["docs"])

    def test_an_always_path_means_every_check(self):
        self.assertEqual(
            affected_checks.affected(CHECKS, ["Taskfile.yaml"]), ["docs", "lint", "site"]
        )

    def test_no_changed_file_means_no_check(self):
        self.assertEqual(affected_checks.affected(CHECKS, []), [])


class Main(unittest.TestCase):
    def setUp(self):
        # The step of the CI job that runs the tests has an output file of its own.
        patcher = unittest.mock.patch.dict(os.environ)
        patcher.start()
        self.addCleanup(patcher.stop)
        os.environ.pop("GITHUB_OUTPUT", None)

    def write_map(self, root: Path, name: str, data: object) -> None:
        directory = root / ".github"
        directory.mkdir(exist_ok=True)
        (directory / name).write_text(json.dumps(data), encoding="utf-8")

    def test_map_files_are_merged(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"a": ["x"]})
            self.write_map(root, "affected-checks.extra.json", {"a": ["y"], "b": ["z"]})
            merged = affected_checks.load_map(root)
            self.assertEqual(sorted(merged["a"]), ["x", "y"])
            self.assertEqual(merged["b"], ["z"])

    def test_a_broken_map_is_an_error(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", ["x"])
            with self.assertRaises(affected_checks.MapError):
                affected_checks.load_map(root)

    def test_a_push_runs_every_check_and_writes_the_output(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"b": ["x"], "a": ["y"]})
            output = root / "output"
            out = io.StringIO()
            with (
                contextlib.redirect_stdout(out),
                unittest.mock.patch.dict(os.environ, {"GITHUB_OUTPUT": str(output)}),
            ):
                code = affected_checks.main(["--event", "push"], root)
            self.assertEqual(code, 0)
            self.assertEqual(json.loads(out.getvalue()), ["a", "b"])
            self.assertEqual(output.read_text(encoding="utf-8"), 'checks=["a", "b"]\n')

    def test_a_pull_request_reads_the_changed_files_from_git(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"py": ["**/*.py"], "md": ["**/*.md"]})
            git = ["git", "-c", "user.name=a", "-c", "user.email=a@example.com"]
            for command in (
                ["init", "-b", "main"],
                ["add", "-A"],
                ["-c", "commit.gpgsign=false", "commit", "-m", "base"],
            ):
                subprocess.run([*git, *command], cwd=root, check=True, capture_output=True)
            (root / "a.py").write_text("x = 1\n", encoding="utf-8")
            for command in (
                ["add", "-A"],
                ["-c", "commit.gpgsign=false", "commit", "-m", "change"],
            ):
                subprocess.run([*git, *command], cwd=root, check=True, capture_output=True)
            out = io.StringIO()
            with contextlib.redirect_stdout(out):
                code = affected_checks.main(["--base", "HEAD~1", "--head", "HEAD"], root)
            self.assertEqual(code, 0)
            self.assertEqual(json.loads(out.getvalue()), ["py"])

    def test_a_moved_file_affects_the_checks_of_both_places(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"a": ["a/**"], "b": ["b/**"]})
            (root / "a").mkdir()
            (root / "b").mkdir()
            (root / "a" / "file").write_text("one\ntwo\nthree\n", encoding="utf-8")
            git = ["git", "-c", "user.name=a", "-c", "user.email=a@example.com"]
            git += ["-c", "commit.gpgsign=false"]

            def run(*command: str) -> None:
                subprocess.run([*git, *command], cwd=root, check=True, capture_output=True)

            run("init", "-b", "main")
            run("add", "-A")
            run("commit", "-m", "base")
            run("mv", "a/file", "b/file")
            run("commit", "-m", "move")
            out = io.StringIO()
            # A user setting could turn off the rename detection that the script must not use.
            os.environ["GIT_CONFIG_GLOBAL"] = os.devnull
            with contextlib.redirect_stdout(out):
                code = affected_checks.main(["--base", "HEAD~1", "--head", "HEAD"], root)
            self.assertEqual(code, 0)
            self.assertEqual(json.loads(out.getvalue()), ["a", "b"])

    def test_wrong_usage_is_two(self):
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(affected_checks.main(["--nope"]), 2)


class Repository(unittest.TestCase):
    """The map and the workflow of this repository."""

    @classmethod
    def setUpClass(cls):
        cls.checks = affected_checks.load_map(ROOT)
        cls.names = sorted(name for name in cls.checks if name != affected_checks.ALWAYS)

    def affected(self, path: str) -> list[str]:
        return affected_checks.affected(self.checks, [path])

    def tracked(self) -> list[str]:
        result = subprocess.run(
            ["git", "ls-files", "-z"], cwd=ROOT, check=True, capture_output=True, text=True
        )
        return [path for path in result.stdout.split("\0") if path]

    def jobs(self) -> dict[str, list[str]]:
        """The lines of every job of the check workflow. The standard library has no YAML."""
        text = (ROOT / ".github" / "workflows" / "check.yaml").read_text(encoding="utf-8")
        jobs: dict[str, list[str]] = {}
        lines: list[str] | None = None
        for line in text.split("\njobs:\n", 1)[1].splitlines():
            header = re.match(r"  ([\w-]+):\s*$", line)
            if header:
                lines = jobs.setdefault(header.group(1), [])
            elif lines is not None:
                lines.append(line)
        return jobs

    def test_every_job_has_an_entry_and_every_entry_a_job(self):
        self.assertEqual(sorted(name for name in self.jobs() if name != "affected"), self.names)

    def test_every_check_job_runs_when_listed_or_when_the_list_is_missing(self):
        pull_request_only = {"commit-signoff", "commit-subjects", "dependency-review"}
        for name, lines in self.jobs().items():
            if name == "affected":
                continue
            with self.subTest(job=name):
                event = "github.event_name == 'pull_request' && "
                condition = (
                    "    if: ${{ !cancelled() && "
                    + (event if name in pull_request_only else "")
                    + "(needs.affected.result != 'success' || "
                    + f"contains(fromJSON(needs.affected.outputs.checks), '{name}')) }}}}"
                )
                keys = [line for line in lines if re.match(r"    (needs|if):", line)]
                self.assertEqual(keys, ["    needs: affected", condition])

    def test_every_glob_matches_a_file(self):
        files = self.tracked()
        for name, patterns in self.checks.items():
            for pattern in patterns:
                with self.subTest(check=name, glob=pattern):
                    regex = affected_checks.glob_regex(pattern.removeprefix("!"))
                    self.assertTrue(any(regex.match(path) for path in files))

    def test_what_an_image_copies_affects_the_image_checks(self):
        files = self.tracked()
        # The checks that build an image. `task image` of image-build builds all of them.
        served = ("image-build", "image-run", "chart-install")
        images = dict.fromkeys(("api", "app", "docs", "landing"), served)
        images["runner"] = ("image-build", "runner-chart-install")
        for image, checks in images.items():
            containerfile = ROOT / "build" / image / "Containerfile"
            text = containerfile.read_text(encoding="utf-8").replace("\\\n", " ")
            sources = []
            for line in text.splitlines():
                words = line.split()
                if words[:1] != ["COPY"] or any(w.startswith("--from=") for w in words):
                    continue
                sources += [w for w in words[1:-1] if not w.startswith("--")]
            self.assertTrue(sources, image)
            for source in sources:
                source = source.removeprefix("./").rstrip("/")
                copied = [f for f in files if f == source or f.startswith(source + "/")]
                with self.subTest(image=image, source=source):
                    self.assertTrue(copied)
                    for check in checks:
                        missed = [
                            f for f in copied if not affected_checks.matches(f, self.checks[check])
                        ]
                        self.assertEqual(missed, [], check)

    def test_a_readme_runs_only_the_checks_of_every_file(self):
        self.assertEqual(
            self.affected("README.md"),
            [
                "commit-signatures",
                "commit-signoff",
                "commit-subjects",
                "dependency-review",
                "license-headers",
                "license-spdx",
                "scripts-test",
                "spelling",
                "wording",
            ],
        )

    def test_files_that_checks_read_across_components(self):
        samples = {
            "docs/04.reference/6.errors.md": [
                "go-test",
                "docs-build",
                "landing-test",
                "image-build",
            ],
            "skills/README.md": ["go-test", "go-e2e"],
            "api/openapi.yaml": ["go-test", "generate", "web-generate", "docs-build"],
            "scripts/run_with_limit.py": [
                "web-e2e",
                "web-e2e-real",
                "landing-e2e",
                "seo",
                "image-run",
            ],
        }
        for path, expected in samples.items():
            with self.subTest(path=path):
                self.assertLessEqual(set(expected), set(self.affected(path)))

    def test_the_taskfile_runs_every_check(self):
        self.assertEqual(self.affected("Taskfile.yaml"), self.names)


if __name__ == "__main__":
    unittest.main()
