# SPDX-License-Identifier: Elastic-2.0
"""Tests of the image run check, with the container engine replaced."""

import contextlib
import io
import json
import socket
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import image_run  # noqa: E402

NET = image_run.NETWORK_CHANGED

PAGE = (
    "image-csp:   page text: English This page cannot be shown Try again. If the problem stays, "
    "contact the person who runs windkraft. Try again Go to the inbox"
)
# The lines of a run in which a change of the network broke the load and the checks after it.
FOLLOW_UPS = (
    "image-csp: the page with a person signed in: locator.waitFor: Timeout 10000ms exceeded.\n"
    f"{PAGE}\n"
    "image-csp: the menu: locator.click: Timeout 30000ms exceeded.\n"
    f"{PAGE}\n"
    "image-csp: the dialog: locator.click: Timeout 30000ms exceeded.\n"
    f"{PAGE}\n"
    "image-csp: the toast: locator.fill: Timeout 30000ms exceeded.\n"
    f"{PAGE}\n"
)
LOG = f"{NET}\n{NET}\n{FOLLOW_UPS}"


class BrokenByNetworkChangeTest(unittest.TestCase):
    def test_only_the_network_line(self) -> None:
        noise = "Progress: resolved 1\nError: ERR_PNPM_RECURSIVE_EXEC_FIRST_FAIL\n"
        self.assertTrue(image_run.broken_by_network_change(f"{NET}\n{noise}{NET}\n"))

    def test_with_a_csp_violation(self) -> None:
        err = f"{NET}\nimage-csp: CSP violation: x\n"
        self.assertFalse(image_run.broken_by_network_change(err))

    def test_with_a_missing_page(self) -> None:
        self.assertFalse(
            image_run.broken_by_network_change(f"{NET}\nimage-csp: /en-US/login answered 404\n")
        )

    def test_other_console_error(self) -> None:
        self.assertFalse(image_run.broken_by_network_change("image-csp: console error: boom\n"))

    def test_no_script_line(self) -> None:
        self.assertFalse(
            image_run.broken_by_network_change("Error: ERR_PNPM_RECURSIVE_EXEC_FIRST_FAIL")
        )

    def test_with_check_timeouts_and_page_texts(self) -> None:
        self.assertTrue(image_run.broken_by_network_change(LOG))

    def test_timeouts_without_the_network_line(self) -> None:
        self.assertFalse(image_run.broken_by_network_change(FOLLOW_UPS))

    def test_timeouts_and_a_csp_violation(self) -> None:
        err = f"{LOG}image-csp: console error: CSP violation: x\n"
        self.assertFalse(image_run.broken_by_network_change(err))

    def test_other_error_that_names_a_timeout(self) -> None:
        err = f"{NET}\nimage-csp: console error: Timeout\n"
        self.assertFalse(image_run.broken_by_network_change(err))

    def test_the_app_that_never_started(self) -> None:
        timeout = (
            "image-csp: the login page: locator.waitFor: Timeout 10000ms exceeded.\n"
            "image-csp:   page text: (empty) (http://localhost:3000/en-US/login)\n"
        )
        self.assertTrue(image_run.broken_by_network_change(f"{NET}\n{timeout}"))
        self.assertFalse(image_run.broken_by_network_change(timeout))


def address_line(flags: str) -> str:
    return f"fe80000000000000559c7d1499f8de8d 02 40 20 {flags}     veth0\n"


class NetworkSettledTest(unittest.TestCase):
    def test_no_address(self) -> None:
        self.assertFalse(image_run.address_pending(""))

    def test_a_valid_address(self) -> None:
        self.assertFalse(image_run.address_pending(address_line("80")))

    def test_a_tentative_address(self) -> None:
        self.assertTrue(image_run.address_pending(address_line("c0")))

    def test_an_address_with_a_failed_duplicate_check(self) -> None:
        self.assertFalse(image_run.address_pending(address_line("c8")))

    def test_one_of_several_is_tentative(self) -> None:
        text = address_line("80") + address_line("c0") + address_line("80")
        self.assertTrue(image_run.address_pending(text))

    def test_reads_the_file(self) -> None:
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "if_inet6"
            path.write_text(address_line("c0"), encoding="ascii")
            self.assertFalse(image_run.network_settled(str(path)))

    def test_a_missing_file_is_settled(self) -> None:
        with tempfile.TemporaryDirectory() as folder:
            self.assertTrue(image_run.network_settled(str(Path(folder) / "none")))


