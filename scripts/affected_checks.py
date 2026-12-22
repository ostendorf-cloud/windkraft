# SPDX-License-Identifier: Elastic-2.0
"""Lists the checks that a change can affect, for the first job of the check workflow.

Usage:
    python scripts/affected_checks.py --base <sha> --head <sha> --event <name>

The map from a check to the paths that affect it is in the files .github/affected-checks*.json:
an object whose keys are check names and whose values are lists of path globs. `**` matches
across directories, `*` within one. A glob that starts with `!` takes files out again, so
["**", "!docs/**"] means every file but those of docs. A key `always` lists paths that affect
every check, such as the Taskfile.

The result is a JSON list of check names, printed and, when GITHUB_OUTPUT is set, written as
`checks=<list>`. Every check runs on any event but a pull request, and when the changed files
cannot be read. Exits 1 when a map cannot be read, 2 for wrong usage.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from collections.abc import Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ALWAYS = "always"


class MapError(Exception):
    """A map file cannot be read."""


def glob_regex(pattern: str) -> re.Pattern[str]:
    """Returns the regular expression of a path glob."""
    out = []
    index = 0
    while index < len(pattern):
        if pattern.startswith("**/", index):
            out.append("(?:.*/)?")
            index += 3
        elif pattern.startswith("**", index):
            out.append(".*")
            index += 2
        elif pattern[index] == "*":
            out.append("[^/]*")
            index += 1
        elif pattern[index] == "?":
            out.append("[^/]")
            index += 1
        else:
            out.append(re.escape(pattern[index]))
            index += 1
    return re.compile("".join(out) + r"\Z")


def matches(path: str, patterns: Sequence[str]) -> bool:
    """True when a positive glob matches the path and no negative glob does."""
    positive = [glob_regex(p) for p in patterns if not p.startswith("!")]
    negative = [glob_regex(p[1:]) for p in patterns if p.startswith("!")]
    return any(r.match(path) for r in positive) and not any(r.match(path) for r in negative)


def load_map(root: Path) -> dict[str, list[str]]:
    """Merges every .github/affected-checks*.json. Entries of the same key are joined."""
    merged: dict[str, list[str]] = {}
    files = sorted((root / ".github").glob("affected-checks*.json"))
    if not files:
        raise MapError("no file .github/affected-checks*.json")
    for file in files:
        try:
            data = json.loads(file.read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError) as error:
            raise MapError(f"{file.name}: {error}") from error
        if not isinstance(data, dict) or not all(
            isinstance(v, list) and all(isinstance(p, str) for p in v) for v in data.values()
        ):
            raise MapError(f"{file.name}: must be an object of lists of strings")
        for key, patterns in data.items():
            merged.setdefault(key, []).extend(patterns)
    return merged


def affected(checks: Mapping[str, list[str]], changed: Sequence[str] | None) -> list[str]:
    """Returns the names of the affected checks, sorted. None for changed means all of them."""
    names = sorted(name for name in checks if name != ALWAYS)
    if changed is None:
        return names
    always = checks.get(ALWAYS, [])
    if any(matches(path, always) for path in changed):
        return names
    return [n for n in names if any(matches(path, checks[n]) for path in changed)]


def changed_files(root: Path, base: str, head: str) -> list[str] | None:
    """Returns the files that differ between base and head, or None when git cannot say.

    A moved file is listed with its old and its new path: its old place loses a file.
    """
    result = subprocess.run(
        ["git", "diff", "--no-renames", "--name-only", "-z", f"{base}...{head}"],
        cwd=root,
        capture_output=True,
        text=True,
    )
    if result.returncode != 0:
        return None
    return [path for path in result.stdout.split("\0") if path]


def main(argv: Sequence[str], root: Path = ROOT) -> int:
    parser = argparse.ArgumentParser(prog="affected_checks.py", exit_on_error=False)
    parser.add_argument("--base", default="")
    parser.add_argument("--head", default="HEAD")
    parser.add_argument("--event", default="pull_request")
    try:
        args = parser.parse_args(argv)
    except argparse.ArgumentError, SystemExit:
        return 2
    try:
        checks = load_map(root)
    except MapError as error:
        print(f"affected checks: {error}", file=sys.stderr)
        return 1
    changed = None
    if args.event == "pull_request" and args.base:
        changed = changed_files(root, args.base, args.head)
    names = affected(checks, changed)
    text = json.dumps(names)
    print(text)
    output = os.environ.get("GITHUB_OUTPUT")
    if output:
        with open(output, "a", encoding="utf-8") as handle:
            handle.write(f"checks={text}\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
