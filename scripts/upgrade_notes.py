# SPDX-License-Identifier: Elastic-2.0
"""Checks the upgrade notes and renders them for a release.

A note is one file in upgrade-notes/ that says what a person must do for one change. The format
is in upgrade-notes/README.md.

Usage:
    python scripts/upgrade_notes.py check <base> <head>
    python scripts/upgrade_notes.py render <tag>

"check" validates every note of head. A breaking change must add a note between the merge base of
base and head, and head. What counts as breaking follows release-me. The messages it reads depend
on where it runs: with PR_TITLE set it reads PR_TITLE and PR_BODY, which become the squash commit.
In a merge queue it reads each commit of the range, and a breaking commit must add a note itself.
Anywhere else it reads the commit messages of the range.

"render" prints the section of the release notes from the notes that exist at the tag and not at
the stable tag before it. It prints nothing when no note asks for an action. HEAD previews the next
release.
"""

from __future__ import annotations

import os
import re
import subprocess
import sys
from collections.abc import Mapping
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FOLDER = "upgrade-notes"
README = f"{FOLDER}/README.md"
# Stands at the start of the section, so a repeated publish finds it in the release.
MARKER = "<!-- after-the-upgrade -->"
TITLE = "## After the upgrade"

# The three patterns of release-me, internal/conventional/conventional.go.
BREAKING_SUBJECT = re.compile(r"^[a-z]+(\([^()]+\))?!:\s*.+$")
BREAKING_FOOTERS = ("BREAKING CHANGE:", "BREAKING-CHANGE:")
OVERRIDE_BLOCK = re.compile(r"^```release-me[ \t]*$\n(.*?)^```[ \t]*$", re.MULTILINE | re.DOTALL)

HEADING = re.compile(r"^### \S")
FIELDS = ("**Do:** ", "**Where:** ", "**Otherwise:** ")
NOTHING = "**Do:** Nothing."


@dataclass(frozen=True)
class Note:
    heading: str
    fields: tuple[str, ...]

    @property
    def asks_for_action(self) -> bool:
        return not self.fields[0].startswith(NOTHING)

    def text(self) -> str:
        return "\n".join((self.heading, *self.fields))


def git(root: Path, *arguments: str) -> str:
    result = subprocess.run(
        ["git", *arguments], cwd=root, check=True, capture_output=True, text=True, encoding="utf-8"
    )
    return result.stdout


def is_breaking(message: str) -> bool:
    """True when release-me reads the message, a subject and a body, as a breaking change."""
    subject, _, body = message.replace("\r\n", "\n").partition("\n")
    if BREAKING_SUBJECT.match(subject.strip()):
        return True
    if any(line.strip().startswith(BREAKING_FOOTERS) for line in body.split("\n")):
        return True
    block = OVERRIDE_BLOCK.search(body)
    return block is not None and any(
        BREAKING_SUBJECT.match(line.strip()) for line in block.group(1).split("\n")
    )


def parse_note(text: str) -> Note:
    """Returns the note of a file. Raises ValueError when the file does not have the format."""
    lines = [line.rstrip() for line in text.split("\n") if line.strip()]
    if not lines or not HEADING.match(lines[0]):
        raise ValueError("the first line must be `### <what changed>`")
    heading, *fields = lines
    if fields and fields[0].startswith(NOTHING):
        if len(fields) != 1 or not fields[0].removeprefix(NOTHING).strip():
            raise ValueError(f"after `{NOTHING}` comes the reason on the same line, and no more")
        return Note(heading, tuple(fields))
    if len(fields) != len(FIELDS) or any(
        not line.startswith(start) or not line.removeprefix(start).strip()
        for line, start in zip(fields, FIELDS, strict=False)
    ):
        names = ", ".join(f"`{start.strip()}`" for start in FIELDS)
        raise ValueError(f"after the heading come the lines {names}, or only `{NOTHING} <why>`")
    return Note(heading, tuple(fields))


def note_files(root: Path, ref: str) -> list[str]:
    """Returns the paths of the notes of a commit, sorted."""
    listing = git(root, "ls-tree", "-r", "--name-only", "-z", ref, "--", f"{FOLDER}/")
    return sorted(path for path in listing.split("\0") if path and path != README)


