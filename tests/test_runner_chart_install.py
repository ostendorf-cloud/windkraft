# SPDX-License-Identifier: Elastic-2.0
"""Tests of the install check of the runner chart, with every command replaced."""

import sys
import unittest
from collections.abc import Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import runner_chart_install as check  # noqa: E402


class Cluster:
    """Records commands and answers like a cluster where everything holds. `wrong` maps a part of
    a command to the answer it gives instead."""

    def __init__(self, wrong: dict[str, str] | None = None) -> None:
        self.commands: list[str] = []
        self.wrong = wrong or {}

    def __call__(self, command: Sequence[str]) -> int:
        self.commands.append(" ".join(command))
        return 0

    def capture(self, command: Sequence[str]) -> tuple[int, str]:
        line = " ".join(command)
        self.commands.append(line)
        for part, answer in self.wrong.items():
            if part in line:
                return 0, answer
        if "k3s.yaml" in line:
            return 0, "server: https://127.0.0.1:6443"
        if "logs" in command:
            return 0, '{"msg":"already installed"}'
        for host, _ in (*check.BLOCKED, ("github.com", 443)):
            if f"getent hosts {host} " in line:
                open_ = host == "github.com" or "control-" in line
                return 0, f"{host} {'open' if open_ else 'blocked'}\n"
        for part, answer in (
            ("windkraft-runner check", "found agent type codex\n"),
            ("agents/bin/claude", "gone"),
            ("git verify-commit", "signed"),
            ("%{http_code}", "200"),
            ("serviceaccount", "none"),
            ("is writable", "read-only"),
            ("PRIVATE KEY", "none"),
            ("cat", "kept"),
        ):
            if part in line:
                return 0, answer
        return 0, ""

    def go(self) -> int:
        return check.run_install(
            "docker", "c1", "/tmp/x", 40000, self, self.capture, lambda *_: None, lambda _: None
        )


class RunTest(unittest.TestCase):
    def test_runs_every_step_and_removes_the_cluster(self) -> None:
        cluster = Cluster()
        self.assertEqual(cluster.go(), 0)
        self.assertEqual(cluster.commands[-1], "docker rm --force --volumes c1")

    def test_a_pull_that_fails_once_is_tried_again(self) -> None:
        class Limited(Cluster):
            def __call__(self, command: Sequence[str]) -> int:
                first = not self.commands
                super().__call__(command)
                return 1 if first else 0

        cluster = Limited()
        self.assertEqual(cluster.go(), 0)
        self.assertIn(" pull ", cluster.commands[0])
        self.assertEqual(cluster.commands[0], cluster.commands[1])

    def test_the_namespace_is_restricted_before_the_install(self) -> None:
        cluster = Cluster()
        cluster.go()
        label = next(i for i, c in enumerate(cluster.commands) if "enforce=restricted" in c)
        install = next(i for i, c in enumerate(cluster.commands) if c.startswith("helm install"))
        self.assertLess(label, install)
        self.assertIn("codexEnabled=true", cluster.commands[install])
        self.assertIn("antigravityEnabled=true", cluster.commands[install])

    def test_upgrades_with_claude_code_off_after_the_other_checks(self) -> None:
        cluster = Cluster()
        cluster.go()
        upgrade = next(i for i, c in enumerate(cluster.commands) if c.startswith("helm upgrade"))
        second = next(i for i, c in enumerate(cluster.commands) if "--container prepare" in c)
        self.assertLess(second, upgrade)
        self.assertIn("claudeEnabled=false", cluster.commands[upgrade])
        self.assertIn("codexEnabled=true", cluster.commands[upgrade])

    def test_each_promise_that_does_not_hold_fails_the_check(self) -> None:
        wrong = {
            "an open cluster API": {"getent hosts kubernetes.default.svc": "kubernetes open"},
            "a name that does not resolve": {
                "getent hosts other.": f"{check.BLOCKED[1][0]} does not resolve"
            },
            "no way out": {"%{http_code}": "000"},
            "a mounted token": {"serviceaccount": ""},
            "writable programs": {"is writable": "/probe is writable"},
            "a login on the volume": {"PRIVATE KEY": "found"},
            "a lost home": {'cat "$HOME/marker"': ""},
            "a second download": {"logs": "already installed downloading"},
            "a kept Claude Code": {"agents/bin/claude": ""},
            "an offered Claude Code": {
                "windkraft-runner check": "found agent type claude\nfound agent type codex"
            },
            "no agent type": {"windkraft-runner check": "error: no agent"},
        }
        for name, answers in wrong.items():
            with self.subTest(name):
                cluster = Cluster(answers)
                self.assertEqual(cluster.go(), 1)
                self.assertEqual(cluster.commands[-1], "docker rm --force --volumes c1")


class MainTest(unittest.TestCase):
    def test_wrong_usage_returns_two(self) -> None:
        self.assertEqual(check.main(["runner_chart_install.py"]), 2)


if __name__ == "__main__":
    unittest.main()
