# SPDX-License-Identifier: Elastic-2.0
"""Tests of the file set of the sqlc output folder, in a temporary directory."""

import contextlib
import io
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import check_sqlc_files  # noqa: E402


class SqlcFilesTest(unittest.TestCase):
    def setUp(self) -> None:
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        for name in (
            "internal/db/queries/tasks.sql",
            "internal/db/sqlcgen/db.go",
            "internal/db/sqlcgen/models.go",
            "internal/db/sqlcgen/tasks.sql.go",
        ):
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("x\n", encoding="utf-8")

    def test_only_the_files_of_sqlc_pass(self) -> None:
        self.assertEqual(check_sqlc_files.main(self.root), 0)

    def test_an_added_file_fails(self) -> None:
        for name in ("extra.go", "gone.sql.go"):
            with self.subTest(name):
                added = self.root / "internal/db/sqlcgen" / name
                added.write_text("package sqlcgen\n", encoding="utf-8")
                with contextlib.redirect_stderr(io.StringIO()) as errors:
                    self.assertEqual(check_sqlc_files.main(self.root), 1)
                self.assertIn(name, errors.getvalue())
                added.unlink()

    def test_a_folder_fails(self) -> None:
        (self.root / "internal/db/sqlcgen/sub").mkdir()
        self.assertEqual(check_sqlc_files.unexpected(self.root), ["internal/db/sqlcgen/sub"])


if __name__ == "__main__":
    unittest.main()
