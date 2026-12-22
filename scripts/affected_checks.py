# SPDX-License-Identifier: Elastic-2.0
"""Lists the checks that a change can affect, for the first job of the check workflow.

Usage:
    python scripts/affected_checks.py --base <sha> --head <sha> --event <name>
        [--repository <owner/name>] [--head-ref <branch>] [--head-repository <owner/name>]

The map from a check to the paths that affect it is in the files .github/affected-checks*.json:
an object whose keys are check names and whose values are lists of path globs. `**` matches
across directories, `*` within one. A glob that starts with `!` takes files out again, so
["**", "!docs/**"] means every file but those of docs. A key `always` lists paths that affect
every check, such as the Taskfile.

The result is a JSON list of check names, printed and, when GITHUB_OUTPUT is set, written as
`checks=<list>`. A pull request lists the checks its changed files can affect, or every check when
they cannot be read. The release pull request lists every check too: its branch is that of
release-me, release-me/main, and lies in the repository itself, not in a fork.
Every other event lists every check, with one exception: a push with
--repository leaves out each macOS check whose job succeeded in the merge queue run of the head
commit. The script asks GitHub through `gh`, and on any doubt the check stays. Exits 1
when a map cannot be read, 2 for wrong usage.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from collections.abc import Callable, Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
ALWAYS = "always"
# The checks that a push may leave out. The organization has few macOS machines.
QUEUE_PROVEN = ("go-test-macos", "runner-smoke-macos")
WORKFLOW = "check.yaml"
GH_TIMEOUT = 30
# The branch of the release pull request, which release-me opens.
RELEASE_BRANCH = "release-me/main"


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


def gh_api(arguments: Sequence[str]) -> str:
    """Returns the answer of `gh api`. Raises OSError or subprocess.SubprocessError."""
    result = subprocess.run(
        ["gh", "api", *arguments],
        capture_output=True,
        text=True,
        check=True,
        timeout=GH_TIMEOUT,
    )
    return result.stdout


def queue_successes(
    repository: str, head: str, api: Callable[[Sequence[str]], str]
) -> dict[str, int]:
    """Returns the checks of QUEUE_PROVEN that succeeded in the merge queue for the commit.

    The value is the id of the run with the successful job. Only the jobs count: the run can
    still be going when the queue merges. Raises when GitHub cannot be asked or the answer is
    not the expected one.
    """
    path = f"repos/{repository}/actions"
    query = f"head_sha={head}&event=merge_group"
    answer = json.loads(api([f"{path}/workflows/{WORKFLOW}/runs?{query}"]))
    runs = [run["id"] for run in answer["workflow_runs"]]
    if not runs:
        raise LookupError(f"no merge queue run of {head}")
    passed: dict[str, int] = {}
    for run in runs:
        jobs = f"{path}/runs/{run}/jobs?per_page=100"
        for page in json.loads(api(["--paginate", "--slurp", jobs])):
            for job in page["jobs"]:
                if job["name"] in QUEUE_PROVEN and job["conclusion"] == "success":
                    passed[job["name"]] = run
    return passed


def without_queue_successes(
    names: list[str], repository: str, head: str, api: Callable[[Sequence[str]], str]
) -> list[str]:
    """Returns the names without the macOS checks that the merge queue passed for the commit."""
    try:
        passed = queue_successes(repository, head, api)
    except (
        OSError,
        subprocess.SubprocessError,
        ValueError,
        LookupError,
        TypeError,
    ) as error:
        # The stderr of a timeout is bytes. The text of that error names the timeout.
        stderr = getattr(error, "stderr", None)
        detail = stderr if isinstance(stderr, str) and stderr.strip() else str(error)
        reason = " ".join(detail.split())
        print(f"affected checks: every check runs: {reason}", file=sys.stderr)
        return names
    for name, run in passed.items():
        print(f"affected checks: {name} left out, it passed in run {run}", file=sys.stderr)
    missing = [name for name in QUEUE_PROVEN if name not in passed]
    if missing:
        print(
            f"affected checks: {', '.join(missing)} runs: no successful job in the merge queue",
            file=sys.stderr,
        )
    return [name for name in names if name not in passed]


def is_release_pull_request(
    event: str, head_ref: str, head_repository: str, repository: str
) -> bool:
    """True for a pull request from the branch of release-me in this repository, not a fork."""
    return (
        event == "pull_request"
        and head_ref == RELEASE_BRANCH
        and head_repository != ""
        and head_repository == repository
    )


def main(
    argv: Sequence[str], root: Path = ROOT, api: Callable[[Sequence[str]], str] = gh_api
) -> int:
    parser = argparse.ArgumentParser(prog="affected_checks.py", exit_on_error=False)
    parser.add_argument("--base", default="")
    parser.add_argument("--head", default="HEAD")
    parser.add_argument("--event", default="pull_request")
    parser.add_argument("--repository", default="")
    parser.add_argument("--head-ref", default="")
    parser.add_argument("--head-repository", default="")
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
    if is_release_pull_request(args.event, args.head_ref, args.head_repository, args.repository):
        print("affected checks: every check runs: the release pull request", file=sys.stderr)
    elif args.event == "pull_request" and args.base:
        changed = changed_files(root, args.base, args.head)
    names = affected(checks, changed)
    if args.event == "push" and args.repository:
        names = without_queue_successes(names, args.repository, args.head, api)
    text = json.dumps(names)
    print(text)
    output = os.environ.get("GITHUB_OUTPUT")
    if output:
        with open(output, "a", encoding="utf-8") as handle:
            handle.write(f"checks={text}\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
