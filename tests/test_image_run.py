# SPDX-License-Identifier: Elastic-2.0
"""Tests of the pure parts of the image run check."""

import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import image_run  # noqa: E402


class FakeClock:
    def __init__(self) -> None:
        self.now = 0.0
        self.sleeps: list[float] = []

    def clock(self) -> float:
        return self.now

    def sleep(self, seconds: float) -> None:
        self.sleeps.append(seconds)
        self.now += seconds


class WaitUntilTest(unittest.TestCase):
    def test_returns_true_when_the_check_passes_later(self) -> None:
        fake = FakeClock()
        answers = iter([False, False, True])
        result = image_run.wait_until(lambda: next(answers), 10, 2, fake.clock, fake.sleep)
        self.assertTrue(result)
        self.assertEqual(fake.sleeps, [2, 2])

    def test_returns_false_after_the_timeout(self) -> None:
        fake = FakeClock()
        result = image_run.wait_until(lambda: False, 5, 2, fake.clock, fake.sleep)
        self.assertFalse(result)
        self.assertGreaterEqual(fake.now, 5)

    def test_checks_once_when_it_passes_at_once(self) -> None:
        fake = FakeClock()
        self.assertTrue(image_run.wait_until(lambda: True, 5, 2, fake.clock, fake.sleep))
        self.assertEqual(fake.sleeps, [])


class ComposeCommandTest(unittest.TestCase):
    def test_splits_the_command_and_adds_project_and_profile(self) -> None:
        self.assertEqual(
            image_run.compose_command("podman compose"),
            ["podman", "compose", "--project-name", image_run.PROJECT, "--profile", "app"],
        )


class MainTest(unittest.TestCase):
    def test_wrong_usage_returns_two(self) -> None:
        self.assertEqual(image_run.main(["image_run.py"]), 2)


if __name__ == "__main__":
    unittest.main()
