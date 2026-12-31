# SPDX-License-Identifier: Elastic-2.0
"""Run the public site suites against isolated builds with known footer settings."""

import argparse
import os
import shutil
import subprocess
import sys
import tempfile
from collections.abc import Sequence
from pathlib import Path

from seo_sites import ROOT, copy_app

RELEASES = {"docs": "2.3.4", "landing": "5.6.7"}


def run(site: str, version: str | None, links: bool, full: bool) -> None:
    env = {k: v for k, v in os.environ.items() if not k.startswith(("WINDKRAFT_", "GIT_"))}
    env.pop("VERSION", None)
    if version is not None:
        env["VERSION"] = version
    with tempfile.TemporaryDirectory(dir=ROOT / ".tmp", prefix=f"{site}-") as folder:
        copy = Path(folder) / site
        copy_app(ROOT / "apps" / site, copy)
        shutil.copy2(ROOT / "apps/footer-version.ts", folder)
        build = env.copy()
        if links:
            build.update(
                WINDKRAFT_IMPRINT_URL="https://example.test/imprint",
                WINDKRAFT_PRIVACY_URL="https://example.test/privacy",
            )
        subprocess.run(
            [copy / "node_modules/.bin/nuxt", "generate"], cwd=copy, env=build, check=True
        )  # noqa: S603
        env.update(E2E_SITE_ROOT=str(copy / ".output/public"), E2E_LEGAL_LINKS=str(int(links)))
        command = [
            "pnpm",
            "--filter",
            f"@windkraft/{site}",
            "exec",
            "node",
            "../app/e2e/repeat-start.ts",
            "playwright",
            "test",
        ]
        if not full:
            command.extend(["--grep", "@footer"])
        subprocess.run(command, cwd=ROOT, env=env, check=True)  # noqa: S603


def main(argv: Sequence[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("site", choices=RELEASES)
    site = parser.parse_args(argv).site
    release = RELEASES[site]
    (ROOT / ".tmp").mkdir(exist_ok=True)
    try:
        run(site, release, links=True, full=False)
        run(site, None if site == "docs" else "   ", links=False, full=False)
        run(site, f"{release}-main.42.g45f9680", links=False, full=True)
    except (OSError, subprocess.CalledProcessError) as error:
        print(f"{site}: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
