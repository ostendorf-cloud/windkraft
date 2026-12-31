# SPDX-License-Identifier: Elastic-2.0
"""Tests of the isolated site builds that feed Playwright."""

import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))

import site_e2e  # noqa: E402


class SiteBuilds(unittest.TestCase):
    def test_build_settings_and_output_belong_to_one_case(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "apps/docs/node_modules").mkdir(parents=True)
            (root / "apps/footer-version.ts").touch()
            with (
                mock.patch.object(site_e2e, "ROOT", root),
                mock.patch.dict(
                    os.environ, {"VERSION": "dev", "WINDKRAFT_PRIVACY_URL": "old"}, clear=True
                ),
                mock.patch("subprocess.run") as command,
            ):
                self.assertEqual(site_e2e.main(["docs"]), 0)
            calls = command.call_args_list
            self.assertEqual(len(calls), 6)
            folders = set()
            for build, test in zip(calls[::2], calls[1::2], strict=True):
                folder = build.kwargs["cwd"]
                folders.add(folder)
                env = test.kwargs["env"]
                self.assertEqual(env["E2E_SITE_ROOT"], str(folder / ".output/public"))
                self.assertNotIn("WINDKRAFT_PRIVACY_URL", env)
                self.assertEqual(env.get("VERSION"), build.kwargs["env"].get("VERSION"))
                self.assertFalse(folder.exists())
            self.assertEqual(len(folders), 3)
            self.assertEqual(
                calls[0].kwargs["env"]["WINDKRAFT_PRIVACY_URL"], "https://example.test/privacy"
            )
            self.assertNotIn("VERSION", calls[2].kwargs["env"])
            self.assertNotIn("WINDKRAFT_PRIVACY_URL", calls[2].kwargs["env"])
            self.assertNotIn("--grep", calls[-1].args[0])
