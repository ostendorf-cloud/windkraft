# SPDX-License-Identifier: Elastic-2.0
"""Starts the built image the way it ships and waits until it is healthy.

Runs the Compose profile `app` in a project of its own on free ports, waits
until the health checks of the server and app images succeed inside their
containers, until `/readyz` answers on the host and until the app answers
`/healthz`, `/config.json` and `/en-US/login` with its security headers and until
Chromium loads the login page without a policy violation. It does the same for the
documentation site and the landing page, which are static sites in the mode `site`.
It repeats the landing check without the documentation and repository links, then without
the legal links and then without an operator. Then it stops everything and removes the volumes.
It runs next to `task dev` and `task up`. A browser load is repeated when the network of the host
changed (`ERR_NETWORK_CHANGED`) and the only other findings are timeouts of the checks, up to
three runs in all.

After each Compose start, the check waits until no IPv6 address of the host is pending.
A new container gives its host interface an address that stays tentative for a moment, and
Chromium drops the requests that wait for a connection when the address becomes valid.

Usage:
    python scripts/image_run.py "<compose command>"
"""

from __future__ import annotations

import json
import os
import re
import shlex
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request
from collections.abc import Callable
from dataclasses import dataclass, field

TIMEOUT_SECONDS = 180.0
INTERVAL_SECONDS = 2.0
BROWSER_ATTEMPTS = 3
NETWORK_TIMEOUT_SECONDS = 10.0
NETWORK_INTERVAL_SECONDS = 0.2
# The IPv6 addresses of the host, on Linux. The flags of an address are the fifth column.
ADDRESSES_FILE = "/proc/net/if_inet6"
ADDRESS_TENTATIVE = 0x40
ADDRESS_DUPLICATE = 0x08
NETWORK_CHANGED = "image-csp: console error: Failed to load resource: net::ERR_NETWORK_CHANGED"
CHECK_TIMEOUT = re.compile(r"image-csp: [^:]+: (?:locator|page)\.\w+: Timeout \d+ms exceeded\.")
PAGE_TEXT = "image-csp:   page text:"


def compose_command(compose: str, project: str) -> list[str]:
    """Returns the Compose command with the project and the profile of the check."""
    return [*shlex.split(compose), "--project-name", project, "--profile", "app"]


def free_port() -> int:
    """Asks the system for a port nothing listens on."""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def address_pending(if_inet6: str) -> bool:
    """Tells whether the text of /proc/net/if_inet6 has an address that is not ready yet.

    An address whose duplicate check failed stays tentative forever, so it does not count.
    """
    for line in if_inet6.splitlines():
        columns = line.split()
        if len(columns) < 5:
            continue
        flags = int(columns[4], 16)
        if flags & ADDRESS_TENTATIVE and not flags & ADDRESS_DUPLICATE:
            return True
    return False


def network_settled(path: str = ADDRESSES_FILE) -> bool:
    """Tells whether no address of the host is pending. Without the file there is none."""
    try:
        with open(path, encoding="ascii") as file:
            return not address_pending(file.read())
    except FileNotFoundError:
        return True


def broken_by_network_change(stderr: str) -> bool:
    """Tells whether a change of the network can explain all findings of the browser script.

    One line has to be the network message, and every other line of the script has to be a
    check timeout or its page text. A timeout without the network message is a finding of
    its own. Only the lines of the script count, pnpm writes lines of its own.
    """
    lines = [line.rstrip() for line in stderr.splitlines()]
    found = [line for line in lines if line.startswith("image-csp: ")]
    return NETWORK_CHANGED in found and all(
        line == NETWORK_CHANGED or CHECK_TIMEOUT.fullmatch(line) or line.startswith(PAGE_TEXT)
        for line in found
    )


def run_browser(
    command: list[str],
    env: dict[str, str],
    attempts: int = BROWSER_ATTEMPTS,
    run: Callable[..., subprocess.CompletedProcess[str]] = subprocess.run,
) -> bool:
    """Runs a browser script and repeats it when a change of the network broke the load.

    See broken_by_network_change for what counts as such a load. Any other finding fails at
    once. A repeated run has to pass completely.
    """
    for attempt in range(1, attempts + 1):
        result = run(command, check=False, env=env, stderr=subprocess.PIPE, text=True)
        stderr = result.stderr or ""
        sys.stderr.write(stderr)
        if result.returncode == 0:
            return True
        if attempt == attempts or not broken_by_network_change(stderr):
            return False
        print(
            "image_run: the network of the host changed during the page load, "
            f"loading again (attempt {attempt + 1} of {attempts})",
            file=sys.stderr,
        )
    return False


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


