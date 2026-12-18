# SPDX-License-Identifier: Elastic-2.0
"""The three sites as the images build them, for the search engine checks.

Builds the web app, the documentation and the landing page with the placeholders that the
Containerfiles set, and keeps the result in `.task/seo-sites/<name>`. The placeholders are read
from the Containerfiles, so a check never tests a build that differs from an image. `fill`
writes the values of a layout into a page the way the file server does at start.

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
APPS = {"app": "app", "docs": "docs", "landing": "landing"}

BASE_TOKEN = "/__wk_base__"
ORIGIN_TOKEN = "https://__wk_origin__.invalid"
MARKER = "__wk_"


def build_environment(containerfile: Path) -> dict[str, str]:
    """The ENV values the build stage of an image sets for the site build.

    The runtime stage sets the variables of the file server (WINDKRAFT_APP_*), which are not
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
            if key and not key.startswith("WINDKRAFT_APP_"):
                values[key] = value
    return values


def fill(text: str, origin: str, base: str) -> str:
    """Writes an origin and a base path into a page, as the file server does for these two."""
    text = text.replace(BASE_TOKEN + BASE_TOKEN, BASE_TOKEN)
    text = text.replace(ORIGIN_TOKEN, origin)
    return text.replace(BASE_TOKEN, base)


def build(names: list[str] | None = None) -> int:
    """Builds the sites and copies their static files below SITES_DIR."""
    SITES_DIR.mkdir(parents=True, exist_ok=True)
    for name in names or list(APPS):
        env = {**os.environ, **build_environment(ROOT / "build" / name / "Containerfile")}
        app_dir = ROOT / "apps" / APPS[name]
        output = app_dir / ".output" / "public"
        shutil.rmtree(app_dir / ".output", ignore_errors=True)
        command = ["pnpm", "--filter", f"@windkraft/{APPS[name]}", "exec", "nuxt", "generate"]
        if subprocess.run(command, check=False, env=env, cwd=ROOT).returncode != 0:  # noqa: S603
            print(f"seo_sites: the build of {name} failed", file=sys.stderr)
            return 1
        target = SITES_DIR / name
        shutil.rmtree(target, ignore_errors=True)
        shutil.copytree(output, target)
        if name == "app":
            # The file server generates config.json, as the Containerfile of the app says.
            (target / "config.json").unlink(missing_ok=True)
    return 0


def main(argv: list[str]) -> int:
    if len(argv) < 2 or argv[1] != "build":
        print("usage: seo_sites.py build [app|docs|landing ...]", file=sys.stderr)
        return 2
    return build(argv[2:] or None)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
