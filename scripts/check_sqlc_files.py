# SPDX-License-Identifier: Elastic-2.0
"""Fails when internal/db/sqlcgen holds a file that sqlc does not write.

`sqlc diff` compares the files sqlc writes and says nothing about a file added next to
them. The folder is marked windkraft-generated in .gitattributes, so a review is not
repeated when only its files changed. That holds only while every file in it is compared
with the output of the generator: this script closes the gap of added files.

sqlc writes db.go, models.go and one <name>.sql.go for each query file <name>.sql.
It exits 0 when the folder holds nothing else and 1 when it does.
"""

from __future__ import annotations

import sys
from pathlib import Path

QUERIES = Path("internal/db/queries")
GENERATED = Path("internal/db/sqlcgen")


def unexpected(root: Path) -> list[str]:
    """Returns the entries of the generated folder that sqlc does not write."""
    expected = {"db.go", "models.go"}
    expected.update(f"{query.name}.go" for query in (root / QUERIES).glob("*.sql"))
    return sorted(
        (GENERATED / entry.name).as_posix()
        for entry in (root / GENERATED).iterdir()
        if entry.name not in expected or entry.is_symlink() or not entry.is_file()
    )


def main(root: Path | None = None) -> int:
    base = Path(__file__).resolve().parent.parent if root is None else root
    found = unexpected(base)
    for path in found:
        print(f"{path}: sqlc does not write this file. Move it out of the folder.", file=sys.stderr)
    return 1 if found else 0


if __name__ == "__main__":
    sys.exit(main())
