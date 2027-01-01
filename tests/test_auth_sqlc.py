# SPDX-License-Identifier: Elastic-2.0
"""Check that sqlc validates the sign-in verifier against the migrations."""

import os
import shutil
import subprocess
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

ROOT = Path(__file__).resolve().parents[1]


class AuthSQLCTest(unittest.TestCase):
    def test_missing_code_verifier_fails_compile(self) -> None:
        env = {k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "WINDKRAFT_"))}
        with TemporaryDirectory() as directory:
            root = Path(directory)
            shutil.copy(ROOT / "sqlc.yaml", root)
            for path in ("internal/db/migrations", "internal/db/queries"):
                shutil.copytree(ROOT / path, root / path)

            command = ["sqlc", "compile", "-f", str(root / "sqlc.yaml")]
            subprocess.run(command, cwd=ROOT, env=env, check=True)

            migration = root / "internal/db/migrations/00001_sign_in.sql"
            up, marker, down = migration.read_text(encoding="utf-8").partition("-- +goose Down")
            rename = "ALTER TABLE login_attempts RENAME COLUMN code_verifier TO renamed_verifier;"
            migration.write_text(f"{up}\n{rename}\n{marker}{down}", encoding="utf-8")

            result = subprocess.run(
                command, cwd=ROOT, env=env, capture_output=True, text=True, check=False
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertRegex(result.stderr, r'auth\.sql:.*column "code_verifier" does not exist')
