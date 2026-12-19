# SPDX-License-Identifier: Elastic-2.0
"""Tests of the runner smoke check, with the binary replaced."""

import sys
import unittest
from collections.abc import Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import check_runner_smoke as smoke  # noqa: E402


class FakeBinary:
    """Answers like the runner and records the environments it was started with."""

    def __init__(self, windows: bool = False, broken: str = "") -> None:
        self.windows = windows
        self.broken = broken
        self.environments: list[Mapping[str, str]] = []

    def __call__(self, command: Sequence[str], env: Mapping[str, str]) -> tuple[int, str]:
        self.environments.append(env)
        args = list(command[1:])
        if args in (["--version"], ["version"]):
            if self.broken == "version" and args == ["version"]:
                return 0, "windkraft-runner " + smoke.VERSION + "\n"
            return 0, "windkraft-runner " + smoke.VERSION + " (unknown)\n"
        if args == ["--help"]:
            return 0, "Commands: run check\n --server"
        if env.get("WINDKRAFT_RUNNER_SERVER") and self.windows:
            return 1, "error: the runner cannot run agent sessions on Windows"
        return 1, "error: server URL is required"


class SmokeTest(unittest.TestCase):
    def test_a_runner_that_behaves_has_no_problem(self) -> None:
        self.assertEqual(smoke.smoke(FakeBinary(), "runner", {}, False), [])

    def test_the_windows_run_is_checked_on_windows_only(self) -> None:
        self.assertEqual(smoke.smoke(FakeBinary(windows=True), "runner", {}, True), [])
        problems = smoke.smoke(FakeBinary(windows=False), "runner", {}, True)
        self.assertEqual(len(problems), 1)
        self.assertIn("run on Windows", problems[0])

    def test_a_wrong_version_is_reported(self) -> None:
        problems = smoke.smoke(FakeBinary(broken="version"), "runner", {}, False)
        self.assertEqual(len(problems), 1)
        self.assertTrue(problems[0].startswith("version:"))

    def test_the_settings_of_the_host_do_not_reach_the_runner(self) -> None:
        fake = FakeBinary()
        base = {"WINDKRAFT_RUNNER_SERVER": "https://host.example", "PATH": "/bin"}
        smoke.smoke(fake, "runner", base, False)
        for env in fake.environments:
            self.assertNotIn("WINDKRAFT_RUNNER_SERVER", env)
            self.assertEqual(env["PATH"], "/bin")


if __name__ == "__main__":
    unittest.main()