class RunBrowserTest(unittest.TestCase):
    def run_it(self, results: list[tuple[int, str]]) -> tuple[bool, int, str]:
        calls: list[list[str]] = []

        def fake(command: list[str], **_: object) -> subprocess.CompletedProcess[str]:
            code, err = results[len(calls)]
            calls.append(command)
            return subprocess.CompletedProcess(command, code, None, err)

        captured = io.StringIO()
        with contextlib.redirect_stderr(captured):
            ok = image_run.run_browser(["x"], {}, run=fake)
        return ok, len(calls), captured.getvalue()

    def test_success_at_once(self) -> None:
        self.assertEqual(self.run_it([(0, "")])[:2], (True, 1))

    def test_network_error_then_success(self) -> None:
        ok, runs, log = self.run_it([(1, NET + "\n"), (0, "")])
        self.assertEqual((ok, runs), (True, 2))
        self.assertIn("loading again (attempt 2 of 3)", log)
        self.assertIn(NET, log)

    def test_network_error_and_another(self) -> None:
        err = f"{NET}\nimage-csp: CSP violation: x\n"
        self.assertEqual(self.run_it([(1, err)])[:2], (False, 1))

    def test_timeouts_then_success(self) -> None:
        self.assertEqual(self.run_it([(1, LOG), (0, "")])[:2], (True, 2))

    def test_timeouts_then_csp_violation(self) -> None:
        err = "image-csp: CSP violation: x\n"
        self.assertEqual(self.run_it([(1, LOG), (1, err)])[:2], (False, 2))

    def test_timeouts_every_run(self) -> None:
        self.assertEqual(self.run_it([(1, LOG)] * 3)[:2], (False, 3))

    def test_network_error_every_run(self) -> None:
        ok, runs, _ = self.run_it([(1, NET + "\n")] * 3)
        self.assertEqual((ok, runs), (False, 3))

    def test_another_error_only(self) -> None:
        self.assertEqual(self.run_it([(1, "image-csp: console error: boom\n")])[:2], (False, 1))


class FakeClock:
    def __init__(self) -> None:
        self.now = 0.0
        self.sleeps: list[float] = []

    def clock(self) -> float:
        return self.now

    def sleep(self, seconds: float) -> None:
        self.sleeps.append(seconds)
        self.now += seconds


class FakeSteps:
    """Records the calls of check_image."""

    def __init__(self, up: int = 0, healthy: bool = True, ready: bool = True) -> None:
        self.calls: list[str] = []
        self._up, self._healthy, self._ready = up, healthy, ready

    def steps(self) -> image_run.Steps:
        return image_run.Steps(
            up=self.up,
            healthy=lambda: self.record("healthy", self._healthy),
            ready=lambda: self.record("ready", self._ready),
            logs=lambda: self.calls.append("logs"),
            down=lambda: self.calls.append("down"),
        )

    def up(self) -> int:
        self.calls.append("up")
        return self._up

    def record(self, name: str, value: bool) -> bool:
        self.calls.append(name)
        return value


class WaitUntilTest(unittest.TestCase):
    def test_returns_true_when_the_check_passes_later(self) -> None:
        fake = FakeClock()
        answers = iter([False, False, True])
        result = image_run.wait_until(lambda: next(answers), 10, 2, fake.clock, fake.sleep)
        self.assertTrue(result)
        self.assertEqual(fake.sleeps, [2, 2])

    def test_returns_false_after_the_timeout(self) -> None:
        fake = FakeClock()
        result = image_run.wait_until(lambda: False, 5, 2, fake.clock, fake.sleep)
        self.assertFalse(result)
        self.assertGreaterEqual(fake.now, 5)

    def test_checks_once_when_it_passes_at_once(self) -> None:
        fake = FakeClock()
        self.assertTrue(image_run.wait_until(lambda: True, 5, 2, fake.clock, fake.sleep))
        self.assertEqual(fake.sleeps, [])


