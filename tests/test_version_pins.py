# SPDX-License-Identifier: Elastic-2.0
"""Versions shared by the host tools and container builds."""

import re
import sys
import tempfile
import tomllib
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))

import chart_install  # noqa: E402

SITES = ("app", "docs", "landing")
VERSION = r"[0-9]+\.[0-9]+\.[0-9]+"
POSTGRES = r"[0-9]+\.[0-9]+"


def compare(tools: dict[str, object], name: str, source: str, value: str, pattern: str) -> None:
    pin = tools.get(name)
    version = POSTGRES if name == "conda:postgresql" else VERSION
    if not isinstance(pin, str) or not re.fullmatch(version, pin):
        raise ValueError(f"mise.toml: missing or malformed {name} version {pin!r}")
    match = re.fullmatch(pattern, value)
    if not match:
        raise ValueError(f"{source}: malformed {name} pin {value!r}")
    if match[1] != pin:
        raise ValueError(f"{source}: {match[1]} differs from mise.toml {name} {pin}")


def check(root: Path) -> None:
    with (root / "mise.toml").open("rb") as file:
        tools = tomllib.load(file).get("tools")
    if not isinstance(tools, dict):
        raise ValueError("mise.toml: missing tools table")
    for site in SITES:
        path = f"build/{site}/Containerfile"
        text = (root / path).read_text(encoding="utf-8")
        installs = re.findall(
            r"\bnpm[ \t]+(?:install|i|add)\b[^\n&;|]*?[ \t]pnpm(?![\w-])([^\s&;|]*)", text
        )
        if len(installs) != 1:
            raise ValueError(f"{path}: expected one pnpm install, found {len(installs)}")
        compare(tools, "pnpm", path, installs[0], f"@({VERSION})")
    compare(
        tools,
        "kubectl",
        "scripts/chart_install.py",
        chart_install.K3S_IMAGE,
        rf"[^@]+:v({VERSION})-k3s[0-9]+@sha256:[a-f0-9]{{64}}",
    )
    with patch.object(chart_install, "ROOT", root):
        postgres = chart_install.postgres_image()
    compare(
        tools,
        "conda:postgresql",
        "compose.yaml",
        postgres,
        rf"[^@]+:({POSTGRES})(?:-[\w.-]+)?@sha256:[a-f0-9]{{64}}",
    )


class RepositoryPins(unittest.TestCase):
    def test_repository(self) -> None:
        check(ROOT)

    def test_python_tools_have_their_installer(self) -> None:
        """mise installs a pypi: tool with uv, which a clean machine does not have."""
        with (ROOT / "mise.toml").open("rb") as file:
            tools = tomllib.load(file)["tools"]
        if any(name.startswith("pypi:") for name in tools):
            self.assertRegex(tools.get("uv", ""), f"^{VERSION}$")


class VersionPins(unittest.TestCase):
    def setUp(self) -> None:
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.mise = self.root / "mise.toml"
        self.mise.write_text(
            '[tools]\npnpm="1.2.3"\nkubectl="1.2.3"\n"conda:postgresql"="1.2"\n', encoding="utf-8"
        )
        self.install = "RUN npm install --global pnpm@1.2.3\n"
        for site in SITES:
            path = self.root / f"build/{site}/Containerfile"
            path.parent.mkdir(parents=True)
            path.write_text(self.install, encoding="utf-8")
        self.compose = self.root / "compose.yaml"
        self.service = (
            "services:\n  postgres:\n    image: postgres:1.2-alpine@sha256:" + "a" * 64 + "\n"
        )
        self.compose.write_text(self.service, encoding="utf-8")
        self.k3s = "rancher/k3s:v1.2.3-k3s1@sha256:" + "b" * 64
        self.enterContext(patch.object(chart_install, "K3S_IMAGE", self.k3s))
        check(self.root)

    def test_each_site(self) -> None:
        for site in SITES:
            path = self.root / f"build/{site}/Containerfile"
            for value, error in [
                ("", "expected one"),
                (self.install * 2, "expected one"),
                (self.install + "RUN npm i -g pnpm@2.3.4\n", "expected one"),
                (self.install + "RUN true && npm add -g pnpm@2.3.4\n", "expected one"),
                (self.install.replace("1.2.3", "latest"), "malformed"),
                (self.install.replace("1.2.3", "2.3.4"), "2.3.4.*1.2.3"),
            ]:
                with self.subTest(site=site, value=value):
                    path.write_text(value, encoding="utf-8")
                    with self.assertRaisesRegex(
                        ValueError, f"build/{site}/Containerfile:.*{error}"
                    ):
                        check(self.root)
            path.write_text(self.install, encoding="utf-8")

    def test_cluster(self) -> None:
        for version, error in [
            ("2.3.4", "2.3.4.*1.2.3"),
            ("latest", "malformed"),
            ("", "malformed"),
        ]:
            with (
                patch.object(chart_install, "K3S_IMAGE", self.k3s.replace("1.2.3", version)),
                self.assertRaisesRegex(ValueError, f"scripts/chart_install.py:.*{error}"),
            ):
                check(self.root)

    def test_database(self) -> None:
        for version, error in [("2.3", "2.3.*1.2"), ("latest", "malformed"), ("", "image")]:
            self.compose.write_text(self.service.replace("1.2", version), encoding="utf-8")
            with self.assertRaisesRegex(ValueError, f"compose.yaml.*{error}"):
                check(self.root)

    def test_missing_or_invalid_tool(self) -> None:
        for content in ("", "pnpm=12"):
            self.mise.write_text(f"[tools]\n{content}", encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "mise.toml.*pnpm"):
                check(self.root)


if __name__ == "__main__":
    unittest.main()
