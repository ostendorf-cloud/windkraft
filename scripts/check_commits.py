# SPDX-License-Identifier: Elastic-2.0
"""Checks the commit messages of a range against the commit rules.

Usage:
    python scripts/check_commits.py <base> <head>
"""

from __future__ import annotations

import subprocess
import sys
from pathlib import Path

import commit_msg

ROOT = Path(__file__).resolve().parent.parent


def git(root: Path, *arguments: str) -> str:
    result = subprocess.run(
        ["git", *arguments], cwd=root, check=True, capture_output=True, text=True
    )
    return result.stdout


def check_range(root: Path, base: str, head: str) -> list[str]:
    """Returns one line per problem in the commits of base..head."""
    try:
        commits = git(root, "rev-list", "--no-merges", f"{base}..{head}").split()
    except subprocess.CalledProcessError as error:
        return [f"cannot read the range {base}..{head}: {error.stderr.strip()}"]
    problems = []
    for commit in commits:
        message = git(root, "log", "-1", "--format=%B", commit)
        for problem in commit_msg.check(message):
            problems.append(f"{commit[:12]}: {problem}")
    return problems


def main(argv: list[str]) -> int:
    if len(argv) != 3:
        print("usage: check_commits.py <base> <head>", file=sys.stderr)
        return 2
    problems = check_range(ROOT, argv[1], argv[2])
    for problem in problems:
        print(f"check commits: {problem}", file=sys.stderr)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
