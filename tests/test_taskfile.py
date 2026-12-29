# SPDX-License-Identifier: Elastic-2.0
"""Tests of the Taskfile, read as text."""

import re
import unittest
from pathlib import Path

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
                task = re.search(
                    rf"^  check:{name}:\n((?:(?:    .*)?\n)+)", taskfile, re.MULTILINE
                ).group(1)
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


if __name__ == "__main__":
    unittest.main()
