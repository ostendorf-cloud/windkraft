# SPDX-License-Identifier: Elastic-2.0
"""Checks that GitHub reports every commit of a pull request as verified.

Usage:
    python scripts/check_commit_signatures.py

The pull request comes from the environment GitHub Actions sets: GITHUB_EVENT_NAME,
GITHUB_EVENT_PATH, GITHUB_REPOSITORY and GITHUB_TOKEN, plus GITHUB_API_URL when set. Outside
a pull request run the check has nothing to do: it says so and exits 0, so `task check` needs
no token locally. In a pull request run it looks at the commits of the event: their number and
the head must match what the API lists.

A request for a page is tried up to three times, with pauses of 2 and 4 seconds, when the API
answers 5xx, the network fails, the request times out or the body is cut off. A 4xx answer,
invalid JSON and an unverified commit are not tried again. Exits 1 when a commit is not
verified, 2 when it cannot check: no token, no repository, an unreadable event, other commits
than the event's, or an API that cannot be read, after the last attempt where one is tried again.
"""

from __future__ import annotations

import http.client
import json
import os
import sys
import time
import urllib.error
import urllib.request
from collections.abc import Callable, Mapping
from typing import BinaryIO

PAGE = 100
# The most commits of a pull request that GitHub lists.
LIMIT = 250
# Tries of the request for one page. The pause between them starts here and doubles: 2, 4 seconds.
ATTEMPTS = 3
PAUSE_SECONDS = 2.0
Commit = dict[str, object]
Fetch = Callable[[str], list[Commit]]


def retryable(error: OSError | http.client.HTTPException) -> bool:
    """Whether a failed request may work on another try: a 5xx answer or a network error."""
    # HTTPError is a URLError and an OSError, so it is checked first: a 4xx is not tried again.
    if isinstance(error, urllib.error.HTTPError):
        return error.code >= 500
    return True


def fetch_page(
    url: str,
    token: str,
    open_url: Callable[..., BinaryIO] = urllib.request.urlopen,
    sleep: Callable[[float], None] = time.sleep,
) -> list[Commit]:
    request = urllib.request.Request(
        url,
        headers={
            "Authorization": f"Bearer {token}",
            "Accept": "application/vnd.github+json",
            "X-GitHub-Api-Version": "2022-11-28",
        },
    )
    pause = PAUSE_SECONDS
    for attempt in range(1, ATTEMPTS + 1):
        try:
            with open_url(request, timeout=30) as response:
                data: object = json.load(response)
                if not isinstance(data, list) or not all(isinstance(item, dict) for item in data):
                    raise ValueError("expected a list of commits")
                return data
        except (OSError, http.client.HTTPException) as error:
            if attempt == ATTEMPTS or not retryable(error):
                raise
            print(
                f"check commit signatures: request failed ({error}), "
                f"attempt {attempt} of {ATTEMPTS}, next one in {pause:g} seconds",
                file=sys.stderr,
            )
            sleep(pause)
            pause *= 2
    raise AssertionError("unreachable")


def list_commits(api: str, repository: str, number: int, fetch: Fetch) -> list[Commit]:
    """Returns every commit of the pull request, page by page."""
    commits: list[Commit] = []
    page = 1
    while True:
        url = f"{api}/repos/{repository}/pulls/{number}/commits?per_page={PAGE}&page={page}"
        batch = fetch(url)
        commits.extend(batch)
        if len(batch) < PAGE:
            return commits
        page += 1


def unverified(commits: list[Commit]) -> list[str]:
    """Returns one line per commit GitHub does not report as verified."""
    problems = []
    for entry in commits:
        commit = entry.get("commit")
        verification = commit.get("verification") if isinstance(commit, dict) else None
        if not isinstance(verification, dict):
            verification = {}
        if verification.get("verified") is True:
            continue
        reason = verification.get("reason", "unknown")
        problems.append(f"{str(entry.get('sha', ''))[:12]}: not verified, GitHub says {reason}")
    return problems


def mismatch(commits: list[Commit], head: str, count: int) -> str:
    """Why the listed commits are not those of the event, or an empty string."""
    if count > LIMIT:
        return (
            f"the pull request has {count} commits and GitHub lists only {LIMIT}: "
            "squash commits or split the pull request"
        )
    if len(commits) != count or head not in [entry.get("sha") for entry in commits]:
        return (
            f"GitHub lists {len(commits)} commits, the event has {count} with the head "
            f"{head[:12]}: the pull request changed, see the run of its newest commit or "
            "push again"
        )
    return ""


def read_event(path: str) -> tuple[int, str, int] | None:
    """The number, the head and the commit count of the pull request of the event, or None."""
    try:
        with open(path, encoding="utf-8") as handle:
            pull_request = json.load(handle)["pull_request"]
        return (
            int(pull_request["number"]),
            str(pull_request["head"]["sha"]),
            int(pull_request["commits"]),
        )
    except OSError, ValueError, KeyError, TypeError:
        return None


def cannot_check(reason: str) -> int:
    print(f"check commit signatures: {reason}", file=sys.stderr)
    return 2


def run(environment: Mapping[str, str], fetch: Fetch | None = None) -> int:
    if environment.get("GITHUB_EVENT_NAME") != "pull_request":
        print("check commit signatures: skipped, this is not a pull request run")
        return 0
    event = read_event(environment.get("GITHUB_EVENT_PATH", ""))
    if event is None:
        return cannot_check("cannot read the pull request from the event")
    number, head, count = event
    token = environment.get("GITHUB_TOKEN", "")
    repository = environment.get("GITHUB_REPOSITORY", "")
    if not token or not repository:
        return cannot_check("GITHUB_TOKEN or GITHUB_REPOSITORY is not set")
    api = environment.get("GITHUB_API_URL", "https://api.github.com").rstrip("/")
    if fetch is None:

        def fetch(url: str) -> list[Commit]:
            return fetch_page(url, token)

    try:
        commits = list_commits(api, repository, number, fetch)
    except (OSError, http.client.HTTPException, ValueError) as error:
        return cannot_check(f"cannot read the commits: {error}")
    reason = mismatch(commits, head, count)
    if reason:
        return cannot_check(reason)
    problems = unverified(commits)
    for problem in problems:
        print(f"check commit signatures: {problem}", file=sys.stderr)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(run(os.environ))
