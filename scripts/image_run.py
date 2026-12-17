# SPDX-License-Identifier: Elastic-2.0
"""Starts the built image the way it ships and waits until it is healthy.

Runs the Compose profile `app`, waits until the health check of the server
image succeeds inside the container and until `/readyz` answers on the host,
then stops everything and removes the volumes.

Usage:
    python scripts/image_run.py "<compose command>"
"""

from __future__ import annotations

import shlex
import subprocess
import sys
import time
import urllib.request
from collections.abc import Callable

PROJECT = "windkraft-image-run"
READY_URL = "http://127.0.0.1:8080/readyz"
TIMEOUT_SECONDS = 180.0
INTERVAL_SECONDS = 2.0


def compose_command(compose: str) -> list[str]:
    """Returns the Compose command with the project and the profile of the check."""
    return [*shlex.split(compose), "--project-name", PROJECT, "--profile", "app"]


def wait_until(
    check: Callable[[], bool],
    timeout: float,
    interval: float,
    clock: Callable[[], float] = time.monotonic,
    sleep: Callable[[float], None] = time.sleep,
) -> bool:
    """Calls check until it returns True or the timeout passed."""
    deadline = clock() + timeout
    while True:
        if check():
            return True
        if clock() >= deadline:
            return False
        sleep(interval)


def run(command: list[str]) -> subprocess.CompletedProcess[str]:
    return subprocess.run(command, check=False, capture_output=True, text=True)


def container_healthy(base: list[str]) -> bool:
    """The health check of the image, run inside the container."""
    return run([*base, "exec", "-T", "server", "/server", "healthcheck"]).returncode == 0


def host_ready(url: str = READY_URL) -> bool:
    try:
        with urllib.request.urlopen(url, timeout=3) as response:  # noqa: S310
            return response.status == 200
    except OSError:
        return False


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: image_run.py <compose command>", file=sys.stderr)
        return 2
    base = compose_command(argv[1])

    try:
        up = subprocess.run([*base, "up", "--build", "--detach"], check=False)
        if up.returncode != 0:
            print("image_run: compose up failed", file=sys.stderr)
            return 1
        healthy = wait_until(lambda: container_healthy(base), TIMEOUT_SECONDS, INTERVAL_SECONDS)
        ready = healthy and wait_until(host_ready, TIMEOUT_SECONDS, INTERVAL_SECONDS)
        if not ready:
            print("image_run: the server did not become healthy", file=sys.stderr)
            subprocess.run([*base, "logs"], check=False)
            return 1
        print("image_run: the image is healthy and ready")
        return 0
    finally:
        subprocess.run([*base, "down", "--volumes"], check=False)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
