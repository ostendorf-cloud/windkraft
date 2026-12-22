# SPDX-License-Identifier: Elastic-2.0
"""Tests that the web images can take their last layers from the layer cache.

They also hold that only main writes the cache.
"""

import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


class ContainerfileTest(unittest.TestCase):
    def test_no_run_follows_the_revision(self) -> None:
        # ARG REVISION changes with every commit, and every RUN after it runs again.
        for image in ("app", "docs", "landing"):
            with self.subTest(image=image):
                lines = (ROOT / "build" / image / "Containerfile").read_text().splitlines()
                after = lines[lines.index("ARG REVISION=unknown") + 1 :]
                self.assertEqual([], [line for line in after if line.startswith("RUN ")])


class WorkflowTest(unittest.TestCase):
    def test_only_main_writes_the_cache(self) -> None:
        lines = [
            line.strip()
            for workflow in sorted((ROOT / ".github" / "workflows").glob("*.yaml"))
            for line in workflow.read_text().splitlines()
            if "compose.cache-write.yaml" in line and not line.lstrip().startswith("#")
        ]
        expected = (
            "COMPOSE: docker compose --file compose.yaml --file compose.cache.yaml "
            "${{ github.ref == 'refs/heads/main' && '--file compose.cache-write.yaml' || '' }}"
        )
        self.assertEqual([expected], lines)


if __name__ == "__main__":
    unittest.main()
