# SPDX-License-Identifier: Elastic-2.0
"""Test the landing snapshot with GitHub responses supplied in memory."""

import io
import json
import sys
import tempfile
import unittest
from contextlib import redirect_stderr
from pathlib import Path
from unittest.mock import Mock, patch
from urllib.parse import parse_qs, urlsplit

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
# Import after updating sys.path so unittest can find the standalone script.
import refresh_landing_activity as activity  # noqa: E402


def search_page(total: int, names: list[str], *, incomplete: bool = False) -> dict[str, object]:
    return {
        "total_count": total,
        "incomplete_results": incomplete,
        "items": [
            {"repository_url": f"https://api.github.com/repos/example/{name}"} for name in names
        ],
    }


class RefreshLandingActivityTest(unittest.TestCase):
    def test_scopes_and_paginates_search_and_deduplicates_repositories(self) -> None:
        request = Mock(
            side_effect=[
                search_page(102, ["alpha"] * 100),
                search_page(102, ["alpha", "beta"]),
            ]
        )
        self.assertEqual(
            activity.collect_activity("example", request),
            {
                "mergedPullRequests": 102,
                "repositories": 2,
            },
        )
        for page, call in enumerate(request.call_args_list, start=1):
            url, timeout = call.args
            parts = urlsplit(url)
            self.assertEqual(parts.netloc, "api.github.com")
            self.assertEqual(parts.path, "/search/issues")
            self.assertEqual(
                parse_qs(parts.query),
                {
                    "q": ["user:example is:pr is:merged is:public head:windkraft/"],
                    "page": [str(page)],
                    "per_page": ["100"],
                },
            )
            self.assertGreater(timeout, 0)

    def test_keeps_total_when_later_page_is_incomplete(self) -> None:
        for second_page in [
            search_page(102, ["beta"], incomplete=True),
            search_page(102, ["beta"]),
            search_page(101, ["beta"]),
        ]:
            with self.subTest(page=second_page), redirect_stderr(io.StringIO()):
                request = Mock(side_effect=[search_page(102, ["alpha"] * 100), second_page])
                self.assertEqual(
                    activity.collect_activity("example", request),
                    {
                        "mergedPullRequests": 102,
                    },
                )

    def test_omits_all_figures_when_first_page_is_incomplete(self) -> None:
        request = Mock(return_value=search_page(12, ["alpha"], incomplete=True))
        with redirect_stderr(io.StringIO()):
            self.assertEqual(activity.collect_activity("example", request), {})

    def test_search_limit_still_allows_total_and_exactly_ten_pages(self) -> None:
        request = Mock(return_value=search_page(1000, ["alpha"] * 100))
        self.assertEqual(
            activity.collect_activity("example", request),
            {
                "mergedPullRequests": 1000,
                "repositories": 1,
            },
        )
        self.assertEqual(request.call_count, 10)

        request = Mock(return_value=search_page(1001, ["alpha"] * 100))
        self.assertEqual(
            activity.collect_activity("example", request),
            {
                "mergedPullRequests": 1001,
            },
        )
        self.assertEqual(request.call_count, 1)

    def test_writes_snapshot_with_owner_and_clears_it_without_owner(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "landing" / "activity.json"
            with patch.object(activity, "urlopen") as request:
                response = request.return_value.__enter__.return_value
                response.read.return_value = json.dumps(search_page(1, ["alpha"])).encode()
                self.assertEqual(activity.main(["--owner", "example", "--output", str(output)]), 0)
                self.assertEqual(
                    json.loads(output.read_text(encoding="utf-8")),
                    {
                        "mergedPullRequests": 1,
                        "repositories": 1,
                    },
                )

                request.reset_mock()
                self.assertEqual(activity.main(["--owner", "", "--output", str(output)]), 0)
                request.assert_not_called()
                self.assertEqual(json.loads(output.read_text(encoding="utf-8")), {})