class CheckImageTest(unittest.TestCase):
    def run_check(self, fake: FakeSteps) -> int:
        clock = FakeClock()
        return image_run.check_image(fake.steps(), 6, 2, clock.clock, clock.sleep)

    def test_success_stops_the_project(self) -> None:
        fake = FakeSteps()
        self.assertEqual(self.run_check(fake), 0)
        self.assertEqual(fake.calls, ["up", "healthy", "ready", "down"])

    def test_a_docs_browser_problem_fails_and_stops_the_project(self) -> None:
        fake = FakeSteps()
        steps = fake.steps()
        steps.docs_browser = lambda: False
        self.assertEqual(image_run.check_image(steps, 10, 1, FakeClock().clock, lambda _: None), 1)
        self.assertEqual(fake.calls[-2:], ["logs", "down"])

    def test_a_landing_browser_problem_fails_and_stops_the_project(self) -> None:
        fake = FakeSteps()
        steps = fake.steps()
        steps.landing_browser = lambda: False
        self.assertEqual(image_run.check_image(steps, 10, 1, FakeClock().clock, lambda _: None), 1)
        self.assertEqual(fake.calls[-2:], ["logs", "down"])

    def test_landing_runs_wait_for_the_network_in_order(self) -> None:
        fake = FakeSteps()
        steps = fake.steps()
        steps.landing_browser = lambda: fake.record("landing", True)
        steps.network_settled = lambda: fake.record("network", True)

        def extra(name: str) -> image_run.LandingRun:
            def up() -> int:
                fake.calls.append(name)
                return 0

            return image_run.LandingRun(
                name, up, lambda: fake.record("ready", True), lambda: fake.record("browser", True)
            )

        steps.landing_runs = [extra("first"), extra("second")]
        self.assertEqual(image_run.check_image(steps), 0)
        self.assertEqual(
            fake.calls[3:],
            ["network", "landing"]
            + ["first", "ready", "network", "browser"]
            + ["second", "ready", "network", "browser", "down"],
        )

    def test_failed_landing_run_logs_and_stops(self) -> None:
        for failure in ("up", "ready", "browser"):
            with self.subTest(failure=failure):
                fake = FakeSteps()
                steps = fake.steps()
                clock = FakeClock()
                steps.landing_runs = [
                    image_run.LandingRun(
                        "without legal links",
                        Mock(return_value=int(failure == "up")),
                        Mock(return_value=failure != "ready"),
                        Mock(return_value=failure != "browser"),
                    )
                ]
                with contextlib.redirect_stderr(io.StringIO()) as errors:
                    result = image_run.check_image(steps, 6, 2, clock.clock, clock.sleep)
                self.assertEqual(result, 1)
                self.assertIn("without legal links", errors.getvalue())
                self.assertEqual(fake.calls[-2:], ["logs", "down"])

    def test_extra_runs_restart_only_landing_with_matching_browser_settings(self) -> None:
        with patch.dict("os.environ", {}, clear=True):
            steps = image_run.real_steps("docker compose")
        with (
            patch("image_run.run_browser", return_value=True) as browser,
            patch("image_run.subprocess.run") as compose,
        ):
            compose.return_value.returncode = 0
            self.assertTrue(steps.landing_browser())
            original = browser.call_args.args[1]
            self.assertEqual(len(steps.landing_runs), 3)
            for run, empty in zip(
                steps.landing_runs,
                [
                    ("LANDING_DOCS_URL", "REPOSITORY_URL"),
                    ("IMPRINT_URL", "PRIVACY_URL"),
                    ("OPERATOR_NAME",),
                ],
                strict=True,
            ):
                self.assertEqual(run.up(), 0)
                self.assertTrue(run.browser())
                expected = {**original, **dict.fromkeys(empty, "")}
                self.assertEqual(
                    compose.call_args.args[0][-4:], ["up", "--detach", "--no-deps", "landing"]
                )
                self.assertEqual(compose.call_args.kwargs["env"], expected)
                self.assertEqual(browser.call_args.args[1], expected)

    def test_a_landing_page_that_never_answers_fails(self) -> None:
        fake = FakeSteps()
        steps = fake.steps()
        steps.landing_ready = lambda: False
        clock = FakeClock()
        self.assertEqual(image_run.check_image(steps, 6, 2, clock.clock, clock.sleep), 1)
        self.assertEqual(fake.calls[-2:], ["logs", "down"])

    def test_a_browser_problem_fails_and_stops_the_project(self) -> None:
        fake = FakeSteps()
        steps = fake.steps()
        steps.browser = lambda: fake.record("browser", False)
        clock = FakeClock()
        self.assertEqual(image_run.check_image(steps, 6, 2, clock.clock, clock.sleep), 1)
        self.assertEqual(fake.calls[-3:], ["browser", "logs", "down"])

    def test_the_browser_starts_after_the_network_settled(self) -> None:
        fake = FakeSteps()
        steps = fake.steps()
        answers = iter([False, False, True])
        steps.network_settled = lambda: fake.record("network_settled", next(answers))
        steps.browser = lambda: fake.record("browser", True)
        clock = FakeClock()
        self.assertEqual(image_run.check_image(steps, 6, 2, clock.clock, clock.sleep), 0)
        self.assertEqual(fake.calls[-5:], ["network_settled"] * 3 + ["browser", "down"])
        self.assertEqual(clock.sleeps, [image_run.NETWORK_INTERVAL_SECONDS] * 2)

    def test_the_browser_starts_when_the_network_never_settles(self) -> None:
        fake = FakeSteps()
        steps = fake.steps()
        steps.network_settled = lambda: False
        steps.browser = lambda: fake.record("browser", True)
        clock = FakeClock()
        captured = io.StringIO()
        with contextlib.redirect_stderr(captured):
            code = image_run.check_image(steps, 6, 2, clock.clock, clock.sleep)
        self.assertEqual(code, 0)
        self.assertIn("browser", fake.calls)
        self.assertIn("image_run: an address of the host is still pending", captured.getvalue())
        self.assertGreaterEqual(clock.now, image_run.NETWORK_TIMEOUT_SECONDS)

    def test_failed_up_stops_the_project_and_never_waits(self) -> None:
        fake = FakeSteps(up=1)
        self.assertEqual(self.run_check(fake), 1)
        self.assertEqual(fake.calls, ["up", "logs", "down"])

    def test_never_healthy_prints_the_logs_and_stops_the_project(self) -> None:
        fake = FakeSteps(healthy=False)
        self.assertEqual(self.run_check(fake), 1)
        self.assertNotIn("ready", fake.calls)
        self.assertEqual(fake.calls[-2:], ["logs", "down"])

    def test_healthy_but_never_ready_fails(self) -> None:
        fake = FakeSteps(ready=False)
        self.assertEqual(self.run_check(fake), 1)
        self.assertEqual(fake.calls[-2:], ["logs", "down"])


