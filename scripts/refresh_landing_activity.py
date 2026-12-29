# SPDX-License-Identifier: Elastic-2.0
"""Refresh the public activity snapshot used to prerender the landing page."""

import argparse
import http.client
import json
import re
import sys
import time
from collections.abc import Callable, Sequence
from dataclasses import dataclass
from pathlib import Path
from urllib.parse import urlencode
from urllib.request import Request, urlopen

PAGE_SIZE = 100
SEARCH_LIMIT = 1000


@dataclass(frozen=True)
class SearchPage:
    total: int
    repositories: list[str]


def request_json(url: str, timeout: float) -> object:
    request = Request(url, headers={"Accept": "application/vnd.github+json"})
    with urlopen(request, timeout=timeout) as response:
        return json.load(response)


def parse_page(body: object) -> SearchPage:
    if not isinstance(body, dict) or body.get("incomplete_results") is not False:
        raise ValueError("GitHub returned an incomplete search result")

    total = body.get("total_count")
    items = body.get("items")
    if type(total) is not int or total < 0 or not isinstance(items, list):
        raise ValueError("GitHub returned an invalid search result")

    repositories: list[str] = []
    for item in items:
        repository = item.get("repository_url") if isinstance(item, dict) else None
        if not isinstance(repository, str) or not repository:
            raise ValueError("GitHub returned a result without a repository URL")
        repositories.append(repository)
    return SearchPage(total, repositories)


def collect_activity(
    owner: str, request: Callable[[str, float], object] = request_json
) -> dict[str, int]:
    if not owner:
        return {}
    if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9-]{0,38}", owner):
        raise ValueError("Invalid GitHub owner")

    deadline = time.monotonic() + 20

    def search(page: int) -> SearchPage:
        query = urlencode(
            {
                "q": f"user:{owner} is:pr is:merged is:public head:windkraft/",
                "per_page": PAGE_SIZE,
                "page": page,
            }
        )
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise TimeoutError("GitHub search timed out")
        return parse_page(request(f"https://api.github.com/search/issues?{query}", remaining))

    activity: dict[str, int] = {}
    try:
        first = search(1)
        activity["mergedPullRequests"] = first.total
        # GitHub Search only exposes the first 1,000 matches.
        if first.total > SEARCH_LIMIT:
            return activity

        repositories = set(first.repositories)
        if len(first.repositories) != min(first.total, PAGE_SIZE):
            raise ValueError("GitHub returned an unexpected number of results")
        for page, offset in enumerate(range(PAGE_SIZE, first.total, PAGE_SIZE), start=2):
            result = search(page)
            if result.total != first.total or len(result.repositories) != min(
                first.total - offset, PAGE_SIZE
            ):
                raise ValueError("GitHub search results changed during pagination")
            repositories.update(result.repositories)
        if repositories:
            activity["repositories"] = len(repositories)
    except (ValueError, OSError, http.client.HTTPException) as error:
        print(f"Landing activity refresh: {error}", file=sys.stderr)
    return activity


def main(argv: Sequence[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--owner", default="", help="GitHub owner to search")
    parser.add_argument("--output", type=Path, required=True, help="Path to the JSON snapshot")
    args = parser.parse_args(argv)
    try:
        snapshot = collect_activity(args.owner)
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(json.dumps(snapshot) + "\n", encoding="utf-8")
    except (ValueError, OSError) as error:
        print(f"Landing activity refresh: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
