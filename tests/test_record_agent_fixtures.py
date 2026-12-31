# SPDX-License-Identifier: Elastic-2.0
"""Tests of the fixture recorder: nothing of a token or an e-mail address reaches a fixture."""

import io
import json
import os
import shutil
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
    def test_removes_every_kind_of_secret(self) -> None:
        for secret in SECRETS:
            with self.subTest(secret=secret[:12]):
                out = recorder.sanitize(b"before " + secret + b" after")
                self.assertNotIn(secret, out)
                self.assertNotIn(secret.split(b" ")[-1], out)
                self.assertEqual(recorder.leftovers(out), [])

    def test_removes_an_email_address(self) -> None:
        out = recorder.sanitize(b"Signed in as jane.doe+work@corp.example.org (Pro)")
        self.assertNotIn(b"jane", out)
        self.assertNotIn(b"corp.example.org", out)
        self.assertIn(b"user@example.com", out)
        self.assertEqual(recorder.leftovers(out), [])

    def test_removes_the_query_of_a_login_url_and_keeps_the_address(self) -> None:
        url = b"Open https://accounts.example.com/o/oauth2/auth?state=abc&code_challenge=xyz\x1b[0m"
        out = recorder.sanitize(url)
        self.assertIn(b"https://accounts.example.com/o/oauth2/auth?<query>", out)
        self.assertNotIn(b"code_challenge", out)

    def test_replaces_the_home_directory(self) -> None:
        out = recorder.sanitize(b"/var/lib/someone/.codex/auth.json", home="/var/lib/someone")
        self.assertEqual(out, b"/home/user/.codex/auth.json")

    def test_keeps_the_screen_text_and_the_escape_codes(self) -> None:
        screen = b"\x1b[2;3H>_ \x1b[1mOpenAI Codex\x1b[22m (v0.179.0)\r\nAsk Codex to do anything"
        self.assertEqual(recorder.sanitize(screen), screen)


class LeftoversTest(unittest.TestCase):
    def test_finds_what_the_sanitizer_missed(self) -> None:
        self.assertEqual(recorder.leftovers(b"mail a@b.co"), ["e-mail address"])
        self.assertEqual(recorder.leftovers(b"key sk-abcdefghijklmnopqrstuvwxyz"), ["token"])

    def test_accepts_the_placeholder(self) -> None:
        self.assertEqual(recorder.leftovers(b"user@example.com"), [])


def fake_program(directory: Path, name: str, body: str) -> None:
    path = directory / name
    path.write_text("#!/bin/sh\n" + body, encoding="utf-8")
    path.chmod(path.stat().st_mode | stat.S_IXUSR)