GOOD_HEADERS = {
    "Content-Security-Policy": (
        "default-src 'self'; script-src 'self' 'sha256-x'; frame-ancestors 'none'"
    ),
    "X-Content-Type-Options": "nosniff",
    "Referrer-Policy": "same-origin",
    "Cross-Origin-Opener-Policy": "same-origin",
}
API = "http://localhost:8080"


def good_fetch(path: str) -> tuple[int, dict[str, str], str]:
    bodies = {
        "/healthz": '{"status":"ok"}',
        "/config.json": '{"api_url":"' + API + '"}',
        "/en-US/login": '<div id="__nuxt"></div>',
    }
    return 200, dict(GOOD_HEADERS), bodies[path]


DOCS_CSP = (
    "default-src 'self'; script-src 'self' 'wasm-unsafe-eval' 'sha256-x'; frame-ancestors 'none'"
)


def good_docs_fetch(path: str) -> tuple[int, dict[str, str], str]:
    headers = {**GOOD_HEADERS, "Content-Security-Policy": DOCS_CSP}
    bodies = {
        "/healthz": '{"status":"ok"}',
        "/": '<a href="/getting-started/what-is-windkraft">',
        "/de-DE": '<a href="/de-DE/getting-started/what-is-windkraft">',
        "/guides/run-a-runner": "a runner",
        "/guides/set-up-a-runner-host-over-ssh": "url=/guides/add-a-host-with-one-command",
        "/de-DE/guides/set-up-a-runner-host-over-ssh": (
            "url=/de-DE/guides/add-a-host-with-one-command"
        ),
        "/llms.txt": "# windkraft",
        "/no-such-page": "not found",
    }
    return (404 if path == "/no-such-page" else 200), headers, bodies[path]


