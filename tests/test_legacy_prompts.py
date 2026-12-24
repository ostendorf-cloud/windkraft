# SPDX-License-Identifier: Elastic-2.0
"""Tests of the script that writes the hashes of the legacy default prompts."""

import hashlib
import os
import re
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import clean_environment  # noqa: E402, F401
import legacy_prompts  # noqa: E402

FILES = {
    name: f"text of {name}\n"
    for name in (
        "triage",
        "research",
        "plan",
        "implement",
        "review",
        "security",
        "open_pr",
        "common",
        "suggestions",
        "conventions",
    )
}


def run(*args: str, cwd: Path) -> None:
    subprocess.run(["git", *args], cwd=cwd, check=True, capture_output=True)


class Repository:
    """A repository with the default files, switched into as the working directory."""

    def __enter__(self) -> Path:
        self.dir = tempfile.TemporaryDirectory()
        self.root = Path(self.dir.name)
        run("init", "--quiet", cwd=self.root)
        run("config", "user.email", "a@example.com", cwd=self.root)
        run("config", "user.name", "a", cwd=self.root)
        run("config", "commit.gpgsign", "false", cwd=self.root)
        run("config", "tag.gpgsign", "false", cwd=self.root)
        folder = self.root / legacy_prompts.DEFAULTS
        folder.mkdir(parents=True)
        for name, text in FILES.items():
            (folder / f"{name}.md").write_text(text)
        run("add", ".", cwd=self.root)
        run("commit", "--quiet", "-m", "defaults", cwd=self.root)
        self.before = Path.cwd()
        os.chdir(self.root)
        return self.root

    def __exit__(self, *exc: object) -> None:
        os.chdir(self.before)
        self.dir.cleanup()


class PromptTests(unittest.TestCase):
    def test_a_prompt_joins_trimmed_parts_with_an_empty_line(self) -> None:
        self.assertEqual(legacy_prompts.prompt(["a\n", "\n b "]), "a\n\nb")

    def test_digest_ignores_the_white_space_around_the_text(self) -> None:
        self.assertEqual(legacy_prompts.digest(" x\n"), hashlib.sha256(b"x").hexdigest())

    def test_each_step_is_built_from_its_file_and_the_shared_files(self) -> None:
        with Repository():
            found = legacy_prompts.prompts_at("HEAD")
        self.assertEqual(set(found), set(legacy_prompts.SHARED))
        self.assertEqual(found["triage"], "text of triage\n\ntext of common")
        self.assertEqual(
            found["implement"],
            "text of implement\n\ntext of common\n\ntext of suggestions\n\ntext of conventions",
        )

    def test_the_output_has_one_sorted_line_for_each_prompt(self) -> None:
        with Repository():
            lines = legacy_prompts.lines_for(["HEAD", "HEAD"])
        self.assertEqual(len(lines), len(legacy_prompts.SHARED))
        self.assertEqual(lines, sorted(lines))

    def test_main_writes_the_file_and_needs_a_ref(self) -> None:
        with Repository() as root:
            self.assertEqual(legacy_prompts.main([]), 2)
            self.assertEqual(legacy_prompts.main(["HEAD"]), 0)
            lines = (root / legacy_prompts.OUTPUT).read_text().splitlines()
        self.assertTrue(lines[0].startswith("# "))
        self.assertEqual(
            len([line for line in lines if not line.startswith("#")]), len(legacy_prompts.SHARED)
        )


class CommittedFileTests(unittest.TestCase):
    def test_the_committed_file_has_only_known_steps_and_hashes(self) -> None:
        lines = [
            x
            for x in (ROOT / legacy_prompts.OUTPUT).read_text().splitlines()
            if not x.startswith("#")
        ]
        self.assertTrue(lines)
        for line in lines:
            key, _, digest = line.partition(" ")
            self.assertIn(key, legacy_prompts.SHARED)
            self.assertRegex(digest, re.compile(r"^[0-9a-f]{64}$"))


if __name__ == "__main__":
    unittest.main()
