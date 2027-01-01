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
import urllib.request
from collections.abc import Sequence
from email.message import Message
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import check_commit_signatures as signatures  # noqa: E402


def entry(sha: str, verified: bool, reason: str = "valid") -> signatures.Commit:
    """The part of a pulls/{number}/commits item the check reads."""
    return {
        "sha": sha,
        "commit": {"verification": {"verified": verified, "reason": reason}},
    }


class Environment(unittest.TestCase):
    def setUp(self) -> None:
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.event = Path(self.directory.name) / "event.json"
        self.write_event()
        self.environment = {
            "GITHUB_EVENT_NAME": "pull_request",
            "GITHUB_EVENT_PATH": str(self.event),
            "GITHUB_REPOSITORY": "example/repo",
            "GITHUB_TOKEN": "token",
        }

    def write_event(self, head: str = "b" * 40, commits: int = 2) -> None:
        pull_request = {"number": 7, "head": {"sha": head}, "commits": commits}
        self.event.write_text(json.dumps({"pull_request": pull_request}), encoding="utf-8")

    def run_check(self, fetch: signatures.Fetch | None = None) -> tuple[int, str, str]:
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            status = signatures.run(self.environment, fetch)
        return status, out.getvalue(), err.getvalue()


class Verification(Environment):
    def test_all_verified_passes(self) -> None:
        status, _, err = self.run_check(lambda url: [entry("a" * 40, True), entry("b" * 40, True)])
        self.assertEqual((status, err), (0, ""))

    def test_an_unverified_commit_fails_and_names_the_reason(self) -> None:
        commits = [entry("a" * 40, True), entry("b" * 40, False, "unsigned")]
        status, _, err = self.run_check(lambda url: commits)
        self.assertEqual(status, 1)
        self.assertIn("bbbbbbbbbbbb", err)
        self.assertIn("unsigned", err)
        self.assertNotIn("aaaaaaaaaaaa", err)

    def test_a_commit_without_verification_data_fails(self) -> None:
        self.write_event(head="c" * 40, commits=1)
        status, _, _ = self.run_check(lambda url: [{"sha": "c" * 40, "commit": {}}])
        self.assertEqual(status, 1)

    def test_the_url_names_the_repository_and_the_pull_request(self) -> None:
        urls = []

        def fetch(url: str) -> list[signatures.Commit]:
            urls.append(url)
            return [entry("b" * 40, True)]

        self.write_event(commits=1)
        self.run_check(fetch)
        self.assertEqual(
            urls,
            ["https://api.github.com/repos/example/repo/pulls/7/commits?per_page=100&page=1"],
        )

    def test_every_page_is_read(self) -> None:
        pages = {
            1: [entry(f"{n:040d}", True) for n in range(100)],
            2: [entry("f" * 40, False, "gpgverify_error")],
        }

        def fetch(url: str) -> list[signatures.Commit]:
            return pages[int(url.rsplit("=", 1)[1])]

        self.write_event(head="f" * 40, commits=101)
        status, _, err = self.run_check(fetch)
        self.assertEqual(status, 1)
        self.assertIn("ffffffffffff", err)

    def test_an_unreadable_response_is_status_two(self) -> None:
        def fetch(url: str) -> list[signatures.Commit]:
            raise ValueError("bad json")

        status, _, err = self.run_check(fetch)
        self.assertEqual(status, 2)
        self.assertIn("cannot read", err)


class CutOff(io.BytesIO):
    """A response whose connection breaks while the body is read."""

    def read(self, size: int | None = -1) -> bytes:
        raise http.client.IncompleteRead(b"[")


def http_error(code: int) -> urllib.error.HTTPError:
    return urllib.error.HTTPError("https://example.invalid/a", code, "error", Message(), None)


def page(*entries: signatures.Commit) -> io.BytesIO:
    return io.BytesIO(json.dumps(list(entries)).encode())


