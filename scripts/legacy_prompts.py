# SPDX-License-Identifier: Elastic-2.0
"""Writes the hashes of the default prompts that releases of windkraft shipped.

Before the rules came from a skills repository, the default workflow held the text of each
step as a prompt. A stored workflow that still holds one of these texts is converted to the
skill of its step. The server finds the text by its SHA-256, so no copy of it stays in the
code or in the database.

The prompt of a step was built from the files in `internal/workflow/defaults/` of a ref:
the file of the step, then `common` and `suggestions` for a step that creates work or only
`common` for triage, then `conventions` for implement, review and security. Each file is
trimmed and the parts are joined by an empty line.

Usage:
    python scripts/legacy_prompts.py REF...

REF is a tag or a commit that still has the files. The tags `v*` are always read. The file
`internal/workflow/legacy_prompts.txt` is replaced. Run it once, with the commit before the
change that removed the files, and commit the result.
"""

from __future__ import annotations

import hashlib
import subprocess
import sys
from pathlib import Path

DEFAULTS = "internal/workflow/defaults"
OUTPUT = Path("internal/workflow/legacy_prompts.txt")

# What each step is built from after the file of the step.
SHARED = {
    "triage": ["common"],
    "research": ["common", "suggestions"],
    "plan": ["common", "suggestions"],
    "implement": ["common", "suggestions", "conventions"],
    "review": ["common", "suggestions", "conventions"],
    "security": ["common", "suggestions", "conventions"],
    "open_pr": ["common", "suggestions"],
}


def git(*args: str) -> str:
    return subprocess.run(["git", *args], check=True, capture_output=True, text=True).stdout


def prompt(parts: list[str]) -> str:
    """Joins trimmed parts the way the server did."""
    return "\n\n".join(part.strip() for part in parts).strip()


def prompts_at(ref: str) -> dict[str, str]:
    """Returns the default prompt of every step at a ref."""

    def read(name: str) -> str:
        return git("show", f"{ref}:{DEFAULTS}/{name}.md")

    return {
        key: prompt([read(key), *[read(extra) for extra in extras]])
        for key, extras in SHARED.items()
    }


def digest(text: str) -> str:
    return hashlib.sha256(text.strip().encode()).hexdigest()


def lines_for(refs: list[str]) -> list[str]:
    found: set[str] = set()
    for ref in refs:
        for key, text in prompts_at(ref).items():
            found.add(f"{key} {digest(text)}")
    return sorted(found)


def main(argv: list[str]) -> int:
    tags = git("tag", "--list", "v*").split()
    refs = sorted(set(tags) | set(argv))
    if not argv:
        print("usage: legacy_prompts.py REF...", file=sys.stderr)
        return 2
    header = [
        "# SHA-256 of the default prompt of each step, in the releases and before the change.",
        "# One line per prompt: the step key and the hash. Written by scripts/legacy_prompts.py.",
    ]
    OUTPUT.write_text("\n".join([*header, *lines_for(refs)]) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