def read_note(root: Path, ref: str, path: str) -> Note:
    if not path.endswith(".md") or path.count("/") != 1:
        raise ValueError(f"a note is a file {FOLDER}/<slug>.md")
    return parse_note(git(root, "show", f"{ref}:{path}"))


def format_problems(root: Path, ref: str) -> list[str]:
    problems = []
    for path in note_files(root, ref):
        try:
            read_note(root, ref, path)
        except ValueError as error:
            problems.append(f"{path}: {error}")
    return problems


def adds_note(root: Path, base: str, head: str) -> bool:
    """True when head has a note that base does not. A changed or renamed note does not count."""
    added = git(
        root, "diff", "--find-renames", "--diff-filter=A", "--name-only", "-z", base, head, "--",
        f"{FOLDER}/",
    )  # fmt: skip
    return any(path and path != README for path in added.split("\0"))


def missing(what: str) -> str:
    return (
        f"{what} is a breaking change and adds no note. Add {FOLDER}/<slug>.md, the format is in "
        f"{README}"
    )


def commits(root: Path, base: str, head: str) -> list[tuple[str, str]]:
    """Returns the hash and the message of each commit of base..head, merges left out."""
    hashes = git(root, "rev-list", "--no-merges", f"{base}..{head}").split()
    return [(commit, git(root, "log", "-1", "--format=%B", commit)) for commit in hashes]


def check(root: Path, base: str, head: str, env: Mapping[str, str]) -> list[str]:
    """Returns one line per problem of the notes and of the change from base to head."""
    try:
        problems = format_problems(root, head)
        if env.get("GITHUB_EVENT_NAME") == "merge_group":
            for commit, message in commits(root, base, head):
                if is_breaking(message) and not adds_note(root, f"{commit}^", commit):
                    problems.append(missing(f"the commit {commit[:12]}"))
            return problems
        title = env.get("PR_TITLE", "")
        if title:
            what = "the pull request"
            breaking = is_breaking(f"{title}\n{env.get('PR_BODY', '')}")
        else:
            what = f"a commit of {base}..{head}"
            breaking = any(is_breaking(message) for _, message in commits(root, base, head))
        if breaking and not adds_note(root, git(root, "merge-base", base, head).strip(), head):
            problems.append(missing(what))
        return problems
    except subprocess.CalledProcessError as error:
        return [f"cannot read the range {base}..{head}: {error.stderr.strip()}"]


def previous_tag(root: Path, ref: str) -> str | None:
    """Returns the last stable tag before ref, or None for the first release.

    The preview of HEAD counts a tag on HEAD itself: what it holds is released.
    """
    start = ref if ref == "HEAD" else f"{ref}^"
    git(root, "rev-parse", "--verify", f"{start}^{{commit}}")
    try:
        return git(
            root, "describe", "--tags", "--abbrev=0", "--match", "v*", "--exclude", "*-*", start
        ).strip()
    except subprocess.CalledProcessError:
        # A shallow checkout lacks the tags of its past. Every note would look new.
        if git(root, "rev-parse", "--is-shallow-repository").strip() == "true":
            raise
        return None


def render(root: Path, ref: str) -> str:
    """Returns the section of the release notes for ref, or "" when no note asks for an action."""
    previous = previous_tag(root, ref)
    released = set(note_files(root, previous)) if previous else set()
    notes = [read_note(root, ref, path) for path in note_files(root, ref) if path not in released]
    texts = [note.text() for note in notes if note.asks_for_action]
    if not texts:
        return ""
    return "\n\n".join((MARKER, TITLE, *texts)) + "\n"


def main(argv: list[str]) -> int:
    if len(argv) == 4 and argv[1] == "check":
        problems = check(ROOT, argv[2], argv[3], os.environ)
        for problem in problems:
            print(f"check upgrade notes: {problem}", file=sys.stderr)
        return 1 if problems else 0
    if len(argv) == 3 and argv[1] == "render":
        try:
            print(render(ROOT, argv[2]), end="")
        except (ValueError, subprocess.CalledProcessError) as error:
            print(f"upgrade notes: {error}", file=sys.stderr)
            return 1
        return 0
    print("usage: upgrade_notes.py check <base> <head> | render <tag>", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
