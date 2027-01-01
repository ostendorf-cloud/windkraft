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
from collections.abc import Callable, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import affected_checks  # noqa: E402
import clean_environment  # noqa: E402, F401

CHECKS = {
    "always": ["Taskfile.yaml"],
    "lint": ["**/*.py"],
    "docs": ["docs/**"],
    "site": ["**", "!docs/**", "!*.md"],
}

# The checks that CI runs in parts, each with its part jobs. The job of the check is their result.
PARTS = {
    "go-test": ["go-test-packages", "go-test-runner", "go-test-resources-1", "go-test-resources-2"],
    "web-e2e": ["web-e2e-1", "web-e2e-2", "web-e2e-3", "web-e2e-4"],
}


class Glob(unittest.TestCase):
    def test_a_double_star_crosses_directories(self) -> None:
        self.assertTrue(affected_checks.matches("a/b/c.py", ["**/*.py"]))
        self.assertTrue(affected_checks.matches("c.py", ["**/*.py"]))

    def test_a_single_star_stays_in_one_directory(self) -> None:
        self.assertTrue(affected_checks.matches("docs/a.md", ["docs/*.md"]))
        self.assertFalse(affected_checks.matches("docs/x/a.md", ["docs/*.md"]))

    def test_a_negative_glob_takes_a_file_out(self) -> None:
        self.assertFalse(affected_checks.matches("docs/a.md", ["**", "!docs/**"]))
        self.assertTrue(affected_checks.matches("src/a.go", ["**", "!docs/**"]))

    def test_a_dot_is_not_a_wildcard(self) -> None:
        self.assertFalse(affected_checks.matches("aXpy", ["a.py"]))


class Affected(unittest.TestCase):
    def test_no_changed_list_means_every_check(self) -> None:
        self.assertEqual(affected_checks.affected(CHECKS, None), ["docs", "lint", "site"])

    def test_only_the_matching_checks(self) -> None:
        self.assertEqual(affected_checks.affected(CHECKS, ["scripts/a.py"]), ["lint", "site"])
        self.assertEqual(affected_checks.affected(CHECKS, ["docs/a.md"]), ["docs"])

    def test_an_always_path_means_every_check(self) -> None:
        self.assertEqual(
            affected_checks.affected(CHECKS, ["Taskfile.yaml"]), ["docs", "lint", "site"]
        )

    def test_no_changed_file_means_no_check(self) -> None:
        self.assertEqual(affected_checks.affected(CHECKS, []), [])


