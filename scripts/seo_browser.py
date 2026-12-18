# SPDX-License-Identifier: Elastic-2.0
"""Loads the three sites in Chromium under their content security policy, in both layouts.

The sites are the builds of `seo_sites.py build`. The file server of the images starts them
(the same program, built from `cmd/static`), once with every site at the root of its own address
and once with every site below a base path (`/`, `/docs` and `/app`). In each layout the browser
scripts of the images (`image-csp.ts` of the app, the documentation and the landing page) open the
pages, switch the language and the theme, and fail on a policy violation, a console error, a
failed request or a request to another origin. The landing script also reads the structured
data, which is a data block inside the page, and the canonical link. The app script checks that
the app says noindex in a header, a meta tag and robots.txt.

Usage:
    python scripts/seo_browser.py
"""

from __future__ import annotations

import json
import os
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from collections.abc import Iterator
from contextlib import contextmanager, suppress
from dataclasses import dataclass
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from xml.etree import ElementTree

from seo_sites import ROOT, SITES_DIR


class SignedOutApi(BaseHTTPRequestHandler):
    """A stand-in for the API that knows nobody: every call is `unauthenticated`.

    The login page of the app asks the API who is signed in. The answer lets it render the page.
    The browser script of the app mocks the signed-in calls itself.
    """

    def _answer(self, status: int, body: bytes) -> None:
        origin = self.headers.get("Origin", "")
        self.send_response(status)
        self.send_header("Content-Type", "application/problem+json")
        self.send_header("Access-Control-Allow-Origin", origin)
        self.send_header("Access-Control-Allow-Credentials", "true")
        self.send_header("Access-Control-Allow-Headers", "content-type, authorization")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_OPTIONS(self) -> None:  # noqa: N802
        self._answer(204, b"")

    def do_GET(self) -> None:  # noqa: N802
        problem = {
            "type": "about:blank",
            "title": "Unauthorized",
            "status": 401,
            "code": "unauthenticated",
        }
        self._answer(401, json.dumps(problem).encode())

    def log_message(self, format: str, *args: object) -> None:  # noqa: A002
        """Stays quiet."""


BINARY = SITES_DIR / "static"
LAYOUTS = {
    "hosts": {"landing": "", "docs": "", "app": ""},
    "paths": {"landing": "", "docs": "/docs", "app": "/app"},
}
LEGAL = {
    "IMPRINT_URL": "https://legal.example.test/imprint",
    "PRIVACY_URL": "https://legal.example.test/privacy",
}
REPOSITORY = "https://git.example.test/org/windkraft"
SCRIPTS = {
    "landing": ["@windkraft/landing", "scripts/image-csp.ts"],
    "docs": ["@windkraft/docs", "scripts/image-csp.ts"],
    "app": ["@windkraft/app", "e2e/image-csp.ts"],
}
TIMEOUT_SECONDS = 30.0


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


@dataclass(frozen=True)
class Site:
    name: str
    port: int
    metrics_port: int
    base: str

    @property
    def url(self) -> str:
        return f"http://localhost:{self.port}{self.base}"


def server_environment(site: Site, sites: dict[str, Site], api_url: str) -> dict[str, str]:
    """The settings of the file server of one site, as the Helm chart would give them."""
    env = {
        "WINDKRAFT_APP_DIR": str(SITES_DIR / site.name),
        "WINDKRAFT_APP_LISTEN_ADDR": f"127.0.0.1:{site.port}",
        "WINDKRAFT_APP_METRICS_LISTEN_ADDR": f"127.0.0.1:{site.metrics_port}",
        "WINDKRAFT_APP_PUBLIC_URL": site.url,
        "WINDKRAFT_APP_IMPRINT_URL": LEGAL["IMPRINT_URL"],
        "WINDKRAFT_APP_PRIVACY_URL": LEGAL["PRIVACY_URL"],
        "WINDKRAFT_APP_DOCS_URL": sites["docs"].url,
    }
    if site.name == "app":
        env["WINDKRAFT_APP_API_URL"] = api_url
    else:
        env["WINDKRAFT_APP_MODE"] = "site"
    if site.name == "landing":
        env["WINDKRAFT_APP_REPOSITORY_URL"] = REPOSITORY
        env["WINDKRAFT_APP_WEBAPP_URL"] = sites["app"].url
    return env


def wait_for(url: str) -> bool:
    deadline = time.monotonic() + TIMEOUT_SECONDS
    while time.monotonic() < deadline:
        with (
            suppress(OSError, urllib.error.URLError),
            urllib.request.urlopen(url, timeout=2) as response,  # noqa: S310
        ):
            if response.status == 200:
                return True
        time.sleep(0.3)
    return False