# What an answer of the app has to show: (header, a part of its value).
APP_HEADERS = (
    ("Content-Security-Policy", "script-src 'self'"),
    ("Content-Security-Policy", "frame-ancestors 'none'"),
    ("X-Content-Type-Options", "nosniff"),
    ("Referrer-Policy", "same-origin"),
    ("Cross-Origin-Opener-Policy", "same-origin"),
)

Fetch = Callable[[str], tuple[int, dict[str, str], str]]


def app_problems(fetch: Fetch, api_url: str) -> list[str]:
    """Calls the app and returns what is wrong with its answers, empty when all is well."""
    problems: list[str] = []
    for path, body_part in (
        ("/healthz", '"ok"'),
        ("/config.json", api_url),
        ("/en-US/login", "__nuxt"),
    ):
        try:
            status, headers, body = fetch(path)
        except OSError as error:
            problems.append(f"{path}: {error}")
            continue
        lowered = {key.lower(): value for key, value in headers.items()}
        if status != 200:
            problems.append(f"{path}: status {status}")
        if body_part not in body:
            problems.append(f"{path}: the body lacks {body_part}")
        for name, part in APP_HEADERS:
            if part not in lowered.get(name.lower(), ""):
                problems.append(f"{path}: the header {name} lacks {part}")
        csp = lowered.get("content-security-policy", "")
        if "unsafe-inline" in csp or "unsafe-eval" in csp:
            problems.append(f"{path}: the policy allows unsafe code")
    return problems


# What an answer of the documentation site has to show: (path, status, a part of the body).
OLD_GUIDE = "set-up-a-runner-host-over-ssh"
DOCS_PAGES = (
    ("/healthz", 200, '"ok"'),
    # The root leads to the first page: the prerendered page names it in its refresh and its link.
    ("/", 200, "/getting-started/what-is-windkraft"),
    ("/de-DE", 200, "/de-DE/getting-started/what-is-windkraft"),
    ("/guides/run-a-runner", 200, "runner"),
    # The old address of a guide leads to the one that took it over.
    *(
        (f"{lang}/guides/{OLD_GUIDE}", 200, f"{lang}/guides/add-a-host-with-one-command")
        for lang in ("", "/de-DE")
    ),
    ("/llms.txt", 200, "windkraft"),
    ("/no-such-page", 404, ""),
)
DOCS_HEADERS = (
    ("Content-Security-Policy", "script-src 'self' 'wasm-unsafe-eval'"),
    ("Content-Security-Policy", "frame-ancestors 'none'"),
    ("X-Content-Type-Options", "nosniff"),
    ("Referrer-Policy", "same-origin"),
    ("Cross-Origin-Opener-Policy", "same-origin"),
)


# What an answer of the landing page has to show. The file server serves it in the mode site too.
LANDING_PAGES = (
    ("/healthz", 200, '"ok"'),
    ("/", 200, "ui-locale"),
    ("/imprint", 200, "/en-US/imprint"),
    ("/privacy", 200, "/en-US/privacy"),
    ("/en-US", 200, "State an idea. Approve one concept. Get merged pull requests."),
    ("/de-DE", 200, "Von der Idee zum gemergten Pull Request"),
    ("/robots.txt", 200, "Sitemap:"),
    ("/sitemap.xml", 200, "<urlset"),
    ("/no-such-page", 404, ""),
)


# The settings of the running images that the check sets, the same for the three images. The
# browser scripts read the two legal addresses from the same environment variables.
LEGAL_SETTINGS = {
    "imprint_url": "https://legal.example.test/imprint",
    "privacy_url": "https://legal.example.test/privacy",
}
LANDING_SETTINGS = {
    **LEGAL_SETTINGS,
    "docs_url": "https://docs.example.test",
    "repository_url": "https://git.example.test/org/windkraft",
}
LANDING_CASES = {
    "without documentation and repository": {"LANDING_DOCS_URL": "", "REPOSITORY_URL": ""},
    "without legal links": {"IMPRINT_URL": "", "PRIVACY_URL": ""},
    "without an operator": {"OPERATOR_NAME": ""},
}