class Main(unittest.TestCase):
    def setUp(self) -> None:
        # The step of the CI job that runs the tests has an output file of its own.
        patcher = unittest.mock.patch.dict(os.environ)
        patcher.start()
        self.addCleanup(patcher.stop)
        os.environ.pop("GITHUB_OUTPUT", None)

    def write_map(self, root: Path, name: str, data: object) -> None:
        directory = root / ".github"
        directory.mkdir(exist_ok=True)
        (directory / name).write_text(json.dumps(data), encoding="utf-8")

    def test_map_files_are_merged(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"a": ["x"]})
            self.write_map(root, "affected-checks.extra.json", {"a": ["y"], "b": ["z"]})
            merged = affected_checks.load_map(root)
            self.assertEqual(sorted(merged["a"]), ["x", "y"])
            self.assertEqual(merged["b"], ["z"])

    def test_a_broken_map_is_an_error(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", ["x"])
            with self.assertRaises(affected_checks.MapError):
                affected_checks.load_map(root)

    def test_a_push_runs_every_check_and_writes_the_output(self) -> None:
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

    def test_a_pull_request_reads_the_changed_files_from_git(self) -> None:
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

    def test_a_moved_file_affects_the_checks_of_both_places(self) -> None:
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

    def test_only_the_release_pull_request_of_this_repository_runs_every_check(self) -> None:
        cases = (
            # head branch, head repository, repository, event, every check
            ("release-me/main", "o/r", "o/r", "pull_request", True),
            ("release-me/main", "fork/r", "o/r", "pull_request", False),
            ("release-me/main", "", "o/r", "pull_request", False),
            ("release-me/main", "", "", "pull_request", False),
            ("release-me/other", "o/r", "o/r", "pull_request", False),
            ("feat/x", "o/r", "o/r", "pull_request", False),
        )
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.write_map(root, "affected-checks.json", {"a": ["a"], "b": ["b"]})
            for head_ref, head_repository, repository, event, every in cases:
                with (
                    self.subTest(ref=head_ref, head=head_repository, repository=repository),
                    # git cannot say here, so the changed files come from a fake.
                    unittest.mock.patch.object(
                        affected_checks, "changed_files", return_value=["a"]
                    ),
                    contextlib.redirect_stdout(io.StringIO()) as out,
                    contextlib.redirect_stderr(io.StringIO()),
                ):
                    code = affected_checks.main(
                        [
                            "--event",
                            event,
                            "--base",
                            "abc",
                            "--repository",
                            repository,
                            f"--head-ref={head_ref}",
                            f"--head-repository={head_repository}",
                        ],
                        root,
                    )
                    self.assertEqual(code, 0)
                    self.assertEqual(json.loads(out.getvalue()), ["a", "b"] if every else ["a"])

    def test_wrong_usage_is_two(self) -> None:
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(affected_checks.main(["--nope"]), 2)


Api = Callable[[Sequence[str]], str]


class Queue(unittest.TestCase):
    """A push asks which macOS jobs of the merge queue succeeded. A fake stands in for gh."""

    EVERY = ["go-test", "go-test-macos", "runner-smoke-macos"]

    def setUp(self) -> None:
        patcher = unittest.mock.patch.dict(os.environ)
        patcher.start()
        self.addCleanup(patcher.stop)
        os.environ.pop("GITHUB_OUTPUT", None)
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        (self.root / ".github").mkdir()
        (self.root / ".github" / "affected-checks.json").write_text(
            json.dumps({name: ["x"] for name in self.EVERY}), encoding="utf-8"
        )
        self.calls: list[list[str]] = []

    def github(self, *runs: dict[str, str | None]) -> Api:
        """A gh that knows one merge queue run for each mapping of job name to conclusion."""

        def api(arguments: Sequence[str]) -> str:
            self.calls.append(list(arguments))
            path = arguments[-1]
            if "/workflows/check.yaml/runs?" in path:
                self.assertIn("head_sha=abc&event=merge_group", path)
                return json.dumps({"workflow_runs": [{"id": i} for i in range(len(runs))]})
            run = int(re.findall(r"/runs/(\d+)/jobs", path)[0])
            jobs = [{"name": n, "conclusion": c} for n, c in runs[run].items()]
            # Two pages, as --slurp gives them.
            return json.dumps([{"jobs": jobs[:1]}, {"jobs": jobs[1:]}])

        return api

    def listed(self, api: Api, event: str = "push") -> tuple[list[str], str]:
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = affected_checks.main(
                ["--event", event, "--head", "abc", "--repository", "o/r"], self.root, api
            )
        self.assertEqual(code, 0)
        return json.loads(out.getvalue()), err.getvalue()

    def test_the_jobs_that_passed_in_the_queue_are_left_out(self) -> None:
        api = self.github({"go-test-macos": "success", "runner-smoke-macos": "success"})
        names, err = self.listed(api)
        self.assertEqual(names, ["go-test"])
        self.assertIn("run 0", err)

    def test_each_check_is_judged_alone(self) -> None:
        for conclusion in ("failure", "cancelled", "skipped", None):  # spelling-ok: GitHub value
            with self.subTest(conclusion=conclusion):
                api = self.github({"go-test-macos": "success", "runner-smoke-macos": conclusion})
                self.assertEqual(self.listed(api)[0], ["go-test", "runner-smoke-macos"])

    def test_a_missing_job_runs(self) -> None:
        api = self.github({"go-test-macos": "success"})
        self.assertEqual(self.listed(api)[0], ["go-test", "runner-smoke-macos"])

    def test_only_the_macos_checks_are_left_out(self) -> None:
        api = self.github({"go-test": "success", "go-test-macos (copy)": "success"})
        self.assertEqual(self.listed(api)[0], self.EVERY)

    def test_a_job_of_any_queue_run_of_the_commit_counts(self) -> None:
        api = self.github({"go-test-macos": "success"}, {"runner-smoke-macos": "success"})
        self.assertEqual(self.listed(api)[0], ["go-test"])

    def test_on_any_doubt_every_check_runs(self) -> None:
        def fails(error: Exception) -> Api:
            def api(arguments: Sequence[str]) -> str:
                raise error

            return api

        cases = {
            "no run": self.github(),
            "no gh": fails(FileNotFoundError("gh")),
            "error": fails(subprocess.CalledProcessError(1, "gh", stderr="HTTP 403\n")),
            "timeout": fails(subprocess.TimeoutExpired("gh", 30)),
            # subprocess gives the output of a timed out call as bytes, also with text=True.
            "timeout after output": fails(subprocess.TimeoutExpired("gh", 30, stderr=b"wait\n")),
            "broken JSON": lambda arguments: "{",
            "other JSON": lambda arguments: '{"message": "Not Found"}',
            "other type": lambda arguments: "[1]",
        }
        for name, api in cases.items():
            with self.subTest(case=name):
                names, err = self.listed(api)
                self.assertEqual(names, self.EVERY)
                self.assertEqual(len(err.splitlines()), 1, err)

    def test_the_queue_and_a_pull_request_never_ask_github(self) -> None:
        api = self.github({"go-test-macos": "success", "runner-smoke-macos": "success"})
        for event in ("merge_group", "pull_request"):
            with self.subTest(event=event):
                self.assertEqual(self.listed(api, event)[0], self.EVERY)
        self.assertEqual(self.calls, [])


class Repository(unittest.TestCase):
    """The map and the workflow of this repository."""

    checks: dict[str, list[str]]
    names: list[str]

    @classmethod
    def setUpClass(cls) -> None:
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

    def parts(self, check: str) -> list[str]:
        """The jobs that the job of a check sums up. They have no entry of their own in the map."""
        needs = next(line for line in self.jobs()[check] if line.startswith("    needs: "))
        names = needs.removeprefix("    needs: ").strip("[]").split(", ")
        self.assertIn("affected", names)
        return [name for name in names if name != "affected"]

    def test_every_job_has_an_entry_and_every_entry_a_job(self) -> None:
        parts = {part for names in PARTS.values() for part in names}
        no_entry = {"affected", "pr-images", "native-images", *parts}
        self.assertEqual(sorted(name for name in self.jobs() if name not in no_entry), self.names)
        self.assertLessEqual(parts, set(self.jobs()))
        self.assertEqual(parts & set(self.names), set())

    def test_a_check_in_parts_fails_unless_every_part_passed(self) -> None:
        cases = {
            "success success success success success": True,
            "success success failure success success": False,
            "success success success cancelled success": False,  # spelling-ok: GitHub value
            "success skipped success success success": False,
            "failure success success success success": False,
        }
        for check, parts in PARTS.items():
            with self.subTest(check=check):
                self.assertEqual(self.parts(check), parts)
                lines = self.jobs()[check]
                self.assertIn("          RESULTS: ${{ join(needs.*.result, ' ') }}", lines)
                start = lines.index("        run: |") + 1
                script = "\n".join(lines[start : lines.index("        env:", start)])
                for results, passes in cases.items():
                    with self.subTest(results=results):
                        # The shell of a run step.
                        result = subprocess.run(
                            ["bash", "-e", "-c", script],
                            env={**os.environ, "NEEDS": "", "RESULTS": results},
                            capture_output=True,
                        )
                        self.assertEqual(result.returncode == 0, passes)

    def test_the_parts_of_web_e2e_run_every_browser_test_once(self) -> None:
        taskfile = (ROOT / "Taskfile.yaml").read_text(encoding="utf-8")
        tasks = {
            name: body.splitlines()
            for name, body in re.findall(
                r"^  check:(web-e2e(?:-\d+)?):\n((?:    .*\n)+)", taskfile, re.MULTILINE
            )
        }
        parts = PARTS["web-e2e"]
        self.assertEqual(list(tasks), ["web-e2e", *parts])
        # Everything but the description: dependencies and command.
        whole = [line for line in tasks["web-e2e"] if not line.startswith("    desc: ")]
        command = "pnpm --filter @windkraft/app exec node e2e/repeat-start.ts playwright test"
        self.assertEqual(
            whole,
            ["    deps: [build:web, install:web-browsers]", "    cmds:", f"      - {command}"],
        )
        jobs = self.jobs()
        for index, part in enumerate(parts, start=1):
            with self.subTest(part=part):
                task = [line for line in tasks[part] if not line.startswith("    desc: ")]
                self.assertEqual(task, [*whole[:-1], f"{whole[-1]} --shard={index}/{len(parts)}"])
                lines = jobs[part]
                runs = [line.strip() for line in lines if re.match(r"\s+(- )?run:", line)]
                self.assertEqual(runs, [f"- run: task check:{part}"])
                names = [line.strip() for line in lines if re.match(r"\s+name:", line)]
                self.assertEqual(names, [f"name: layout-failures-{index}"])
        # The whole suite runs once in `task check`, without the parts.
        default = re.findall(r"^      - check:(web-e2e(?:-\d+)?)$", taskfile, re.MULTILINE)
        self.assertEqual(default, ["web-e2e"])

    def test_every_check_job_runs_when_listed_or_when_the_list_is_missing(self) -> None:
        pull_request_only = {"commit-signoff", "commit-subjects", "dependency-review", "pr-images"}
        events = dict.fromkeys(pull_request_only, "github.event_name == 'pull_request' && ")
        # A push has neither a pull request nor a group of the merge queue to read.
        events["upgrade-notes"] = "github.event_name != 'push' && "
        check_of = {part: check for check, parts in PARTS.items() for part in parts}
        for name, lines in self.jobs().items():
            if name in ("affected", "native-images"):
                continue
            with self.subTest(job=name):
                needs, status, entry = "affected", "!cancelled()", name
                if name == "pr-images":
                    entry = "image-build"
                elif name in check_of:
                    entry = check_of[name]
                elif name in PARTS:
                    # A skipped job counts as passed, so the result has to run after a part failed.
                    needs, status = f"[{', '.join(['affected', *PARTS[name]])}]", "always()"
                condition = (
                    f"    if: ${{{{ {status} && "
                    + events.get(name, "")
                    + "(needs.affected.result != 'success' || "
                    + f"contains(fromJSON(needs.affected.outputs.checks), '{entry}')) }}}}"
                )
                keys = [line for line in lines if re.match(r"    (needs|if):", line)]
                self.assertEqual(keys, [f"    needs: {needs}", condition])

    def test_the_job_affected_passes_the_branch_of_the_pull_request(self) -> None:
        # Without it the release pull request would skip checks again, seen only at a release.
        lines = [line.strip() for line in self.jobs()["affected"]]
        run = " ".join(lines)
        for argument, variable, value in (
            ("--head-ref", "HEAD_REF", "ref"),
            ("--head-repository", "HEAD_REPOSITORY", "repo.full_name"),
        ):
            with self.subTest(argument=argument):
                self.assertIn(f'{argument}="${variable}"', run)
                expression = f"${{{{ github.event.pull_request.head.{value} }}}}"
                self.assertIn(f"{variable}: {expression}", lines)

    def test_every_glob_matches_a_file(self) -> None:
        files = self.tracked()
        for name, patterns in self.checks.items():
            for pattern in patterns:
                with self.subTest(check=name, glob=pattern):
                    regex = affected_checks.glob_regex(pattern.removeprefix("!"))
                    self.assertTrue(any(regex.match(path) for path in files))

    def test_what_an_image_copies_affects_the_image_checks(self) -> None:
        files = self.tracked()
        # The checks that build an image. `task image` of image-build builds all of them.
        served = ("image-build", "image-run", "chart-install")
        images: dict[str, tuple[str, ...]] = dict.fromkeys(
            ("api", "app", "docs", "landing"), served
        )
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

    def test_a_readme_runs_only_the_checks_of_every_file(self) -> None:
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
                "upgrade-notes",
                "web-e2e",
                "wording",
            ],
        )

    def discover_test_inputs(self) -> set[tuple[str, str, str]]:
        tracked = set(self.tracked())
        inputs: set[tuple[str, str, str]] = set()
        owned: tuple[str, ...]
        for source in tracked:
            if source.startswith("apps/app/tests/") and source.endswith((".ts", ".js")):
                job = "web-test"
                owned = ("apps/app/",)
                text = (ROOT / source).read_text(encoding="utf-8")
                paths = re.findall(
                    r"""readFileSync\(\s*(?:fileURLToPath\(\s*)?new URL\(\s*['"]([^'"]+)['"]"""
                    r"\s*,\s*import\.meta\.url\s*\)",
                    text,
                )
            elif source.endswith("_test.go"):
                job = "go-test"
                owned = ("cmd/", "internal/")
                text = (ROOT / source).read_text(encoding="utf-8")
                if "os.ReadFile(" not in text or re.search(
                    r"^//go:build (?:e2e|hostsetup|windows)$", text, re.M
                ):
                    continue
                paths = re.findall(r'os\.ReadFile\(\s*["`]([^"`]+)["`]\s*\)', text)
                for name, body in re.findall(
                    r"(\w+)\s*:=\s*map\[string\][^{\n]+\{(.*?)\n\s*\}", text, re.S
                ):
                    if re.search(
                        rf"for (\w+)(?:, \w+)? := range {name} \{{\s*[^\n]*os\.ReadFile\(\1\)",
                        text,
                    ):
                        paths.extend(re.findall(r'["`]([^"`]+)["`]\s*:', body))
            else:
                continue
            for path in paths:
                target = os.path.normpath(Path(source).parent / path)
                if target in tracked and not target.startswith(owned):
                    inputs.add((source, target, job))
        return inputs

    def test_cross_component_test_inputs(self) -> None:
        inputs = self.discover_test_inputs()
        runner = "internal/runnerpod/agent_env_test.go"
        expected = {
            ("apps/app/tests/sign-in.test.ts", "internal/hosts/setup/setup.go", "web-test"),
            ("apps/app/tests/activity-hold-ups.test.ts", "api/openapi.yaml", "web-test"),
            ("internal/api/gen/spec_test.go", "api/openapi.yaml", "go-test"),
            (runner, "charts/windkraft-runner/templates/deployment.yaml", "go-test"),
            (runner, "build/runner/Containerfile", "go-test"),
        }
        self.assertFalse(expected - inputs, f"undetected reads: {expected - inputs}")
        for source, path, job in sorted(inputs):
            with self.subTest(source=source, path=path, job=job):
                self.assertIn(job, self.affected(path))

    def test_files_that_checks_read_across_components(self) -> None:
        samples = {
            "docs/04.reference/6.errors.md": [
                "web-e2e",
                "go-test",
                "docs-build",
                "docs-e2e",
                "landing-test",
                "image-build",
            ],
            "api/openapi.yaml": [
                "go-test",
                "generate",
                "web-generate",
                "docs-build",
                "docs-e2e",
                # The binaries embed the document.
                "go-e2e",
                "go-lint",
                "runner-cross",
                "web-e2e-real",
                "image-build",
            ],
            "api/spec.go": [
                "go-test",
                "go-e2e",
                "go-lint",
                "runner-cross",
                "web-e2e-real",
                "image-build",
            ],
            "apps/footer-version.ts": [
                "docs-build",
                "docs-e2e",
                "docs-links",
                "docs-lint",
                "docs-typecheck",
                "landing-build",
                "landing-e2e",
                "landing-lint",
                "landing-typecheck",
                "web-build",
                "web-e2e",
                "web-e2e-real",
                "web-lint",
                "web-test",
                "web-typecheck",
            ],
            "apps/docs/playwright.config.ts": ["docs-e2e"],
            "apps/app/e2e/repeat-start.ts": ["docs-e2e", "landing-e2e"],
            "apps/landing/e2e/static-server.ts": ["docs-e2e", "landing-e2e"],
            "scripts/run_with_limit.py": [
                "docs-e2e",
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

    def built(self, *arguments: str) -> list[str]:
        """The tracked files that `go list` on macOS says a build of these packages reads."""
        result = subprocess.run(
            ["go", "list", "-e", "-json=ImportPath,Dir,EmbedFiles,TestEmbedFiles,XTestEmbedFiles"]
            + list(arguments),
            cwd=ROOT,
            env={**os.environ, "GOOS": "darwin", "GOPROXY": "off"},
            check=True,
            capture_output=True,
            text=True,
        )
        decoder, text, packages = json.JSONDecoder(), result.stdout.strip(), []
        while text:
            package, end = decoder.raw_decode(text)
            packages.append(package)
            text = text[end:].lstrip()
        tracked = self.tracked()
        files: set[str] = set()
        for package in packages:
            directory = Path(package.get("Dir") or os.devnull)
            if not directory.is_relative_to(ROOT):
                continue
            folder = directory.relative_to(ROOT).as_posix()
            files.update(f for f in tracked if Path(f).parent.as_posix() == folder)
            for key in ("EmbedFiles", "TestEmbedFiles", "XTestEmbedFiles"):
                files.update(f"{folder}/{name}" for name in package.get(key) or [])
        return sorted(files)

    def test_what_the_macos_checks_build_affects_them(self) -> None:
        builds = {
            "go-test-macos": ["-deps", "-test", "./cmd/runner/...", "./internal/runner/..."],
            "runner-smoke-macos": ["-deps", "./cmd/runner", "./cmd/windkraft"],
        }
        self.assertEqual(sorted(builds), sorted(affected_checks.QUEUE_PROVEN))
        for check, arguments in builds.items():
            with self.subTest(check=check):
                files = self.built(*arguments)
                self.assertIn("internal/runner/run.go", files)
                missed = [f for f in files if not affected_checks.matches(f, self.checks[check])]
                self.assertEqual(missed, [])

    def test_a_go_file_runs_the_macos_checks_that_build_it(self) -> None:
        samples = {
            "internal/httpserver/server.go": [],
            "internal/runner/run.go": ["go-test-macos", "runner-smoke-macos"],
            "internal/cli/runners.go": ["runner-smoke-macos"],
        }
        for path, expected in samples.items():
            with self.subTest(path=path):
                macos = set(affected_checks.QUEUE_PROVEN) & set(self.affected(path))
                self.assertEqual(sorted(macos), expected)

    def test_the_taskfile_runs_every_check(self) -> None:
        self.assertEqual(self.affected("Taskfile.yaml"), self.names)


class ScriptChecks(unittest.TestCase):
    def test_script_inputs(self) -> None:
        checks = affected_checks.load_map(ROOT)
        for path in (
            ".github/workflows/codeql.yaml",
            ".github/workflows/scorecard.yaml",
            ".github/workflows/release.yaml",
            "scripts/release.py",
            "tests/test_taskfile.py",
            "ruff.toml",
            "mypy.ini",
        ):
            with self.subTest(path=path):
                selected = affected_checks.affected(checks, [path])
                self.assertIn("scripts-lint", selected)
                self.assertIn("scripts-test", selected)

    def test_local_and_ci_steps(self) -> None:
        workflow = (ROOT / ".github/workflows/check.yaml").read_text(encoding="utf-8")
        tasks = (ROOT / "Taskfile.yaml").read_text(encoding="utf-8")
        job = re.split(r"^  \S", workflow.split("\n  scripts-lint:\n")[1], maxsplit=1, flags=re.M)[
            0
        ]
        deps = re.split(r"^  \S", tasks.split("\n  check:\n")[1], maxsplit=1, flags=re.M)[0]
        for name in ("actions-lint", "scripts-typecheck", "scripts-lint"):
            self.assertIn(f"- run: task check:{name}\n", job)
            self.assertIn(f"- check:{name}\n", deps)


if __name__ == "__main__":
    unittest.main()
