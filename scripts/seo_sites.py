# SPDX-License-Identifier: Elastic-2.0
"""The three sites as the images build them, for the search engine checks.

Builds the web app, the documentation and the landing page with the placeholders that the
Containerfiles set, and keeps the result in `.task/seo-sites/<name>`. The placeholders are read
from the Containerfiles, so a check never tests a build that differs from an image. `fill`
writes the values of a layout into a page the way the file server does at start.

Each site is built in a copy of its app below `.task/seo-build`, and nothing below `apps/` is
written or deleted. So the other checks, which build, type check and test the same apps, can
run at the same time.

Usage:
    python scripts/seo_sites.py build
"""

from __future__ import annotations

import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SITES_DIR = ROOT / ".task" / "seo-sites"
# The copies stay below the repository root: the documentation layer searches upwards for .git.
BUILD_DIR = ROOT / ".task" / "seo-build"
# What an install, a build or a test writes into the folder of an app.
NOT_COPIED = frozenset(
    {"node_modules", ".nuxt", ".output", ".data", "dist", "test-results", "playwright-report"}
)
APPS = {"app": "app", "docs": "docs", "landing": "landing"}

BASE_TOKEN = "/__ss_base__"
ORIGIN_TOKEN = "https://__ss_origin__.invalid"
MARKER = "__ss_"


def build_environment(containerfile: Path) -> dict[str, str]:
    """The ENV values the build stage of an image sets for the site build.

    The runtime stage sets the variables of static-server (STATIC_SERVER_*), which are not
    build settings and are left out.
    """
    text = containerfile.read_text(encoding="utf-8")
    joined = re.sub(r"\\\n\s*", " ", text)
    values: dict[str, str] = {}
    for line in joined.splitlines():
        match = re.match(r"ENV\s+(.*)", line.strip())
        if not match:
            continue
        for pair in match.group(1).split():
            key, _, value = pair.partition("=")
            if key and not key.startswith("STATIC_SERVER_"):
                values[key] = value
    return values


def fill(text: str, origin: str, base: str) -> str:
    """Writes an origin and a base path into a page, as the file server does for these two."""
    text = text.replace(BASE_TOKEN + BASE_TOKEN, BASE_TOKEN)
    text = text.replace(ORIGIN_TOKEN, origin)
    return text.replace(BASE_TOKEN, base)


def copy_app(app_dir: Path, copy: Path) -> None:
    """Copies the sources of an app and links its installed packages, without their caches."""
    shutil.rmtree(copy, ignore_errors=True)

    def skip(folder: str, entries: list[str]) -> set[str]:
        return set(NOT_COPIED.intersection(entries)) if Path(folder) == app_dir else set()

    shutil.copytree(app_dir, copy, ignore=skip)
    modules = copy / "node_modules"
    modules.mkdir()
    # One link for each entry: a link to the whole folder would share .cache again.
    for entry in (app_dir / "node_modules").iterdir():
        if entry.name != ".cache":
            (modules / entry.name).symlink_to(entry)


def build(names: list[str] | None = None) -> int:
    """Builds the sites and copies their static files below SITES_DIR."""
    SITES_DIR.mkdir(parents=True, exist_ok=True)
    BUILD_DIR.mkdir(parents=True, exist_ok=True)
    shutil.copy2(ROOT / "apps" / "footer-version.ts", BUILD_DIR)
    for name in names or list(APPS):
        env = {**os.environ, **build_environment(ROOT / "build" / name / "Containerfile")}
        copy = BUILD_DIR / name
        copy_app(ROOT / "apps" / APPS[name], copy)
        # Not through pnpm: the copy is no package of the workspace.
        command = [str(copy / "node_modules" / ".bin" / "nuxt"), "generate"]
        if subprocess.run(command, check=False, env=env, cwd=copy).returncode != 0:  # noqa: S603
            print(f"seo_sites: the build of {name} failed", file=sys.stderr)
            return 1
        target = SITES_DIR / name
        shutil.rmtree(target, ignore_errors=True)
        shutil.copytree(copy / ".output" / "public", target)
        shutil.rmtree(copy)
        if name == "app":
            # static-server generates config.json and never serves the one of the build.
            (target / "config.json").unlink(missing_ok=True)
    return 0


def main(argv: list[str]) -> int:
    if len(argv) < 2 or argv[1] != "build":
        print("usage: seo_sites.py build [app|docs|landing ...]", file=sys.stderr)
        return 2
    return build(argv[2:] or None)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
