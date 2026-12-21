# SPDX-License-Identifier: Elastic-2.0
"""Tests of the fixture recorder: nothing of a token or an e-mail address reaches a fixture."""

import json
import os
import stat
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import record_agent_fixtures as recorder  # noqa: E402

SECRETS = [
    b"sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789",
    b"ghp_abcdefghijklmnopqrstuvwxyz0123456789",
    b"AIzaSyA-abcdefghijklmnopqrstuvwxyz01234",
    b"ya29.a0AbcdefghijklmnopqrstuvwxyZ0123456789",
    b"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijklmnop",
    b"token: abcdefghijklmnopqrstuvwxyz0123456789",
]


class SanitizeTest(unittest.TestCase):
    def test_removes_every_kind_of_secret(self):
        for secret in SECRETS:
            with self.subTest(secret=secret[:12]):
                out = recorder.sanitize(b"before " + secret + b" after")
                self.assertNotIn(secret, out)
                self.assertNotIn(secret.split(b" ")[-1], out)
                self.assertEqual(recorder.leftovers(out), [])

    def test_removes_an_email_address(self):
        out = recorder.sanitize(b"Signed in as jane.doe+work@corp.example.org (Pro)")
        self.assertNotIn(b"jane", out)
        self.assertNotIn(b"corp.example.org", out)
        self.assertIn(b"user@example.com", out)
        self.assertEqual(recorder.leftovers(out), [])

    def test_removes_the_query_of_a_login_url_and_keeps_the_address(self):
        url = b"Open https://accounts.example.com/o/oauth2/auth?state=abc&code_challenge=xyz\x1b[0m"
        out = recorder.sanitize(url)
        self.assertIn(b"https://accounts.example.com/o/oauth2/auth?<query>", out)
        self.assertNotIn(b"code_challenge", out)

    def test_replaces_the_home_directory(self):
        out = recorder.sanitize(b"/var/lib/someone/.codex/auth.json", home="/var/lib/someone")
        self.assertEqual(out, b"/home/user/.codex/auth.json")

    def test_keeps_the_screen_text_and_the_escape_codes(self):
        screen = b"\x1b[2;3H>_ \x1b[1mOpenAI Codex\x1b[22m (v0.179.0)\r\nAsk Codex to do anything"
        self.assertEqual(recorder.sanitize(screen), screen)


class LeftoversTest(unittest.TestCase):
    def test_finds_what_the_sanitizer_missed(self):
        self.assertEqual(recorder.leftovers(b"mail a@b.co"), ["e-mail address"])
        self.assertEqual(recorder.leftovers(b"key sk-abcdefghijklmnopqrstuvwxyz"), ["token"])

    def test_accepts_the_placeholder(self):
        self.assertEqual(recorder.leftovers(b"user@example.com"), [])


def fake_program(directory: Path, name: str, body: str) -> None:
    path = directory / name
    path.write_text("#!/bin/sh\n" + body, encoding="utf-8")
    path.chmod(path.stat().st_mode | stat.S_IXUSR)


class RecordTest(unittest.TestCase):
    def test_a_recorded_case_holds_no_token_and_no_email(self):
        with tempfile.TemporaryDirectory() as tmp:
            bin_dir = Path(tmp, "bin")
            bin_dir.mkdir()
            fake_program(
                bin_dir,
                "codex",
                'if [ "$1" = "--version" ]; then echo "codex-cli 9.9.9"; exit 0; fi\n'
                'echo "Signed in as jane@corp.example.org"\n'
                'echo "Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789"\n'
                'echo "HOME is $HOME"\n',
            )
            out_dir = Path(tmp, "out")
            env = dict(os.environ, PATH=f"{bin_dir}{os.pathsep}{os.environ['PATH']}")
            with mock.patch.dict(os.environ, env, clear=True):
                path = recorder.record(
                    recorder.AGENTS["codex"], "signed-out", False, out_dir, assume_yes=True
                )
            data = path.read_bytes()
            self.assertIn(b"Signed in as user@example.com", data)
            self.assertNotIn(b"jane", data)
            self.assertNotIn(b"abcdefghijklmnop", data)
            self.assertNotIn(b"windkraft-fixture-", data)
            self.assertEqual(recorder.leftovers(data), [])
            meta = json.loads(path.with_suffix(".json").read_text(encoding="utf-8"))
            self.assertEqual(meta["agent"], "codex")
            self.assertEqual(meta["version"], "codex-cli 9.9.9")
            self.assertEqual(meta["home"], "empty")

    def test_a_guided_case_needs_a_signed_in_host(self):
        with self.assertRaises(SystemExit) as raised:
            recorder.record(recorder.AGENTS["codex"], "quota-end", False, Path("unused"), True)
        self.assertIn("--signed-in", str(raised.exception))


class CommittedFixturesTest(unittest.TestCase):
    def test_no_committed_fixture_holds_a_token_or_an_email_address(self):
        files = sorted(recorder.TESTDATA.glob("*/*.bin"))
        for file in files:
            with self.subTest(file=file.name):
                self.assertEqual(recorder.leftovers(file.read_bytes()), [], str(file))


if __name__ == "__main__":
    unittest.main()