def page_problems(fetch: Fetch, path: str, parts: list[str], absent: list[str]) -> list[str]:
    """Reads a page of a site and looks for the settings static-server wrote into it.

    The page has to hold every text in parts and none in absent. No placeholder of
    static-server may be left, and the page must not ask for a settings file.
    """
    try:
        status, _headers, body = fetch(path)
    except OSError as error:
        return [f"{path}: {error}"]
    problems = [] if status == 200 else [f"{path}: status {status}"]
    problems += [f"{path}: the body lacks {part}" for part in parts if part not in body]
    problems += [f"{path}: the body has {part}" for part in absent if part in body]
    if "__ss_" in body:
        problems.append(f"{path}: a placeholder is left in the body")
    return problems


def settings_problems(fetch: Fetch, path: str, want: dict[str, str]) -> list[str]:
    """Reads the generated settings file of an image and compares it with what the check set."""
    try:
        status, headers, body = fetch(path)
    except OSError as error:
        return [f"{path}: {error}"]
    problems: list[str] = []
    if status != 200:
        problems.append(f"{path}: status {status}")
    lowered = {key.lower(): value for key, value in headers.items()}
    if lowered.get("cache-control") != "no-cache":
        problems.append(f"{path}: Cache-Control is not no-cache")
    try:
        got = json.loads(body)
    except ValueError:
        return [*problems, f"{path}: the body is no JSON"]
    for key, value in want.items():
        if got.get(key) != value:
            problems.append(f"{path}: {key} is {got.get(key)!r}, want {value!r}")
    return problems


def docs_problems(fetch: Fetch) -> list[str]:
    """Calls the documentation site and returns what is wrong with its answers."""
    return site_problems(fetch, DOCS_PAGES)


def landing_problems(fetch: Fetch) -> list[str]:
    """Calls the landing page and returns what is wrong with its answers."""
    # The landing page runs no WebAssembly, so its manifest does not allow it.
    return site_problems(fetch, LANDING_PAGES, ("Content-Security-Policy", "script-src 'self'"))


def site_problems(
    fetch: Fetch,
    pages: tuple[tuple[str, int, str], ...],
    script_header: tuple[str, str] = DOCS_HEADERS[0],
) -> list[str]:
    """Calls a static site in the mode site and returns what is wrong with its answers.

    The fetch function returns the status of an error answer too. The site has to answer
    an unknown page with 404 and has to keep unsafe-inline and unsafe-eval out of its policy.
    WebAssembly is allowed for the search of the documentation, through 'wasm-unsafe-eval'.
    """
    problems: list[str] = []
    for path, want_status, body_part in pages:
        try:
            status, headers, body = fetch(path)
        except OSError as error:
            problems.append(f"{path}: {error}")
            continue
        lowered = {key.lower(): value for key, value in headers.items()}
        if status != want_status:
            problems.append(f"{path}: status {status}, want {want_status}")
        if body_part not in body:
            problems.append(f"{path}: the body lacks {body_part}")
        for name, part in (script_header, *DOCS_HEADERS[1:]):
            if part not in lowered.get(name.lower(), ""):
                problems.append(f"{path}: the header {name} lacks {part}")
        csp = lowered.get("content-security-policy", "").replace("'wasm-unsafe-eval'", "")
        if "unsafe-inline" in csp or "unsafe-eval" in csp:
            problems.append(f"{path}: the policy allows unsafe code")
    return problems


@dataclass
class LandingRun:
    name: str
    up: Callable[[], int]
    ready: Callable[[], bool]
    browser: Callable[[], bool]


@dataclass
class Steps:
    """What the check does to the outside world, replaceable in a test."""

    up: Callable[[], int]
    healthy: Callable[[], bool]
    ready: Callable[[], bool]
    logs: Callable[[], object]
    down: Callable[[], object]
    # Loads the app in a browser. True when it saw no policy violation.
    browser: Callable[[], bool] = field(default=lambda: True)
    # The documentation site answers as it should.
    docs_ready: Callable[[], bool] = field(default=lambda: True)
    # Loads the documentation site in a browser. True when it saw no policy violation.
    docs_browser: Callable[[], bool] = field(default=lambda: True)
    # The landing page answers as it should.
    landing_ready: Callable[[], bool] = field(default=lambda: True)
    # Loads the landing page in a browser. True when it saw no policy violation.
    landing_browser: Callable[[], bool] = field(default=lambda: True)
    # No address of the host is pending, so a browser can start.
    network_settled: Callable[[], bool] = field(default=lambda: True)
    landing_runs: list[LandingRun] = field(default_factory=list)


