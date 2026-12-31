# SPDX-License-Identifier: Elastic-2.0
"""Checks of the Taskfile and scan workflows."""

import os
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

import clean_environment  # noqa: F401

ROOT = Path(__file__).resolve().parent.parent


class TemporaryFolderTest(unittest.TestCase):
    def test_every_mktemp_command_is_its_own(self) -> None:
        # Task runs an identical `sh` command once per call, so two tasks would share a folder.
        taskfile = (ROOT / "Taskfile.yaml").read_text(encoding="utf-8")
        commands = re.findall(r"^\s*sh: (.*mktemp.*)$", taskfile, re.MULTILINE)
        self.assertTrue(commands)
        self.assertCountEqual(commands, set(commands))


class ChartSchemasTest(unittest.TestCase):
    def test_kubeconform_reads_only_committed_schemas(self) -> None:
        # A schema location that is a URL, or the word default, is a download on every run.
        taskfile = (ROOT / "Taskfile.yaml").read_text(encoding="utf-8")
        locations = re.findall(r"-schema-location +(\"[^\"]*\"|\S+)", taskfile)
        self.assertTrue(locations)
        for location in locations:
            with self.subTest(location=location):
                path = location.strip('"')
                self.assertTrue(path.startswith("charts/schemas/"))
                self.assertTrue((ROOT / path.split("{{")[0]).is_dir())


class GoTestPartsTest(unittest.TestCase):
    def test_the_parts_run_every_go_test(self) -> None:
        # Either side of the split is the rest of the other, so no package and no test drops out.
        taskfile = (ROOT / "Taskfile.yaml").read_text(encoding="utf-8")
        go_test = "go test -race -count=1 "
        commands = {
            "go-test": "20m ./...",
            "go-test-packages": "10m",
            "go-test-runner": "./cmd/runner/... ./internal/runner/...",
            "go-test-resources-1": "10m -run '{{.RESOURCETEST_FIRST_HALF}}' {{.RESOURCETEST}}",
            "go-test-resources-2": "10m -skip '{{.RESOURCETEST_FIRST_HALF}}' {{.RESOURCETEST}}",
        }
        for name, arguments in commands.items():
            with self.subTest(task=name):
                task = re.findall(
                    rf"^  check:{name}:\n((?:(?:    .*)?\n)+)", taskfile, re.MULTILINE
                )[0]
                found = [
                    line.strip().removeprefix("- ")
                    for line in task.splitlines()
                    if "go test " in line
                ]
                timeout = "" if name == "go-test-runner" else "-timeout "
                self.assertEqual(found, [(go_test + timeout + arguments).strip()])
        self.assertIn("      PACKAGES:\n        sh: go list ./...\n", taskfile)
        self.assertIn(
            "      RUNNER_PACKAGES:\n        sh: go list ./cmd/runner/... ./internal/runner/...\n",
            taskfile,
        )
        self.assertIn(
            "{{range without (splitLines .PACKAGES) .RESOURCETEST}}"
            "{{if not (has . (splitLines $.RUNNER_PACKAGES))}}{{.}} {{end}}{{end}}",
            taskfile,
        )


class LocalChecks(unittest.TestCase):
    def setUp(self) -> None:
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        shutil.copy(ROOT / "Taskfile.yaml", self.root)

    def task(self, *names: str, diagnostic: str = "") -> None:
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "WINDKRAFT_"))}
        env.update(PATH=f"{self.root}{os.pathsep}{env['PATH']}", COMPOSE="compose")
        result = subprocess.run(
            ["task", *names],
            cwd=self.root,
            env=env,
            timeout=90,
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
        )
        if diagnostic:
            self.assertNotEqual(result.returncode, 0)
            self.assertRegex(result.stdout, diagnostic)
        else:
            self.assertEqual(result.returncode, 0, result.stdout)

    def test_shell_blocks(self) -> None:
        (self.root / ".git").mkdir()
        path = self.root / ".github/workflows/example.yaml"
        path.parent.mkdir(parents=True)
        for command, error in [('echo "$HOME"', ""), ("echo $HOME", r"example.yaml:.*SC2086")]:
            path.write_text(
                f"""on: push
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - run: {command}
""",
                encoding="utf-8",
            )
            self.task("check:actions-lint", diagnostic=error)

    def test_types_in_both_trees(self) -> None:
        shutil.copy(ROOT / "mypy.ini", self.root)
        for tree in ("scripts", "tests"):
            (self.root / tree).mkdir()
        for bad in ("", "scripts", "tests"):
            for tree in ("scripts", "tests"):
                value = "'bad'" if tree == bad else "1"
                (self.root / tree / f"{tree}_example.py").write_text(
                    f"x: int = {value}\n", encoding="utf-8"
                )
            self.task(
                "check:scripts-typecheck",
                diagnostic=rf"{bad}_example.py:1: error: Incompatible types" if bad else "",
            )

    def test_each_image_built_once(self) -> None:
        for name, argument in [("compose", "$4"), ("python", "$1")]:
            path = self.root / name
            path.write_text(f'#!/bin/sh\necho "{argument}" >> calls\n', encoding="utf-8")
            path.chmod(0o700)
        self.task("check:image-build", "check:chart-install", "check:runner-chart-install")
        calls = (self.root / "calls").read_text(encoding="utf-8").splitlines()
        charts = {
            "scripts/chart_install.py": ["server", "app", "docs", "landing"],
            "scripts/runner_chart_install.py": ["runner"],
        }
        self.assertCountEqual(calls, [*charts, *sum(charts.values(), [])])
        for chart, images in charts.items():
            for image in images:
                self.assertLess(calls.index(image), calls.index(chart))


class Scans(unittest.TestCase):
    def test_scan_groups(self) -> None:
        for name in ("codeql", "scorecard"):
            workflow = (ROOT / f".github/workflows/{name}.yaml").read_text(encoding="utf-8")
            group: list[str] = re.findall(r"^  group: (.+)$", workflow, re.M)
            event = "${{ github.event_name }}"
            key = "${{ github.event_name == 'push' && github.sha || github.ref }}"
            cancel = "${{ github.event_name == 'pull_request' }}" if name == "codeql" else "false"
            with self.subTest(name=name):
                self.assertEqual(group, [f"{name}-{event}-{key}"])
                self.assertEqual(
                    re.findall(r"^  cancel-in-progress: (.+)$", workflow, re.M), [cancel]
                )

                def render(
                    trigger: str,
                    sha: str,
                    ref: str = "main",
                    template: str = group[0],
                    event: str = event,
                    key: str = key,
                ) -> str:
                    return template.replace(event, trigger).replace(
                        key, sha if trigger == "push" else ref
                    )

                self.assertEqual(
                    len({render("push", "a"), render("push", "b"), render("schedule", "b")}), 3
                )
                if name == "codeql":
                    self.assertEqual(
                        render("pull_request", "a", "pr"), render("pull_request", "b", "pr")
                    )
                    self.assertNotEqual(
                        render("merge_group", "a", "queue1"), render("merge_group", "a", "queue2")
                    )


if __name__ == "__main__":
    unittest.main()