class DocsProblemsTest(unittest.TestCase):
    def test_a_good_site_has_no_problems(self) -> None:
        self.assertEqual(image_run.docs_problems(good_docs_fetch), [])

    def test_a_page_that_answers_200_for_an_unknown_path_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            _, headers, body = good_docs_fetch(path)
            return 200, headers, body

        self.assertEqual(image_run.docs_problems(fetch), ["/no-such-page: status 200, want 404"])

    def test_wasm_is_allowed_but_unsafe_code_is_not(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            status, headers, body = good_docs_fetch(path)
            headers["Content-Security-Policy"] = DOCS_CSP + "; style-src 'unsafe-inline'"
            return status, headers, body

        self.assertEqual(len(image_run.docs_problems(fetch)), len(image_run.DOCS_PAGES))

    def test_a_policy_without_wasm_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            status, headers, body = good_docs_fetch(path)
            headers["Content-Security-Policy"] = (
                "default-src 'self'; script-src 'self'; frame-ancestors 'none'"
            )
            return status, headers, body

        self.assertEqual(len(image_run.docs_problems(fetch)), len(image_run.DOCS_PAGES))

    def test_a_connection_error_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            raise ConnectionRefusedError("refused")

        self.assertEqual(len(image_run.docs_problems(fetch)), len(image_run.DOCS_PAGES))


def good_landing_fetch(path: str) -> tuple[int, dict[str, str], str]:
    headers = {**GOOD_HEADERS, "Content-Security-Policy": DOCS_CSP}
    bodies = {
        "/healthz": '{"status":"ok"}',
        "/": "<script>localStorage.getItem('ui-locale')</script>",
        "/imprint": '<a href="/en-US/imprint">English</a>',
        "/privacy": '<a href="/en-US/privacy">English</a>',
        "/en-US": "State an idea. Approve one concept. Get merged pull requests.",
        "/de-DE": "Von der Idee zum gemergten Pull Request",
        "/robots.txt": "Sitemap: https://windkraft.dev/sitemap.xml",
        "/sitemap.xml": "<urlset></urlset>",
        "/no-such-page": "not found",
    }
    return (404 if path == "/no-such-page" else 200), headers, bodies[path]


class LandingProblemsTest(unittest.TestCase):
    def test_the_expected_headlines_are_those_of_the_landing_page(self) -> None:
        wanted = {path: part for path, _status, part in image_run.LANDING_PAGES}
        for locale in ("en-US", "de-DE"):
            file = ROOT / "apps" / "landing" / "i18n" / "locales" / f"{locale}.json"
            messages = json.loads(file.read_text(encoding="utf-8"))
            self.assertEqual(wanted[f"/{locale}"], messages["hero"]["title"])

    def test_a_good_landing_page_has_no_problems(self) -> None:
        self.assertEqual(image_run.landing_problems(good_landing_fetch), [])

    def test_a_missing_page_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            status, headers, body = good_landing_fetch(path)
            return (404, headers, body) if path == "/de-DE" else (status, headers, body)

        self.assertEqual(image_run.landing_problems(fetch), ["/de-DE: status 404, want 200"])

    def test_unsafe_code_in_the_policy_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            status, headers, body = good_landing_fetch(path)
            headers["Content-Security-Policy"] = DOCS_CSP + "; script-src 'unsafe-inline'"
            return status, headers, body

        self.assertEqual(len(image_run.landing_problems(fetch)), len(image_run.LANDING_PAGES))


class SettingsProblemsTest(unittest.TestCase):
    def fetch_with(self, body: str, status: int = 200, cache: str = "no-cache") -> image_run.Fetch:
        return lambda path: (status, {"Cache-Control": cache}, body)

    def test_a_file_with_the_settings_has_no_problems(self) -> None:
        body = '{"imprint_url":"https://legal.example.test/imprint",'
        body += '"privacy_url":"https://legal.example.test/privacy"}'
        problems = image_run.settings_problems(
            self.fetch_with(body), "/site-config.json", image_run.LEGAL_SETTINGS
        )
        self.assertEqual(problems, [])

    def test_a_missing_value_is_reported(self) -> None:
        problems = image_run.settings_problems(
            self.fetch_with("{}"), "/config.json", image_run.LEGAL_SETTINGS
        )
        self.assertEqual(len(problems), 2)
        self.assertIn("imprint_url", problems[0])

    def test_a_wrong_status_cache_and_body_are_reported(self) -> None:
        want = image_run.LEGAL_SETTINGS
        self.assertTrue(image_run.settings_problems(self.fetch_with("{}", status=404), "/x", want))
        self.assertTrue(
            image_run.settings_problems(self.fetch_with("{}", cache="max-age=60"), "/x", {})
        )
        self.assertEqual(
            image_run.settings_problems(self.fetch_with("<html>"), "/x", want),
            ["/x: the body is no JSON"],
        )

    def test_a_connection_error_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            raise ConnectionRefusedError("refused")

        self.assertEqual(len(image_run.settings_problems(fetch, "/x", {})), 1)


class PageProblemsTest(unittest.TestCase):
    def fetch_with(self, body: str, status: int = 200) -> image_run.Fetch:
        return lambda path: (status, {}, body)

    def test_a_page_with_the_links_has_no_problems(self) -> None:
        body = '<a href="https://legal.example.test/imprint">Imprint</a>'
        problems = image_run.page_problems(
            self.fetch_with(body),
            "/en-US",
            ["https://legal.example.test/imprint"],
            ["site-config.json"],
        )
        self.assertEqual(problems, [])

    def test_a_missing_link_a_placeholder_and_a_settings_file_are_reported(self) -> None:
        body = '<a href="https://__ss_imprint_url__.invalid">x</a> site-config.json'
        problems = image_run.page_problems(
            self.fetch_with(body),
            "/en-US",
            ["https://legal.example.test/imprint"],
            ["site-config.json"],
        )
        self.assertEqual(len(problems), 3)

    def test_a_wrong_status_is_reported(self) -> None:
        self.assertTrue(image_run.page_problems(self.fetch_with("", status=404), "/x", [], []))


class AppProblemsTest(unittest.TestCase):
    def test_a_good_app_has_no_problems(self) -> None:
        self.assertEqual(image_run.app_problems(good_fetch, API), [])

    def test_a_wrong_status_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            status, headers, body = good_fetch(path)
            return (404 if path == "/en-US/login" else status), headers, body

        self.assertEqual(image_run.app_problems(fetch, API), ["/en-US/login: status 404"])

    def test_a_missing_header_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            status, headers, body = good_fetch(path)
            headers.pop("Referrer-Policy")
            return status, headers, body

        problems = image_run.app_problems(fetch, API)
        self.assertEqual(len(problems), 3)
        self.assertIn("Referrer-Policy", problems[0])

    def test_unsafe_code_in_the_policy_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            status, headers, body = good_fetch(path)
            headers["Content-Security-Policy"] += "; script-src 'self' 'unsafe-inline'"
            return status, headers, body

        self.assertEqual(len(image_run.app_problems(fetch, API)), 3)

    def test_a_wrong_api_url_is_reported(self) -> None:
        problems = image_run.app_problems(good_fetch, "http://other:1")
        self.assertEqual(problems, ["/config.json: the body lacks http://other:1"])

    def test_a_connection_error_is_reported(self) -> None:
        def fetch(path: str) -> tuple[int, dict[str, str], str]:
            raise ConnectionRefusedError("refused")

        self.assertEqual(len(image_run.app_problems(fetch, API)), 3)


class ComposeCommandTest(unittest.TestCase):
    def test_splits_the_command_and_adds_project_and_profile(self) -> None:
        self.assertEqual(
            image_run.compose_command("podman compose", "p1"),
            ["podman", "compose", "--project-name", "p1", "--profile", "app"],
        )


class FreePortTest(unittest.TestCase):
    def test_the_port_can_be_bound(self) -> None:
        port = image_run.free_port()
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
            sock.bind(("127.0.0.1", port))


class MainTest(unittest.TestCase):
    def test_wrong_usage_returns_two(self) -> None:
        self.assertEqual(image_run.main(["image_run.py"]), 2)


if __name__ == "__main__":
    unittest.main()