def check_image(
    steps: Steps,
    timeout: float = TIMEOUT_SECONDS,
    interval: float = INTERVAL_SECONDS,
    clock: Callable[[], float] = time.monotonic,
    sleep: Callable[[float], None] = time.sleep,
) -> int:
    """Runs the steps and always stops the project. Returns the exit code."""

    def wait_for_network() -> None:
        if not wait_until(
            steps.network_settled,
            NETWORK_TIMEOUT_SECONDS,
            NETWORK_INTERVAL_SECONDS,
            clock,
            sleep,
        ):
            # An interface that has nothing to do with the check must not fail it.
            print("image_run: an address of the host is still pending, going on", file=sys.stderr)

    try:
        if steps.up() != 0:
            print("image_run: compose up failed", file=sys.stderr)
            steps.logs()
            return 1
        healthy = wait_until(steps.healthy, timeout, interval, clock, sleep)
        if not healthy or not wait_until(steps.ready, timeout, interval, clock, sleep):
            print("image_run: the server did not become healthy", file=sys.stderr)
            steps.logs()
            return 1
        if not wait_until(steps.docs_ready, timeout, interval, clock, sleep):
            print("image_run: the documentation site did not answer as it should", file=sys.stderr)
            steps.logs()
            return 1
        if not wait_until(steps.landing_ready, timeout, interval, clock, sleep):
            print("image_run: the landing page did not answer as it should", file=sys.stderr)
            steps.logs()
            return 1
        wait_for_network()
        if not steps.browser():
            print("image_run: the browser found a problem with the app", file=sys.stderr)
            steps.logs()
            return 1
        if not steps.docs_browser():
            print(
                "image_run: the browser found a problem with the documentation site",
                file=sys.stderr,
            )
            steps.logs()
            return 1
        if not steps.landing_browser():
            print(
                "image_run: the browser found a problem with the landing page",
                file=sys.stderr,
            )
            steps.logs()
            return 1
        for run in steps.landing_runs:
            print(f"image_run: checking landing page {run.name}", flush=True)
            if run.up() != 0:
                problem = "compose up failed"
            elif not wait_until(run.ready, timeout, interval, clock, sleep):
                problem = "the page did not become ready"
            else:
                wait_for_network()
                if run.browser():
                    continue
                problem = "the browser found a problem"
            print(f"image_run: landing page {run.name}: {problem}", file=sys.stderr)
            steps.logs()
            return 1
        print("image_run: the image is healthy and ready")
        return 0
    finally:
        steps.down()


