# SPDX-License-Identifier: Elastic-2.0
"""Builds the runner for this system and starts the real binary.

The check runs on Linux, macOS and Windows in CI. It proves that the binary built from this
checkout starts on the system: it prints its version and its help, and `run` without a
configuration stops with a clear error. On Windows, `run` with a full configuration stops with
the error that the runner cannot run agent sessions there, before it opens a connection.

Usage:
    python scripts/check_runner_smoke.py
"""

from __future__ import annotations

import os
import subprocess
import sys
import tempfile
from collections.abc import Callable, Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
VERSION = "0.0.0-smoke"
PREFIX = "WINDKRAFT_RUNNER_"

Run = Callable[[Sequence[str], Mapping[str, str]], tuple[int, str]]


def subprocess_run(command: Sequence[str], env: Mapping[str, str]) -> tuple[int, str]:
    """Runs a command with exactly this environment and returns its exit code and output."""
    result = subprocess.run(  # noqa: S603
        list(command),
        check=False,
        cwd=ROOT,
        env=dict(env),
        stdin=subprocess.DEVNULL,
        capture_output=True,
        text=True,
        timeout=120,
    )
    return result.returncode, result.stdout + result.stderr


def clean_environment(base: Mapping[str, str]) -> dict[str, str]:
    """The environment without any setting of the runner, so the host does not change the result."""
    return {name: value for name, value in base.items() if not name.startswith(PREFIX)}


def expect(problems: list[str], what: str, ok: bool, output: str) -> None:
    if not ok:
        problems.append(f"{what}: unexpected output\n{output}")


def smoke(run: Run, binary: str, base: Mapping[str, str], windows: bool) -> list[str]:
    """Starts the binary the ways the check covers and returns what went wrong."""
    env = clean_environment(base)
    problems: list[str] = []

    want = f"windkraft-runner {VERSION} (unknown)\n"
    code, output = run([binary, "--version"], env)
    expect(problems, "--version", code == 0 and output == want, output)

    code, output = run([binary, "version"], env)
    expect(problems, "version", code == 0 and output == want, output)

    code, output = run([binary, "--help"], env)
    expect(
        problems,
        "--help",
        code == 0 and "run" in output and "check" in output and "--server" in output,
        output,
    )

    code, output = run([binary, "run"], env)
    expect(problems, "run without a configuration", code == 1 and "server URL" in output, output)

    if windows:
        configured = {
            **env,
            f"{PREFIX}SERVER": "https://example.invalid",
            f"{PREFIX}TOKEN": "smoke-token",
        }
        code, output = run([binary, "run"], configured)
        expect(problems, "run on Windows", code == 1 and "Windows" in output, output)
    return problems


def build_command(output: str) -> list[str]:
    ldflags = f"-X main.version={VERSION}"
    return ["go", "build", "-trimpath", "-ldflags", ldflags, "-o", output, "./cmd/runner"]


def main() -> int:
    suffix = ".exe" if sys.platform == "win32" else ""
    with tempfile.TemporaryDirectory() as tmp:
        binary = str(Path(tmp) / f"runner{suffix}")
        code, output = subprocess_run(build_command(binary), os.environ)
        if code != 0:
            print(output, file=sys.stderr)
            return 1
        problems = smoke(subprocess_run, binary, os.environ, sys.platform == "win32")
    for problem in problems:
        print(problem, file=sys.stderr)
    if not problems:
        print("The runner binary starts on this system.")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
