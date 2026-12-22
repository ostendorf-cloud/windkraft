# SPDX-License-Identifier: Elastic-2.0
"""Runs a command with a time limit and tries it a second time.

For a download that can be slow or silent. A try that reaches the limit is cut off
together with every process it started: SIGTERM first, so that the program can
remove its lock files, then SIGKILL after a grace time. A try that fails counts
like a try that was cut off. The exit code is the one of the last try, or 124 when
that try was cut off.

Usage:
    python scripts/run_with_limit.py COMMAND [ARGUMENT ...]
"""

from __future__ import annotations

import contextlib
import os
import signal
import subprocess
import sys
import time

ATTEMPTS = 2
LIMIT_SECONDS = 60.0
GRACE_SECONDS = 5.0
POLL_SECONDS = 0.05
CUT_OFF_EXIT_CODE = 124


def stop_group(process: subprocess.Popen[bytes], grace: float) -> None:
    """Ends the process group that the process leads."""
    with contextlib.suppress(ProcessLookupError):
        os.killpg(process.pid, signal.SIGTERM)
        deadline = time.monotonic() + grace
        while time.monotonic() < deadline:
            process.poll()  # An unreaped leader would keep the group alive.
            os.killpg(process.pid, 0)  # Raises when no process of the group is left.
            time.sleep(POLL_SECONDS)
        os.killpg(process.pid, signal.SIGKILL)
    process.wait()


def run_once(command: list[str], limit: float, grace: float) -> int | None:
    """Returns the exit code of the command, or None when it was cut off."""
    # A session of its own: the whole group can be signaled, children included.
    process = subprocess.Popen(command, start_new_session=True)
    try:
        code = process.wait(timeout=limit)
    except subprocess.TimeoutExpired:
        stop_group(process, grace)
        return None
    except BaseException:
        # An interrupt of the terminal does not reach the other session.
        stop_group(process, grace)
        raise
    return code if code >= 0 else 128 - code


def run(command: list[str], limit: float = LIMIT_SECONDS, grace: float = GRACE_SECONDS) -> int:
    code: int | None = None
    for attempt in range(1, ATTEMPTS + 1):
        code = run_once(command, limit, grace)
        if code == 0:
            return 0
        reason = f"cut off after {limit:g} seconds" if code is None else f"exit code {code}"
        print(
            f"run_with_limit: try {attempt} of {ATTEMPTS} failed: {reason}",
            file=sys.stderr,
            flush=True,
        )
    return CUT_OFF_EXIT_CODE if code is None else code


def main(argv: list[str]) -> int:
    if not argv:
        print("usage: run_with_limit.py COMMAND [ARGUMENT ...]", file=sys.stderr)
        return 2
    return run(argv)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