def real_steps(compose: str) -> Steps:
    """The steps against a real container engine, on free ports."""
    base = compose_command(compose, f"windkraft-image-run-{os.getpid()}")
    api_port = free_port()
    env = {
        **os.environ,
        "API_PORT": str(api_port),
        "METRICS_PORT": str(free_port()),
        "POSTGRES_PORT": str(free_port()),
        "GITHUB_STUB_PORT": str(free_port()),
        # The settings of the running images. Compose passes them to the app, the documentation
        # and the landing page, and the browser scripts expect the links they make.
        "IMPRINT_URL": LEGAL_SETTINGS["imprint_url"],
        "PRIVACY_URL": LEGAL_SETTINGS["privacy_url"],
        "LANDING_DOCS_URL": LANDING_SETTINGS["docs_url"],
        "REPOSITORY_URL": LANDING_SETTINGS["repository_url"],
        "OPERATOR_NAME": "Müller und Söhne",
        "OPERATOR_STREET": "Musterstraße 1",
        "OPERATOR_CITY": "Köln",
    }
    ready_url = f"http://127.0.0.1:{api_port}/readyz"
    app_port = free_port()
    env["APP_PORT"] = str(app_port)
    docs_port = free_port()
    env["DOCS_PORT"] = str(docs_port)
    landing_port = free_port()
    env["LANDING_PORT"] = str(landing_port)
    api_url = f"http://localhost:{api_port}"

    def run(arguments: list[str]) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [*base, *arguments], check=False, capture_output=True, text=True, env=env
        )

    def fetch_url(url: str) -> tuple[int, dict[str, str], str]:
        with urllib.request.urlopen(url, timeout=3) as response:  # noqa: S310
            return response.status, dict(response.headers), response.read().decode()

    def fetch_app(path: str) -> tuple[int, dict[str, str], str]:
        return fetch_url(f"http://127.0.0.1:{app_port}{path}")

    def fetch_docs(path: str) -> tuple[int, dict[str, str], str]:
        try:
            return fetch_url(f"http://127.0.0.1:{docs_port}{path}")
        except urllib.error.HTTPError as error:
            return error.code, dict(error.headers), error.read().decode()

    def fetch_landing(path: str) -> tuple[int, dict[str, str], str]:
        try:
            return fetch_url(f"http://127.0.0.1:{landing_port}{path}")
        except urllib.error.HTTPError as error:
            return error.code, dict(error.headers), error.read().decode()

    def landing_ready() -> bool:
        # The file server writes the settings into the page: the links are in the HTML.
        problems = [
            *landing_problems(fetch_landing),
            *page_problems(
                fetch_landing, "/en-US", list(LANDING_SETTINGS.values()), ["site-config.json"]
            ),
        ]
        for problem in problems:
            print(f"image_run: {problem}", file=sys.stderr)
        return not problems

    def landing_browser(settings: dict[str, str]) -> bool:
        # Chromium loads both languages, switches the language and the theme, and reports policy
        # violations and requests to other origins.
        command = [
            "pnpm", "--filter", "@windkraft/landing", "exec",
            "node", "scripts/image-csp.ts", f"http://localhost:{landing_port}",
        ]  # fmt: skip
        return run_browser(command, settings)

    def landing_run(name: str, case: dict[str, str]) -> LandingRun:
        settings = {**env, **case}
        command = [*base, "up", "--detach", "--no-deps", "landing"]
        return LandingRun(
            name=name,
            up=lambda: subprocess.run(command, env=settings, check=False).returncode,
            ready=lambda: not landing_problems(fetch_landing),
            browser=lambda: landing_browser(settings),
        )

    def docs_ready() -> bool:
        problems = [
            *docs_problems(fetch_docs),
            *page_problems(
                fetch_docs,
                "/guides/run-a-runner",
                list(LEGAL_SETTINGS.values()),
                ["site-config.json"],
            ),
        ]
        for problem in problems:
            print(f"image_run: {problem}", file=sys.stderr)
        return not problems

    def docs_browser() -> bool:
        # Chromium loads the site, searches it and reports policy violations and other origins.
        command = [
            "pnpm", "--filter", "@windkraft/docs", "exec",
            "node", "scripts/image-csp.ts", f"http://localhost:{docs_port}",
        ]  # fmt: skip
        return run_browser(command, env)

    def host_ready() -> bool:
        try:
            with urllib.request.urlopen(ready_url, timeout=3) as response:  # noqa: S310
                if response.status != 200:
                    return False
        except OSError:
            return False
        problems = [
            *app_problems(fetch_app, api_url),
            *settings_problems(fetch_app, "/config.json", LEGAL_SETTINGS),
        ]
        for problem in problems:
            print(f"image_run: {problem}", file=sys.stderr)
        return not problems

    def browser() -> bool:
        # Chromium loads the login page and reports policy violations and console errors.
        command = [
            "pnpm", "--filter", "@windkraft/app", "exec",
            "node", "e2e/image-csp.ts", f"http://localhost:{app_port}",
        ]  # fmt: skip
        return run_browser(command, env)

    return Steps(
        up=lambda: (
            subprocess.run([*base, "up", "--build", "--detach"], check=False, env=env).returncode
        ),
        # The health check of the image, run inside the container.
        healthy=lambda: (
            run(["exec", "-T", "server", "/server", "healthcheck"]).returncode == 0
            and run(["exec", "-T", "app", "/static-server", "healthcheck"]).returncode == 0
            and run(["exec", "-T", "docs", "/static-server", "healthcheck"]).returncode == 0
            and run(["exec", "-T", "landing", "/static-server", "healthcheck"]).returncode == 0
        ),
        ready=host_ready,
        browser=browser,
        docs_ready=docs_ready,
        docs_browser=docs_browser,
        landing_ready=landing_ready,
        landing_browser=lambda: landing_browser(env),
        landing_runs=[landing_run(name, case) for name, case in LANDING_CASES.items()],
        network_settled=network_settled,
        logs=lambda: subprocess.run([*base, "logs"], check=False, env=env),
        down=lambda: subprocess.run([*base, "down", "--volumes"], check=False, env=env),
    )


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: image_run.py <compose command>", file=sys.stderr)
        return 2
    return check_image(real_steps(argv[1]))


if __name__ == "__main__":
    sys.exit(main(sys.argv))
