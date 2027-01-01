# SPDX-License-Identifier: Elastic-2.0
"""Builds the runner and the command windkraft for this system and starts the real binaries.

The check runs on Linux, macOS and Windows in CI. It proves that the binary built from this
checkout starts on the system: it prints its version and its help, and `run` without a
configuration stops with a clear error. On Windows, `run` with a full configuration stops with
the error that the runner cannot run agent sessions there, before it opens a connection. The
command line tool prints its version and its help, and `projects list` without a configuration
stops with a clear error and the exit code for a wrong use.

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
# The command line tool reads WINDKRAFT_SERVER, WINDKRAFT_TOKEN and WINDKRAFT_TOKEN_FILE.
CLEAN_PREFIX = "WINDKRAFT_"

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
    """The environment without any setting of windkraft, so the host does not change the result."""
    return {name: value for name, value in base.items() if not name.startswith(CLEAN_PREFIX)}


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


def smoke_cli(run: Run, binary: str, base: Mapping[str, str]) -> list[str]:
    """Starts the command line tool the ways the check covers and returns what went wrong."""
    env = clean_environment(base)
    problems: list[str] = []

    want = f"windkraft {VERSION} (unknown)\n"
    code, output = run([binary, "--version"], env)
    expect(problems, "windkraft --version", code == 0 and output == want, output)

    code, output = run([binary, "version"], env)
    expect(problems, "windkraft version", code == 0 and output == want, output)

    code, output = run([binary, "--help"], env)
    expect(
        problems,
        "windkraft --help",
        code == 0 and "projects" in output and "tasks" in output and "--token-file" in output,
        output,
    )

    # A context of this machine must not count.
    code, output = run([binary, "projects", "list"], {**env, f"{CLEAN_PREFIX}NO_CONFIG": "1"})
    expect(
        problems,
        "windkraft projects list without a configuration",
        code == 2 and "no server configured" in output,
        output,
    )
    return problems


def build_command(output: str, package: str = "./cmd/runner") -> list[str]:
    ldflags = f"-X main.version={VERSION}"
    return ["go", "build", "-trimpath", "-ldflags", ldflags, "-o", output, package]


def main() -> int:
    suffix = ".exe" if sys.platform == "win32" else ""
    with tempfile.TemporaryDirectory() as tmp:
        runner = str(Path(tmp) / f"runner{suffix}")
        cli = str(Path(tmp) / f"windkraft{suffix}")
        for output, package in ((runner, "./cmd/runner"), (cli, "./cmd/windkraft")):
            code, text = subprocess_run(build_command(output, package), os.environ)
            if code != 0:
                print(text, file=sys.stderr)
                return 1
        problems = smoke(subprocess_run, runner, os.environ, sys.platform == "win32")
        problems += smoke_cli(subprocess_run, cli, os.environ)
    for problem in problems:
        print(problem, file=sys.stderr)
    if not problems:
        print("The runner and the command windkraft start on this system.")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