@contextmanager
def running(layout: str, api_url: str) -> Iterator[dict[str, Site]]:
    """Starts the three file servers of a layout and stops them at the end."""
    sites = {
        name: Site(name, free_port(), free_port(), base) for name, base in LAYOUTS[layout].items()
    }
    processes: list[subprocess.Popen[bytes]] = []
    try:
        for site in sites.values():
            env = {**os.environ, **server_environment(site, sites, api_url)}
            processes.append(
                subprocess.Popen(  # noqa: S603
                    [str(BINARY), "serve"], env=env, stdout=subprocess.DEVNULL
                )
            )
        for site in sites.values():
            if not wait_for(f"http://127.0.0.1:{site.port}{site.base}/healthz"):
                raise RuntimeError(f"{site.name} did not start in the layout {layout}")
        yield sites
    finally:
        for process in processes:
            process.terminate()
        for process in processes:
            with suppress(subprocess.TimeoutExpired):
                process.wait(timeout=15)
            if process.poll() is None:
                process.kill()


def browser_command(name: str, url: str) -> list[str]:
    package, script = SCRIPTS[name]
    return ["pnpm", "--filter", package, "exec", "node", script, url]


def sitemap_locs(text: str) -> tuple[bool, list[str]]:
    """Reads a sitemap. Returns whether it is an index and the addresses it lists."""
    root = ElementTree.fromstring(text)  # noqa: S314
    is_index = root.tag.endswith("sitemapindex")
    return is_index, [
        (element.text or "").strip() for element in root.iter() if element.tag.endswith("}loc")
    ]


def get(url: str) -> tuple[int, str]:
    try:
        with urllib.request.urlopen(url, timeout=10) as response:  # noqa: S310
            return response.status, response.read().decode("utf-8", errors="replace")
    except urllib.error.HTTPError as error:
        return error.code, ""
    except OSError:
        return 0, ""


def served_problems(layout: str, site: Site) -> list[str]:
    """What is wrong with robots.txt and the sitemaps as the running server answers them.

    robots.txt answers, has lines that parse and names a sitemap of the site. Every sitemap parses
    and every address in it answers 200 and is absolute below the public address of the site.
    """
    where = f"{layout}: {site.name}"
    status, robots = get(f"{site.url}/robots.txt")
    if status != 200:
        return [f"{where}: robots.txt answered {status}"]
    problems: list[str] = []
    sitemaps: list[str] = []
    for line in robots.splitlines():
        if line.strip() and not line.startswith("#") and ":" not in line:
            problems.append(f"{where}: robots.txt has a line that is no field: {line!r}")
        if line.lower().startswith("sitemap:"):
            sitemaps.append(line.split(":", 1)[1].strip())
    if not sitemaps:
        return [*problems, f"{where}: robots.txt names no sitemap"]
    pending, seen, pages = list(sitemaps), set(), set()
    while pending:
        address = pending.pop()
        if address in seen:
            continue
        seen.add(address)
        status, text = get(address)
        if status != 200:
            problems.append(f"{where}: the sitemap {address} answered {status}")
            continue
        try:
            is_index, locs = sitemap_locs(text)
        except ElementTree.ParseError:
            problems.append(f"{where}: the sitemap {address} is no XML")
            continue
        for loc in locs:
            if not loc.startswith(f"{site.url}/") and loc != site.url:
                problems.append(f"{where}: {loc} is not below {site.url}")
            elif is_index:
                pending.append(loc)
            else:
                pages.add(loc)
    for page in sorted(pages):
        status, _ = get(page)
        if status != 200:
            problems.append(f"{where}: the sitemap lists {page}, which answered {status}")
    return problems


def run_layout(layout: str) -> list[str]:
    """Runs the checks of a layout against the running servers. Returns what failed."""
    failed: list[str] = []
    api = ThreadingHTTPServer(("127.0.0.1", 0), SignedOutApi)
    threading.Thread(target=api.serve_forever, daemon=True).start()
    try:
        with running(layout, f"http://localhost:{api.server_port}") as sites:
            for name in ("landing", "docs"):
                for problem in served_problems(layout, sites[name]):
                    print(f"seo_browser: {problem}", file=sys.stderr)
                    failed.append(problem)
            env = {**os.environ, **LEGAL, "REPOSITORY_URL": REPOSITORY}
            for name, site in sites.items():
                print(f"seo_browser: {layout}: {name} at {site.url}")
                result = subprocess.run(  # noqa: S603
                    browser_command(name, site.url), check=False, env=env, cwd=ROOT
                )
                if result.returncode != 0:
                    failed.append(f"{layout}: {name}")
    finally:
        api.shutdown()
    return failed


def build_server() -> int:
    BINARY.parent.mkdir(parents=True, exist_ok=True)
    command = ["go", "build", "-o", str(BINARY), "./cmd/static"]
    return subprocess.run(command, check=False, cwd=ROOT).returncode  # noqa: S603


def main(argv: list[str]) -> int:
    if not Path(SITES_DIR / "landing").exists():
        print("seo_browser: run `python scripts/seo_sites.py build` first", file=sys.stderr)
        return 2
    if build_server() != 0:
        return 1
    failed: list[str] = []
    for layout in LAYOUTS:
        failed += run_layout(layout)
    for item in failed:
        print(f"seo_browser: failed: {item}", file=sys.stderr)
    if not failed:
        print("seo_browser: the three sites loaded under their policy in both layouts")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