class Retry(Environment):
    def setUp(self) -> None:
        super().setUp()
        self.queue: list[Exception | io.BytesIO] = []
        self.requests = 0
        self.pauses: list[float] = []

    def open_url(self, request: urllib.request.Request, timeout: int) -> io.BytesIO:
        self.requests += 1
        item = self.queue.pop(0)
        if isinstance(item, Exception):
            raise item
        return item

    def fetch(self, url: str) -> list[signatures.Commit]:
        return signatures.fetch_page(url, "token", self.open_url, self.pauses.append)

    def fetch_with(self, *queue: Exception | io.BytesIO) -> list[signatures.Commit]:
        self.queue, self.requests, self.pauses = list(queue), 0, []
        with contextlib.redirect_stderr(io.StringIO()):
            return self.fetch("https://example.invalid/a")

    def test_a_server_error_is_tried_again(self) -> None:
        commits = self.fetch_with(http_error(503), http_error(503), page(entry("a" * 40, True)))
        self.assertEqual(commits, [entry("a" * 40, True)])
        self.assertEqual((self.requests, self.pauses), (3, [2.0, 4.0]))

    def test_a_network_error_is_tried_again(self) -> None:
        errors = (
            urllib.error.URLError(ConnectionRefusedError()),
            TimeoutError(),
            http.client.RemoteDisconnected("closed"),
        )
        for error in errors:
            with self.subTest(error=type(error).__name__):
                self.assertEqual(self.fetch_with(error, page()), [])
                self.assertEqual(self.requests, 2)

    def test_a_body_that_is_cut_off_is_tried_again(self) -> None:
        self.assertEqual(self.fetch_with(CutOff(), page()), [])
        self.assertEqual(self.requests, 2)

    def test_a_client_error_fails_at_once(self) -> None:
        for code in (401, 403, 404, 429):
            with self.subTest(code=code):
                with self.assertRaises(urllib.error.HTTPError):
                    self.fetch_with(http_error(code), page())
                self.assertEqual((self.requests, self.pauses), (1, []))

    def test_invalid_page_fails_without_retry(self) -> None:
        for body in (b"{}", b"[null]"):
            with self.assertRaisesRegex(ValueError, "list of commits"):
                self.fetch_with(io.BytesIO(body), page())
            self.assertEqual((self.requests, self.pauses), (1, []))

    def test_invalid_json_fails_at_once(self) -> None:
        with self.assertRaises(ValueError):
            self.fetch_with(io.BytesIO(b"not json"), page())
        self.assertEqual((self.requests, self.pauses), (1, []))

    def test_a_server_error_on_every_attempt_is_status_two(self) -> None:
        self.queue = [http_error(503) for _ in range(signatures.ATTEMPTS)]
        status, _, err = self.run_check(self.fetch)
        self.assertEqual(status, 2)
        self.assertIn("cannot read", err)
        self.assertEqual((self.requests, self.pauses), (3, [2.0, 4.0]))
        self.assertNotIn("Bearer", err)

    def test_a_broken_connection_on_every_attempt_is_status_two(self) -> None:
        for failure in (TimeoutError, CutOff):
            with self.subTest(failure=failure.__name__):
                self.queue = [failure() for _ in range(signatures.ATTEMPTS)]
                status, _, err = self.run_check(self.fetch)
                self.assertEqual(status, 2)
                self.assertIn("cannot read", err)

    def test_an_unverified_commit_is_not_read_again(self) -> None:
        self.write_event(commits=1)
        self.queue = [page(entry("b" * 40, False, "unsigned"))]
        status, _, _ = self.run_check(self.fetch)
        self.assertEqual(status, 1)
        self.assertEqual((self.requests, self.pauses), (1, []))


class EventCommits(Environment):
    """The listed commits must be those of the event."""

    COMMITS = (entry("a" * 40, True), entry("b" * 40, True))

    def listing(self, commits: Sequence[signatures.Commit]) -> signatures.Fetch:
        def fetch(url: str) -> list[signatures.Commit]:
            page = int(url.rsplit("=", 1)[1])
            return list(commits[(page - 1) * 100 : page * 100])

        return fetch

    def test_the_head_and_the_count_of_the_event_pass(self) -> None:
        status, _, err = self.run_check(self.listing(self.COMMITS))
        self.assertEqual((status, err), (0, ""))

    def test_another_head_is_status_two(self) -> None:
        self.write_event(head="c" * 40)
        status, _, err = self.run_check(self.listing(self.COMMITS))
        self.assertEqual(status, 2)
        self.assertIn("cccccccccccc", err)

    def test_one_commit_more_than_listed_is_status_two(self) -> None:
        self.write_event(commits=3)
        status, _, err = self.run_check(self.listing(self.COMMITS))
        self.assertEqual(status, 2)
        self.assertIn("lists 2 commits, the event has 3", err)

    def test_more_commits_than_github_lists_is_status_two(self) -> None:
        commits = [entry(f"{n:040d}", True) for n in range(250)]
        self.write_event(head=f"{249:040d}", commits=251)
        status, _, err = self.run_check(self.listing(commits))
        self.assertEqual(status, 2)
        self.assertIn("squash commits or split the pull request", err)


class CannotCheck(Environment):
    """A pull request run that cannot check fails."""

    def fail_on_fetch(self, url: str) -> list[signatures.Commit]:
        raise AssertionError("the check must not ask the API")

    def assert_status_two(self, word: str) -> None:
        status, _, err = self.run_check(self.fail_on_fetch)
        self.assertEqual(status, 2)
        self.assertIn(word, err)

    def test_no_token_is_status_two(self) -> None:
        del self.environment["GITHUB_TOKEN"]
        self.assert_status_two("GITHUB_TOKEN")

    def test_no_repository_is_status_two(self) -> None:
        del self.environment["GITHUB_REPOSITORY"]
        self.assert_status_two("GITHUB_REPOSITORY")

    def test_an_unreadable_event_is_status_two(self) -> None:
        for text in ("not json", "{}", '{"pull_request": {"number": 7}}'):
            with self.subTest(text=text):
                self.event.write_text(text, encoding="utf-8")
                self.assert_status_two("event")

    def test_no_event_path_is_status_two(self) -> None:
        del self.environment["GITHUB_EVENT_PATH"]
        self.assert_status_two("event")


class Skips(Environment):
    def fail_on_fetch(self, url: str) -> list[signatures.Commit]:
        raise AssertionError("the check must not ask the API")

    def test_a_push_has_nothing_to_do(self) -> None:
        self.environment["GITHUB_EVENT_NAME"] = "push"
        status, out, _ = self.run_check(self.fail_on_fetch)
        self.assertEqual(status, 0)
        self.assertIn("skipped", out)

    def test_no_environment_skips_locally(self) -> None:
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            status = signatures.run({}, self.fail_on_fetch)
        self.assertEqual(status, 0)
        self.assertIn("not a pull request run", out.getvalue())


if __name__ == "__main__":
    unittest.main()
