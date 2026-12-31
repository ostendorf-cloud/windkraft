# SPDX-License-Identifier: Elastic-2.0
"""Tests of the Go cache of the check workflow, read as text."""

import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
# Each job that saves a Go cache, with the start of its key.
JOBS = {
    "go-test-packages": "go-test-",
    "go-e2e": "go-e2e-",
    "go-lint": "go-lint-",
    "runner-cross": "runner-cross-",
}
# These jobs only read the cache of go-test-packages.
READERS = ("go-test-runner", "go-test-resources-1", "go-test-resources-2")
GO_TESTS = ("go-test", "go-test-packages", *READERS, "go-e2e")


def workflow() -> str:
    return (ROOT / ".github" / "workflows" / "check.yaml").read_text(encoding="utf-8")


def steps(job: str) -> list[str]:
    block = re.findall(rf"^  {job}:\n((?:(?:    .*)?\n)+)", workflow(), re.MULTILINE)[0]
    return re.split(r"^      - ", block, flags=re.MULTILINE)[1:]


def only(job: str, start: str) -> tuple[int, str]:
    found = [(at, step) for at, step in enumerate(steps(job)) if step.startswith(start)]
    assert len(found) == 1, f"{job}: {len(found)} steps start with {start!r}"
    return found[0]


def paths(step: str) -> list[str]:
    match = re.search(r"^          path: \|\n((?:            .*\n)+)", step, re.MULTILINE)
    assert match is not None
    return match.group(1).split()


def key(step: str) -> str:
    match = re.search(r"^          key: (.*)$", step, re.MULTILINE)
    assert match is not None
    return match.group(1)


class GoCacheTest(unittest.TestCase):
    def test_each_job_restores_first_and_saves_last(self) -> None:
        for job in JOBS:
            with self.subTest(job=job):
                restored, restore = only(job, "uses: actions/cache/restore@")
                saved, save = only(job, "uses: actions/cache/save@")
                # Before mise, which can fill the module cache with read-only files.
                self.assertLess(restored, only(job, "uses: jdx/mise-action@")[0])
                # After the task, so a failed check saves nothing.
                self.assertGreater(saved, only(job, f"run: task check:{job}\n")[0])
                # A restore finds no entry that was saved with other paths.
                self.assertEqual(paths(restore), paths(save))
                self.assertIn("~/.cache/go-build", paths(save))
                self.assertIn("~/go/pkg/mod", paths(save))
                self.assertIn("key: ${{ steps.go-cache.outputs.cache-primary-key }}", save)

    def test_only_a_push_to_main_saves(self) -> None:
        text = workflow()
        self.assertRegex(text, r"(?m)^  push:\n    branches: \[main\]$")
        # The plain action saves on pull requests too.
        self.assertNotIn("actions/cache@", text)
        saves = [
            step
            for step in re.split(r"^      - ", text, flags=re.MULTILINE)
            if step.startswith("uses: actions/cache/save@")
        ]
        self.assertTrue(saves)
        for save in saves:
            self.assertRegex(save, r"(?m)^        if: github\.event_name == 'push' && ")

    def test_each_job_has_its_own_key(self) -> None:
        for job, prefix in JOBS.items():
            with self.subTest(job=job):
                self.assertTrue(
                    key(only(job, "uses: actions/cache/restore@")[1]).startswith(f"{prefix}$")
                )

    def test_the_other_parts_of_the_go_tests_read_the_cache_of_the_first(self) -> None:
        _, written = only("go-test-packages", "uses: actions/cache/restore@")
        for job in READERS:
            with self.subTest(job=job):
                restored, restore = only(job, "uses: actions/cache/restore@")
                self.assertLess(restored, only(job, "uses: jdx/mise-action@")[0])
                self.assertEqual((key(restore), paths(restore)), (key(written), paths(written)))
                only(job, f"run: task check:{job}\n")
                self.assertFalse([s for s in steps(job) if "actions/cache/save@" in s])

    def test_results_of_the_go_tests_are_not_cached(self) -> None:
        taskfile = (ROOT / "Taskfile.yaml").read_text(encoding="utf-8")
        for job in GO_TESTS:
            with self.subTest(job=job):
                task = re.findall(
                    rf"^  check:{job}:\n((?:(?:    .*)?\n)+)", taskfile, re.MULTILINE
                )[0]
                commands = re.findall(r"go test .*", task)
                self.assertTrue(commands)
                for command in commands:
                    self.assertIn("-count=1", command)


if __name__ == "__main__":
    unittest.main()