class RecordTest(unittest.TestCase):
    def test_a_recorded_case_holds_no_token_and_no_email(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            bin_dir = Path(tmp, "bin")
            bin_dir.mkdir()
            fake_program(
                bin_dir,
                "claude",
                'if [ "$1" = "--version" ]; then echo "9.9.9 (Claude Code)"; exit 0; fi\n'
                'echo "Signed in as jane@corp.example.org"\n'
                'echo "Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789"\n'
                'echo "HOME is $HOME"\n',
            )
            out_dir = Path(tmp, "out")
            env = dict(os.environ, PATH=f"{bin_dir}{os.pathsep}{os.environ['PATH']}")
            with mock.patch.dict(os.environ, env, clear=True):
                [path] = recorder.record(
                    recorder.AGENTS["claude"], "signed-out", False, out_dir, assume_yes=True
                )
            data = path.read_bytes()
            self.assertIn(b"Signed in as user@example.com", data)
            self.assertNotIn(b"jane", data)
            self.assertNotIn(b"abcdefghijklmnop", data)
            self.assertNotIn(b"windkraft-fixture-", data)
            self.assertEqual(recorder.leftovers(data), [])
            meta = json.loads(path.with_suffix(".json").read_text(encoding="utf-8"))
            self.assertEqual(meta["agent"], "claude")
            self.assertEqual(meta["version"], "9.9.9 (Claude Code)")
            self.assertEqual(meta["home"], "empty")

    def test_every_start_of_agy_turns_its_self_update_off(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            bin_dir = Path(tmp, "bin")
            bin_dir.mkdir()
            fake_program(
                bin_dir,
                "agy",
                'if [ "$1" = "--version" ]; then echo "$AGY_CLI_DISABLE_AUTO_UPDATE"; exit 0; fi\n'
                'echo "no update: $AGY_CLI_DISABLE_AUTO_UPDATE"\n',
            )
            env = dict(os.environ, PATH=f"{bin_dir}{os.pathsep}{os.environ['PATH']}")
            # mise.toml sets it for the whole repository: only the recorder may set it here.
            env.pop("AGY_CLI_DISABLE_AUTO_UPDATE", None)
            with mock.patch.dict(os.environ, env, clear=True):
                [path] = recorder.record(
                    recorder.AGENTS["antigravity"],
                    "headless-signed-out",
                    False,
                    Path(tmp, "out"),
                    assume_yes=True,
                )
            self.assertIn(b"no update: true", path.read_bytes())
            meta = json.loads(path.with_suffix(".json").read_text(encoding="utf-8"))
            self.assertEqual(meta["version"], "true")

    def test_a_guided_case_needs_a_signed_in_host(self) -> None:
        with (
            mock.patch.object(shutil, "which", return_value="claude"),
            self.assertRaises(SystemExit) as raised,
        ):
            recorder.record(recorder.AGENTS["claude"], "quota-end", False, Path("unused"), True)
        self.assertIn("--signed-in", str(raised.exception))

    def test_a_headless_program_has_no_terminal_case(self) -> None:
        for name in ("codex", "antigravity"):
            for case in ("signed-out", "quota-end"):
                with self.subTest(agent=name, case=case):
                    with self.assertRaises(SystemExit) as raised:
                        recorder.command_for(recorder.AGENTS[name], case)
                    self.assertIn("use a headless case", str(raised.exception))

    def test_automatic_records_signed_out_for_claude_code_only(self) -> None:
        cases = []

        def record(agent: recorder.Agent, case: str, *_: object) -> list[Path]:
            cases.append((agent.name, case))
            return []

        with mock.patch.object(recorder, "record", record):
            self.assertEqual(recorder.main(["--agent", "all", "--automatic"]), 0)
        self.assertEqual([name for name, case in cases if case == "signed-out"], ["claude"])


class ResumeRecordingTest(unittest.TestCase):
    """The case headless-resume writes its two runs, which belong to one session."""

    def record(self, tmp: str, first: str, second: str) -> Path:
        bin_dir = Path(tmp, "bin")
        bin_dir.mkdir()
        fake_program(
            bin_dir,
            "codex",
            'if [ "$1" = "--version" ]; then echo "codex-cli 9.9.9"; exit 0; fi\n'
            """echo '{"type":"thread.started","thread_id":"t-1"}'\n"""
            f'if [ "$2" = "resume" ]; then echo "{second}"; else echo "{first}"; fi\n',
        )
        out_dir = Path(tmp, "out")
        env = dict(os.environ, PATH=f"{bin_dir}{os.pathsep}{os.environ['PATH']}")
        with mock.patch.dict(os.environ, env, clear=True):
            recorder.record(
                recorder.AGENTS["codex"], "headless-resume", True, out_dir, assume_yes=True
            )
        return out_dir / "codex"

    def test_writes_both_runs_with_one_session_and_their_own_commands(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            out = self.record(tmp, "first run", "second run")
            for case, text in (("headless-run", b"first run"), ("headless-resume", b"second run")):
                data = (out / f"{case}.bin").read_bytes()
                self.assertIn(text, data)
                self.assertEqual(recorder.thread_id(data), "t-1")
                self.assertTrue((out / f"{case}.err").exists())
                meta = json.loads((out / f"{case}.json").read_text(encoding="utf-8"))
                self.assertEqual(meta["case"], case)
                self.assertEqual("resume" in meta["command"], case == "headless-resume")
                self.assertEqual("t-1" in meta["command"], case == "headless-resume")

    def test_a_secret_in_either_run_leaves_no_file(self) -> None:
        # The sanitizer removes what it knows, so the check after it is given a finding.
        for name in ("first run", "second run"):

            def found(data: bytes, secret: bytes = name.encode()) -> list[str]:
                return ["token"] if secret in data else []

            with (
                self.subTest(name),
                tempfile.TemporaryDirectory() as tmp,
                mock.patch.object(recorder, "leftovers", found),
            ):
                with self.assertRaises(SystemExit) as raised:
                    self.record(tmp, "first run", "second run")
                self.assertIn("refused", str(raised.exception))
                self.assertFalse(Path(tmp, "out").exists())


class AntigravityHeadlessTest(unittest.TestCase):
    agy = recorder.AGENTS["antigravity"]

    def test_the_prompt_is_glued_to_p_and_comes_last(self) -> None:
        argv = recorder.command_for(self.agy, "headless-signed-out")
        self.assertEqual(argv[-1], "-p=" + recorder.PROMPT)
        self.assertNotIn("--", argv)
        self.assertIn("--dangerously-skip-permissions", argv)
        self.assertEqual(argv[argv.index("--settings") + 1], '{"useG1Credits":false}')

    def test_codex_keeps_the_prompt_after_two_dashes(self) -> None:
        argv = recorder.command_for(recorder.AGENTS["codex"], "headless-signed-out")
        self.assertEqual(argv[-2:], ["--", recorder.PROMPT])

    def test_the_resume_start_names_the_conversation(self) -> None:
        args = [a.replace("{session}", "abc") for a in self.agy.headless_resume_args]
        self.assertEqual(args[args.index("--conversation") + 1], "abc")
        self.assertEqual(recorder.prompt_args(self.agy), ["-p=" + recorder.PROMPT])

    def test_thread_id_reads_the_conversation_of_a_result_line(self) -> None:
        line = b'{"event":"result","result":{"conversation_id":"666a7068","status":"SUCCESS"}}\n'
        self.assertEqual(recorder.thread_id(line), "666a7068")
        codex = b'{"type":"thread.started","thread_id":"t-1"}\n'
        self.assertEqual(recorder.thread_id(codex), "t-1")
        empty = b'{"event":"result","result":{"conversation_id":"","status":"ERROR"}}\n'
        self.assertEqual(recorder.thread_id(empty), "")
        self.assertEqual(recorder.thread_id(b"not json\n"), "")

    def test_a_signed_out_recording_keeps_no_code_challenge(self) -> None:
        stderr = (
            b"Authentication required. Please visit the URL to log in:\n"
            b"https://accounts.google.com/o/oauth2/v2/auth?client_id=x&code_challenge=AbC123&state=s\n"
        )
        clean = recorder.sanitize(stderr)
        self.assertNotIn(b"code_challenge", clean)
        self.assertIn(b"https://accounts.google.com/o/oauth2/v2/auth?<query>", clean)

    def test_an_empty_home_holds_the_codex_directory_for_codex_only(self) -> None:
        self.assertEqual(self.agy.home_dirs, ())
        self.assertEqual(recorder.AGENTS["codex"].home_dirs, (".codex",))


class RunInTerminalTest(unittest.TestCase):
    """The exit code of a program around the moment it closes the terminal."""

    CLOSE = "exec </dev/null >/dev/null 2>&1"

    def run_sh(self, script: str, seconds: float) -> tuple[bytes, int | None]:
        with tempfile.TemporaryDirectory() as tmp:
            return recorder.run_in_terminal(["sh", "-c", script], dict(os.environ), tmp, seconds)

    def test_a_program_that_ends_after_it_closed_the_terminal_keeps_its_exit_code(self) -> None:
        out, code = self.run_sh(f"echo 1.0; {self.CLOSE}; sleep 0.2; exit 0", 8)
        self.assertIn(b"1.0", out)
        self.assertEqual(code, 0)

    def test_a_program_still_running_at_the_time_limit_has_no_exit_code(self) -> None:
        _, code = self.run_sh("echo up; exec sleep 30", 0.5)
        self.assertIsNone(code)

    def test_a_program_that_closed_the_terminal_and_keeps_running_has_no_exit_code(self) -> None:
        _, code = self.run_sh(f"echo up; {self.CLOSE}; exec sleep 30", 8)
        self.assertIsNone(code)


class CodexTimelineTest(unittest.TestCase):
    def test_only_counts_and_aliases_survive_redelivery(self) -> None:
        marker = "private-marker"
        thread = "0" * 36
        timeline = recorder.CodexTimeline()
        timeline.stdout(json.dumps({"type": "thread.started", "thread_id": thread}).encode())
        timeline.stdout(json.dumps({"type": "item.completed", "item": {"text": marker}}).encode())
        fields = {
            "event.name": "codex.sse_event",
            "event.kind": "response.completed",
            "conversation.id": thread,
            "request_id": marker,
            "user.email": marker,
            **dict.fromkeys(recorder.CODEX_COUNTS, "7"),
        }
        log = {
            "body": {"stringValue": marker},
            "attributes": [{"key": k, "value": {"stringValue": v}} for k, v in fields.items()],
        }
        body = json.dumps({"resourceLogs": [{"scopeLogs": [{"logRecords": [log]}]}]}).encode()
        timeline.batch(body)
        timeline.batch(body)
        fields["request_id"] = "different"
        log["attributes"] = [{"key": k, "value": {"stringValue": v}} for k, v in fields.items()]
        timeline.batch(
            json.dumps({"resourceLogs": [{"scopeLogs": [{"logRecords": [log]}]}]}).encode()
        )
        timeline.stdout(
            json.dumps(
                {
                    "type": "turn.completed",
                    "usage": {**dict.fromkeys(recorder.CODEX_COUNTS.values(), 7), "extra": marker},
                }
            ).encode()
        )
        data = json.dumps(timeline.events)
        self.assertNotIn(marker, data)
        self.assertNotIn(thread, data)
        events = json.loads(data)
        self.assertEqual(
            [e["type"] for e in events],
            ["thread.started", "item.completed", "batch", "batch", "batch", "turn.completed"],
        )
        first = events[2]["records"][0]
        self.assertEqual(first["ids"]["conversation.id"], events[0]["thread_id"])
        self.assertEqual(first, events[3]["records"][0])
        self.assertNotEqual(first["ids"], events[4]["records"][0]["ids"])
        self.assertEqual(first["usage"], events[-1]["usage"])

    def test_failure_never_prints_the_input(self) -> None:
        with (
            mock.patch.object(
                recorder, "record_codex_otlp", side_effect=ValueError("private-marker")
            ),
            mock.patch("sys.stderr", new_callable=io.StringIO) as errors,
            mock.patch("sys.stdout", new_callable=io.StringIO) as output,
        ):
            self.assertEqual(
                recorder.main(["--agent", "codex", "--case", "otlp", "--signed-in", "--yes"]), 1
            )
        self.assertNotIn("private-marker", errors.getvalue() + output.getvalue())
        self.assertIn("failed", errors.getvalue())


class CommittedFixturesTest(unittest.TestCase):
    def test_no_committed_fixture_holds_a_token_or_an_email_address(self) -> None:
        files = sorted(recorder.TESTDATA.glob("*/*.bin"))
        for file in files:
            with self.subTest(file=file.name):
                self.assertEqual(recorder.leftovers(file.read_bytes()), [], str(file))


if __name__ == "__main__":
    unittest.main()
