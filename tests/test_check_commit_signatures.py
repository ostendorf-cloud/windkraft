# SPDX-License-Identifier: Elastic-2.0
"""Tests of the signature check, on recorded API responses. No test reaches the network."""

import contextlib
import http.client
import io
import json
import sys
import tempfile
import unittest
import urllib.error
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import check_commit_signatures as signatures  # noqa: E402


def entry(sha: str, verified: bool, reason: str = "valid") -> dict:
    """The part of a pulls/{number}/commits item the check reads."""
    return {
        "sha": sha,
        "commit": {"verification": {"verified": verified, "reason": reason}},
    }


class Environment(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.event = Path(self.directory.name) / "event.json"
        self.event.write_text(json.dumps({"pull_request": {"number": 7}}), encoding="utf-8")
        self.environment = {
            "GITHUB_EVENT_NAME": "pull_request",
            "GITHUB_EVENT_PATH": str(self.event),
            "GITHUB_REPOSITORY": "example/repo",
            "GITHUB_TOKEN": "token",
        }

    def run_check(self, fetch=None):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            status = signatures.run(self.environment, fetch)
        return status, out.getvalue(), err.getvalue()


class Verification(Environment):
    def test_all_verified_passes(self):
        status, _, err = self.run_check(lambda url: [entry("a" * 40, True), entry("b" * 40, True)])
        self.assertEqual((status, err), (0, ""))

    def test_an_unverified_commit_fails_and_names_the_reason(self):
        commits = [entry("a" * 40, True), entry("b" * 40, False, "unsigned")]
        status, _, err = self.run_check(lambda url: commits)
        self.assertEqual(status, 1)
        self.assertIn("bbbbbbbbbbbb", err)
        self.assertIn("unsigned", err)
        self.assertNotIn("aaaaaaaaaaaa", err)

    def test_a_commit_without_verification_data_fails(self):
        status, _, _ = self.run_check(lambda url: [{"sha": "c" * 40, "commit": {}}])
        self.assertEqual(status, 1)

    def test_the_url_names_the_repository_and_the_pull_request(self):
        urls = []

        def fetch(url):
            urls.append(url)
            return []

        self.run_check(fetch)
        self.assertEqual(
            urls,
            ["https://api.github.com/repos/example/repo/pulls/7/commits?per_page=100&page=1"],
        )

    def test_every_page_is_read(self):
        pages = {
            1: [entry(f"{n:040d}", True) for n in range(100)],
            2: [entry("f" * 40, False, "gpgverify_error")],
        }

        def fetch(url):
            return pages[int(url.rsplit("=", 1)[1])]

        status, _, err = self.run_check(fetch)
        self.assertEqual(status, 1)
        self.assertIn("ffffffffffff", err)

    def test_an_unreadable_response_is_status_two(self):
        def fetch(url):
            raise ValueError("bad json")

        status, _, err = self.run_check(fetch)
        self.assertEqual(status, 2)
        self.assertIn("cannot read", err)


class CutOff(io.BytesIO):
    """A response whose connection breaks while the body is read."""

    def read(self, size=-1):
        raise http.client.IncompleteRead(b"[")


def http_error(code: int) -> urllib.error.HTTPError:
    return urllib.error.HTTPError("https://example.invalid/a", code, "error", {}, None)


def page(*entries: dict) -> io.BytesIO:
    return io.BytesIO(json.dumps(list(entries)).encode())


class Retry(Environment):
    def setUp(self):
        super().setUp()
        self.queue = []
        self.requests = 0
        self.pauses = []

    def open_url(self, request, timeout):
        self.requests += 1
        item = self.queue.pop(0)
        if isinstance(item, Exception):
            raise item
        return item

    def fetch(self, url):
        return signatures.fetch_page(url, "token", self.open_url, self.pauses.append)

    def fetch_with(self, *queue):
        self.queue, self.requests, self.pauses = list(queue), 0, []
        with contextlib.redirect_stderr(io.StringIO()):
            return self.fetch("https://example.invalid/a")

    def test_a_server_error_is_tried_again(self):
        commits = self.fetch_with(http_error(503), http_error(503), page(entry("a" * 40, True)))
        self.assertEqual(commits, [entry("a" * 40, True)])
        self.assertEqual((self.requests, self.pauses), (3, [2.0, 4.0]))

    def test_a_network_error_is_tried_again(self):
        errors = (
            urllib.error.URLError(ConnectionRefusedError()),
            TimeoutError(),
            http.client.RemoteDisconnected(),
        )
        for error in errors:
            with self.subTest(error=type(error).__name__):
                self.assertEqual(self.fetch_with(error, page()), [])
                self.assertEqual(self.requests, 2)

    def test_a_body_that_is_cut_off_is_tried_again(self):
        self.assertEqual(self.fetch_with(CutOff(), page()), [])
        self.assertEqual(self.requests, 2)

    def test_a_client_error_fails_at_once(self):
        for code in (401, 403, 404, 429):
            with self.subTest(code=code):
                with self.assertRaises(urllib.error.HTTPError):
                    self.fetch_with(http_error(code), page())
                self.assertEqual((self.requests, self.pauses), (1, []))

    def test_invalid_json_fails_at_once(self):
        with self.assertRaises(ValueError):
            self.fetch_with(io.BytesIO(b"not json"), page())
        self.assertEqual((self.requests, self.pauses), (1, []))

    def test_a_server_error_on_every_attempt_is_status_two(self):
        self.queue = [http_error(503) for _ in range(signatures.ATTEMPTS)]
        status, _, err = self.run_check(self.fetch)
        self.assertEqual(status, 2)
        self.assertIn("cannot read", err)
        self.assertEqual((self.requests, self.pauses), (3, [2.0, 4.0]))
        self.assertNotIn("Bearer", err)

    def test_a_broken_connection_on_every_attempt_is_status_two(self):
        for failure in (TimeoutError, CutOff):
            with self.subTest(failure=failure.__name__):
                self.queue = [failure() for _ in range(signatures.ATTEMPTS)]
                status, _, err = self.run_check(self.fetch)
                self.assertEqual(status, 2)
                self.assertIn("cannot read", err)

    def test_an_unverified_commit_is_not_read_again(self):
        self.queue = [page(entry("b" * 40, False, "unsigned"))]
        status, _, _ = self.run_check(self.fetch)
        self.assertEqual(status, 1)
        self.assertEqual((self.requests, self.pauses), (1, []))


class Skips(Environment):
    def fail_on_fetch(self, url):
        raise AssertionError("the check must not ask the API")

    def test_a_push_has_nothing_to_do(self):
        self.environment["GITHUB_EVENT_NAME"] = "push"
        status, out, _ = self.run_check(self.fail_on_fetch)
        self.assertEqual(status, 0)
        self.assertIn("skipped", out)

    def test_no_environment_skips_locally(self):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            status = signatures.run({}, self.fail_on_fetch)
        self.assertEqual(status, 0)
        self.assertIn("not a pull request run", out.getvalue())

    def test_no_token_skips_with_a_message(self):
        del self.environment["GITHUB_TOKEN"]
        status, out, _ = self.run_check(self.fail_on_fetch)
        self.assertEqual(status, 0)
        self.assertIn("GITHUB_TOKEN", out)

    def test_an_unreadable_event_file_skips(self):
        self.event.write_text("not json", encoding="utf-8")
        status, out, _ = self.run_check(self.fail_on_fetch)
        self.assertEqual(status, 0)
        self.assertIn("skipped", out)


if __name__ == "__main__":
    unittest.main()
