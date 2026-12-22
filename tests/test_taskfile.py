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


if __name__ == "__main__":
    unittest.main()
