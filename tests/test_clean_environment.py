# SPDX-License-Identifier: Elastic-2.0
"""Runs the tests that use git as a Git hook would, on a throwaway repository."""

import os
import subprocess
import sys
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import clean_environment  # noqa: F401

ROOT = Path(__file__).resolve().parent.parent


def git(root: Path, *arguments: str) -> str:
    done = subprocess.run(["git", *arguments], cwd=root, check=True, capture_output=True, text=True)
    return done.stdout.strip()


def problems_of(name: str) -> list[str]:
    """What the test file does to the repository of the hook that starts it."""
    with tempfile.TemporaryDirectory() as directory:
        repository = Path(directory)
        git(repository, "init", "--quiet")
        config = repository / ".git" / "config"
        index = repository / ".git" / "index"
        before = config.read_bytes()
        environment = {
            **os.environ,
            "GIT_DIR": str(repository / ".git"),
            "GIT_INDEX_FILE": str(index),
        }
        run = subprocess.run(
            [sys.executable, "-m", "unittest", "discover", "-s", "tests", "-p", name],
            cwd=ROOT,
            env=environment,
            capture_output=True,
            text=True,
        )
        problems = []
        if run.returncode != 0:
            problems.append(f"the run failed:\n{run.stderr[-2000:]}")
        # The index first: git commands below must not be the ones that write it.
        if index.exists():
            problems.append("it wrote the index")
        if config.read_bytes() != before:
            problems.append("it changed the config")
        if git(repository, "rev-list", "--all", "--count") != "0":
            problems.append("it added a commit")
        return problems


class SurroundingRepository(unittest.TestCase):
    def test_tests_that_use_git_leave_it_alone(self) -> None:
        names = sorted(
            path.name
            for path in (ROOT / "tests").glob("test_*.py")
            if path.name != Path(__file__).name and '"git"' in path.read_text(encoding="utf-8")
        )
        self.assertIn("test_check_commits.py", names)
        with ThreadPoolExecutor(max_workers=4) as pool:
            for name, problems in zip(names, pool.map(problems_of, names), strict=True):
                with self.subTest(name):
                    self.assertEqual(problems, [])


if __name__ == "__main__":
    unittest.main()
