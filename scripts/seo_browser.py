# SPDX-License-Identifier: Elastic-2.0
"""Loads the three sites in Chromium under their content security policy, in both layouts.

The engine is the first word of COMPOSE, then the deprecated CONTAINER, then podman.
The sites are the builds of `seo_sites.py build`. The base image of the images, static-server,
serves them from containers with the manifest of each image mounted,
once with every site at the root of its own address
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
import re
import shlex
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
from urllib.parse import urlsplit
from xml.etree import ElementTree

from seo_pages import read_page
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


BASE_IMAGE_PATTERN = re.compile(r"^FROM\s+(ghcr\.io/ostendorf-cloud/static-server:\S+)\s*$", re.M)
LAYOUTS = {
    "hosts": {"landing": "", "docs": "", "app": ""},
    "paths": {"landing": "", "docs": "/docs", "app": "/app"},
}
LEGAL = {
    "IMPRINT_URL": "https://legal.example.test/imprint",
    "PRIVACY_URL": "https://legal.example.test/privacy",
    "OPERATOR_NAME": "Erika Beispiel",
}
REPOSITORY = "https://git.example.test/org/windkraft"
SCRIPTS = {
    "landing": ["@windkraft/landing", "scripts/image-csp.ts"],
    "docs": ["@windkraft/docs", "scripts/image-csp.ts"],
    "app": ["@windkraft/app", "e2e/image-csp.ts"],
}
TIMEOUT_SECONDS = 30.0


def container_engine() -> str:
    compose = os.environ.get("COMPOSE", "").strip()
    if compose:
        words = shlex.split(compose)
        if not words[0]:
            raise ValueError("empty engine name")
        return words[0]
    legacy = os.environ.get("CONTAINER", "").strip()
    if legacy:
        print(
            "seo_browser: CONTAINER is deprecated. Use COMPOSE instead, for example "
            'COMPOSE="docker compose" task check:seo. We may remove CONTAINER in the next minor '
            "version after the first release with this warning at the earliest.",
            file=sys.stderr,
        )
        return legacy
    return "podman"


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


@dataclass(frozen=True)
class Site:
    """One static-server. `port` is where it listens, `origin` is how the browser reaches it."""

    name: str
    port: int
    base: str
    origin: str = ""

    @property
    def url(self) -> str:
        return f"{self.origin or f'http://localhost:{self.port}'}{self.base}"


HOP_BY_HOP = {"connection", "keep-alive", "transfer-encoding", "te", "upgrade", "proxy-connection"}


def gateway(routes: dict[str, int]) -> type[BaseHTTPRequestHandler]:
    """A reverse proxy for one origin, as an Ingress or a Gateway does for one host with paths.

    A request goes to the file server of the longest path prefix it starts with, and keeps its path.
    The prefix "" takes everything else. Nothing is rewritten: the sites serve themselves below
    their paths.
    """

    class Gateway(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def _forward(self) -> None:
            prefix = max(
                (p for p in routes if p == "" or self.path == p or self.path.startswith(f"{p}/")),
                key=len,
            )
            request = urllib.request.Request(  # noqa: S310
                f"http://127.0.0.1:{routes[prefix]}{self.path}", method=self.command
            )
            for name in ("Accept", "Accept-Encoding", "Accept-Language", "If-None-Match"):
                if self.headers.get(name):
                    request.add_header(name, self.headers[name])
            try:
                response = urllib.request.urlopen(request, timeout=30)  # noqa: S310
            except urllib.error.HTTPError as error:
                response = error
            except OSError:
                # The file server is not up yet or is gone: a gateway answers 502.
                self.send_error(502)
                return
            body = response.read() if self.command != "HEAD" else b""
            self.send_response(response.status if hasattr(response, "status") else response.code)
            for name, value in response.headers.items():
                if name.lower() not in HOP_BY_HOP | {"content-length"}:
                    self.send_header(name, value)
            self.send_header(
                "Content-Length", str(len(body) or response.headers.get("Content-Length", 0))
            )
            self.end_headers()
            self.wfile.write(body)

        do_GET = do_HEAD = _forward  # noqa: N815

        def log_message(self, format: str, *args: object) -> None:  # noqa: A002
            """Stays quiet."""

    return Gateway


def server_environment(site: Site, sites: dict[str, Site], api_url: str) -> dict[str, str]:
    """The settings of static-server for one site, as the Helm chart would give them.

    A variable that the manifest of the image does not declare stops the server, so each site
    gets only its own.
    """
    env = {
        "STATIC_SERVER_PUBLIC_URL": site.url,
        "STATIC_SERVER_VAR_IMPRINT_URL": LEGAL["IMPRINT_URL"],
        "STATIC_SERVER_VAR_PRIVACY_URL": LEGAL["PRIVACY_URL"],
    }
    if site.name in ("app", "docs"):
        env["STATIC_SERVER_VAR_API_URL"] = api_url
    if site.name in ("app", "landing"):
        env["STATIC_SERVER_VAR_DOCS_URL"] = sites["docs"].url
    if site.name == "landing":
        env["STATIC_SERVER_VAR_REPOSITORY_URL"] = REPOSITORY
        env["STATIC_SERVER_VAR_OPERATOR_NAME"] = LEGAL["OPERATOR_NAME"]
        env["STATIC_SERVER_VAR_OPERATOR_STREET"] = "Beispielweg 1"
        env["STATIC_SERVER_VAR_OPERATOR_POSTAL_CODE"] = "12345"
        env["STATIC_SERVER_VAR_OPERATOR_CITY"] = "Beispielstadt"
        env["STATIC_SERVER_VAR_OPERATOR_EMAIL"] = "mail@example.com"
    return env


def base_image() -> str:
    """The static-server image of the Containerfiles, with its digest."""
    text = (ROOT / "build" / "app" / "Containerfile").read_text(encoding="utf-8")
    match = BASE_IMAGE_PATTERN.search(text)
    if match is None:
        raise RuntimeError("build/app/Containerfile has no static-server base image")
    return match.group(1)


def container_command(
    engine: str, site: Site, env: dict[str, str], name: str, image: str
) -> list[str]:
    """The command that starts one site in a container, as the image does with its own files.

    The site and the manifest are mounted into the base image, so the check serves the build of
    `seo_sites.py` and not the image. The files stay as built, as in the read-only image.
    """
    command = [
        engine, "run", "--rm", "--detach", "--name", name, "--read-only", "--cap-drop=ALL",
        "--publish", f"127.0.0.1:{site.port}:3000",
        "--volume", f"{SITES_DIR / site.name}:/public:ro",
        "--volume", f"{ROOT / 'build' / site.name / 'static-server.yaml'}:/static-server.yaml:ro",
    ]  # fmt: skip
    for key, value in env.items():
        command += ["--env", f"{key}={value}"]
    return [*command, image]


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
def running(engine: str, layout: str, api_url: str) -> Iterator[dict[str, Site]]:
    """Starts the three servers of a layout and stops them at the end."""
    # With one host, the three servers sit behind one origin, the way an Ingress or a Gateway puts
    # them. With hosts of their own, each is its own origin.
    front = free_port() if layout == "paths" else 0
    sites = {
        name: Site(name, free_port(), base, f"http://localhost:{front}" if front else "")
        for name, base in LAYOUTS[layout].items()
    }
    image = base_image()
    names: list[str] = []
    front_server: ThreadingHTTPServer | None = None
    try:
        for site in sites.values():
            name = f"windkraft-seo-{os.getpid()}-{layout}-{site.name}"
            names.append(name)
            command = container_command(
                engine, site, server_environment(site, sites, api_url), name, image
            )
            subprocess.run(command, check=True, stdout=subprocess.DEVNULL)  # noqa: S603
        if front:
            routes = {site.base: site.port for site in sites.values()}
            front_server = ThreadingHTTPServer(("127.0.0.1", front), gateway(routes))
            front_server.daemon_threads = True
            threading.Thread(target=front_server.serve_forever, daemon=True).start()
        for site in sites.values():
            if not wait_for(f"{site.url}/healthz"):
                raise RuntimeError(f"{site.name} did not start in the layout {layout}")
        yield sites
    finally:
        if front_server is not None:
            front_server.shutdown()
        if names:
            subprocess.run(  # noqa: S603
                [engine, "rm", "--force", *names],
                check=False,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )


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


def served_problems(layout: str, site: Site, docs_url: str) -> list[str]:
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
    problems += robots_problems(layout, site, robots, sitemaps, docs_url)
    # Only the sitemaps of this site are read here. The landing page also names the one of the docs.
    own = [address for address in sitemaps if owned(site, address)]
    pending, seen, pages = list(own), set(), set()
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
    linked: set[str] = set()
    for page in sorted(pages):
        status, text = get(page)
        if status != 200:
            problems.append(f"{where}: the sitemap lists {page}, which answered {status}")
            continue
        head = read_page(page, text)
        linked.update(head.alternates.values())
        linked.update(head.meta.get("og:image", []))
    # Every picture of a link preview and every language link of a head has to answer.
    for address in sorted(linked):
        status, _ = get(address)
        if status != 200:
            problems.append(f"{where}: {address} is named in a page head and answered {status}")
    return problems


def owned(site: Site, address: str) -> bool:
    """Whether a sitemap address belongs to this site and not to a neighbor on the same host."""
    path = urlsplit(address).path
    if not address.startswith(site.origin or f"http://localhost:{site.port}"):
        return False
    if site.base:
        return path.startswith(f"{site.base}/")
    return not path.startswith(("/docs/", "/app/"))


def robots_problems(
    layout: str, site: Site, robots: str, sitemaps: list[str], docs_url: str
) -> list[str]:
    """What the file server writes into robots.txt for the layout.

    The landing page names the sitemap of the documentation when both share one origin. No site
    disallows anything: a crawler that obeys Disallow never reads the noindex of the app.
    """
    where = f"{layout}: {site.name}"
    problems = [
        f"{where}: robots.txt has {line!r}" for line in robots.splitlines() if "Disallow" in line
    ]
    problems += [f"{where}: robots.txt has a placeholder" for _ in [0] if "__ss_" in robots]
    if site.name == "landing":
        docs = f"{docs_url}/sitemap_index.xml"
        named = [address for address in sitemaps if address.endswith("/sitemap_index.xml")]
        if layout == "paths" and docs not in named:
            problems.append(
                f"{where}: robots.txt does not name the docs sitemap {docs}: {sitemaps}"
            )
        if layout == "hosts" and named:
            problems.append(f"{where}: robots.txt names a sitemap of another host: {named}")
    return problems


def run_layout(engine: str, layout: str) -> list[str]:
    """Runs the checks of a layout against the running servers. Returns what failed."""
    failed: list[str] = []
    api = ThreadingHTTPServer(("127.0.0.1", 0), SignedOutApi)
    threading.Thread(target=api.serve_forever, daemon=True).start()
    try:
        with running(engine, layout, f"http://localhost:{api.server_port}") as sites:
            for name in ("landing", "docs"):
                for problem in served_problems(layout, sites[name], sites["docs"].url):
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


def main(argv: list[str]) -> int:
    if not Path(SITES_DIR / "landing").exists():
        print("seo_browser: run `python scripts/seo_sites.py build` first", file=sys.stderr)
        return 2
    failed: list[str] = []
    try:
        engine = container_engine()
    except ValueError as error:
        print(f"seo_browser: invalid COMPOSE command: {error}", file=sys.stderr)
        return 2
    for layout in LAYOUTS:
        failed += run_layout(engine, layout)
    for item in failed:
        print(f"seo_browser: failed: {item}", file=sys.stderr)
    if not failed:
        print("seo_browser: the three sites loaded under their policy in both layouts")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
