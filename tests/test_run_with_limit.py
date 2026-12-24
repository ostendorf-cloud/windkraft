# SPDX-License-Identifier: Elastic-2.0
"""Tests of the time limit around a command, with small Python child processes."""

import contextlib
import io
import os
import re
import subprocess
import sys
import tempfile
import time
import unittest
import unittest.mock
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import run_with_limit as limited  # noqa: E402

# The limit of a try that hangs. It starts when the child is ready, see run_hanging.
LIMIT = 0.5
GRACE = 0.5
# Only bounds a broken run: how long a child that hangs may take to get ready.
READY_SECONDS = 30.0

# Every try appends one line to the file named by the first argument.
COUNT = "import sys\nwith open(sys.argv[1], 'a') as log: log.write('try\\n')\n"

# A child of the command. It appends its process ID to the file and then hangs.
HANG_WITH_CHILD = """
import subprocess, sys, time
child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(60)"])
with open(sys.argv[1], "a") as log:
    log.write(f"{child.pid}\\n")
time.sleep(60)
"""

IGNORE_TERM = """
import os, signal, sys, time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
with open(sys.argv[1], "a") as log:
    log.write(f"{os.getpid()}\\n")
time.sleep(60)
"""


def gone(pid: int) -> bool:
    """Waits a moment: a killed orphan stays until the system reaps it."""
    deadline = time.monotonic() + 5
    while time.monotonic() < deadline:
        try:
            os.kill(pid, 0)
        except ProcessLookupError:
            return True
        time.sleep(0.05)
    return False


class RunWithLimitTest(unittest.TestCase):
    def setUp(self) -> None:
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.log = Path(directory.name) / "log"

    def run_script(self, script: str, limit: float = 30) -> tuple[int, str]:
        command = [sys.executable, "-c", script, str(self.log)]
        with contextlib.redirect_stderr(io.StringIO()) as errors:
            code = limited.run(command, limit=limit, grace=GRACE)
        return code, errors.getvalue()

    def run_hanging(self, script: str) -> tuple[int, str, list[float]]:
        """Runs a command that hangs and returns the duration of each try as well.

        A try's limit starts when its child is ready: when it has written its line.
        """
        test = self
        ready: list[float] = []
        durations: list[float] = []

        class ReadyPopen(subprocess.Popen):
            def wait(self, timeout: float | None = None) -> int:
                if timeout is None:  # The last call of stop_group.
                    code = super().wait()
                    if ready:  # Empty when the wait below raised in the first try.
                        durations.append(time.monotonic() - ready[-1])
                    return code
                deadline = time.monotonic() + READY_SECONDS
                while not (test.log.exists() and test.log.read_text().count("\n") > len(ready)):
                    if self.poll() is not None:
                        raise AssertionError(f"the child exited early: {self.returncode}")
                    if time.monotonic() > deadline:
                        raise AssertionError("the child did not get ready")
                    time.sleep(0.01)
                ready.append(time.monotonic())
                return super().wait(timeout)

        with unittest.mock.patch.object(limited.subprocess, "Popen", ReadyPopen):
            code, errors = self.run_script(script, limit=LIMIT)
        return code, errors, durations

    def lines(self) -> list[str]:
        return self.log.read_text().split()

    def test_success_runs_once(self) -> None:
        code, errors = self.run_script(COUNT)
        self.assertEqual((code, len(self.lines()), errors), (0, 1, ""))

    def test_failure_then_success(self) -> None:
        fail_first = "sys.exit(open(sys.argv[1]).read().count('try') < 2)"
        code, errors = self.run_script(COUNT + fail_first)
        self.assertEqual((code, len(self.lines())), (0, 2))
        self.assertEqual(errors, "run_with_limit: try 1 of 2 failed: exit code 1\n")

    def test_failure_keeps_the_exit_code(self) -> None:
        code, errors = self.run_script(COUNT + "sys.exit(7)")
        self.assertEqual((code, len(self.lines())), (7, 2))
        self.assertIn("try 2 of 2 failed: exit code 7", errors)

    def test_death_by_signal_is_a_shell_exit_code(self) -> None:
        code, _ = self.run_script("import os, signal; os.kill(os.getpid(), signal.SIGKILL)")
        self.assertEqual(code, 137)

    def test_hang_is_cut_off_with_its_children_and_tried_again(self) -> None:
        code, errors, _ = self.run_hanging(HANG_WITH_CHILD)
        self.assertEqual(code, 124)
        self.assertIn("try 2 of 2 failed: cut off after 0.5 seconds", errors)
        children = [int(line) for line in self.lines()]
        self.assertEqual(len(children), 2)
        for pid in children:
            self.assertTrue(gone(pid), f"process {pid} is still there")

    def check_ignored_sigterm(self, script: str) -> None:
        code, _, durations = self.run_hanging(script)
        self.assertEqual(code, 124)
        self.assertEqual(len(durations), limited.ATTEMPTS)
        for duration in durations:
            self.assertGreaterEqual(duration, LIMIT + GRACE)
        processes = [int(line) for line in self.lines()]
        self.assertEqual(len(processes), 2)
        for pid in processes:
            self.assertTrue(gone(pid), f"process {pid} is still there")

    def test_ignored_sigterm_is_killed_after_the_grace_time(self) -> None:
        self.check_ignored_sigterm(IGNORE_TERM)

    def test_limit_starts_when_a_slow_child_is_ready(self) -> None:
        slow_start = f"import time\ntime.sleep({LIMIT + GRACE + 0.5})\n"
        self.check_ignored_sigterm(slow_start + IGNORE_TERM)

    def test_child_that_exits_before_it_is_ready_is_reported(self) -> None:
        with self.assertRaisesRegex(AssertionError, "the child exited early: 3"):
            self.run_hanging("raise SystemExit(3)")

    def test_no_command_is_wrong_usage(self) -> None:
        with contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(limited.main([]), 2)


class BrowserInstallTaskTest(unittest.TestCase):
    def test_ci_limits_the_download_and_uses_no_apt(self) -> None:
        taskfile = (ROOT / "Taskfile.yaml").read_text(encoding="utf-8")
        task = re.search(r"^  install:web-browsers:\n((?:    .*\n)+)", taskfile, re.MULTILINE)
        assert task is not None
        self.assertNotIn("--with-deps", task.group(1))
        self.assertIn("{{if .CI}}python scripts/run_with_limit.py {{end}}pnpm", task.group(1))


if __name__ == "__main__":
    unittest.main()
