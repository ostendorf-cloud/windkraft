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


class FakeCli:
    """Answers like the command windkraft."""

    def __init__(self, broken: str = "") -> None:
        self.broken = broken
        self.calls: list[tuple[list[str], dict[str, str]]] = []

    def __call__(self, command: Sequence[str], env: Mapping[str, str]) -> tuple[int, str]:
        self.calls.append((list(command), dict(env)))
        args = list(command[1:])
        if args in (["--version"], ["version"]):
            if self.broken == "version":
                return 0, "windkraft-runner " + smoke.VERSION + " (unknown)\n"
            return 0, "windkraft " + smoke.VERSION + " (unknown)\n"
        if args == ["--help"]:
            return 0, "Commands: projects tasks\n --token-file"
        if self.broken == "exit":
            return 1, "error: no server configured"
        return 2, "error: no server configured: set WINDKRAFT_SERVER"


class SmokeCliTest(unittest.TestCase):
    def test_a_command_that_behaves_has_no_problem(self) -> None:
        self.assertEqual(smoke.smoke_cli(FakeCli(), "windkraft", {}), [])

    def test_a_wrong_version_is_reported_twice(self) -> None:
        problems = smoke.smoke_cli(FakeCli(broken="version"), "windkraft", {})
        self.assertEqual(len(problems), 2)
        self.assertTrue(all("version" in p for p in problems))

    def test_a_wrong_exit_code_for_a_missing_configuration_is_reported(self) -> None:
        problems = smoke.smoke_cli(FakeCli(broken="exit"), "windkraft", {})
        self.assertEqual(len(problems), 1)
        self.assertIn("without a configuration", problems[0])

    def test_the_settings_of_the_host_do_not_reach_the_command(self) -> None:
        fake = FakeCli()
        base = {"WINDKRAFT_SERVER": "https://host.example", "WINDKRAFT_TOKEN": "x", "PATH": "/bin"}
        base.update(WINDKRAFT_RUNNER_NO_CONFIG="x", WINDKRAFT_NO_CONFIG="x")
        self.assertEqual(smoke.smoke_cli(fake, "windkraft", base), [])
        clean = {"PATH": "/bin"}
        self.assertEqual(
            fake.calls,
            [
                (["windkraft", "--version"], clean),
                (["windkraft", "version"], clean),
                (["windkraft", "--help"], clean),
                (["windkraft", "projects", "list"], {**clean, "WINDKRAFT_NO_CONFIG": "1"}),
            ],
        )

    def test_the_build_command_names_the_package(self) -> None:
        self.assertEqual(smoke.build_command("out")[-1], "./cmd/runner")
        self.assertEqual(smoke.build_command("out", "./cmd/windkraft")[-1], "./cmd/windkraft")


if __name__ == "__main__":
    unittest.main()
