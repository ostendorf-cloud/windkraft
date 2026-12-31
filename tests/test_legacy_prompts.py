# SPDX-License-Identifier: Elastic-2.0
"""Check the historical default prompt hashes."""

import re
import unittest
from pathlib import Path

import clean_environment  # noqa: F401

PROMPTS = Path(__file__).resolve().parents[1] / "internal/workflow/legacy_prompts.txt"
STEPS = {"triage", "research", "plan", "implement", "review", "security", "open_pr"}


class CommittedFileTests(unittest.TestCase):
    def test_the_committed_file_has_only_known_steps_and_hashes(self) -> None:
        lines = [
            x for x in PROMPTS.read_text(encoding="utf-8").splitlines() if not x.startswith("#")
        ]
        self.assertTrue(lines)
        for line in lines:
            key, _, digest = line.partition(" ")
            self.assertIn(key, STEPS)
            self.assertRegex(digest, re.compile(r"^[0-9a-f]{64}$"))


if __name__ == "__main__":
    unittest.main()
