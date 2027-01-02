# SPDX-License-Identifier: Elastic-2.0
"""Tests of the search engine checks, on small sites in a temporary directory."""

import contextlib
import io
import json
import os
import subprocess
import sys
import tempfile
import threading
import unittest
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest import mock
from xml.etree import ElementTree

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import seo_browser  # noqa: E402
import seo_pages  # noqa: E402
import seo_sites  # noqa: E402

PAGE = """<!doctype html><html><head><title>{title}</title>
<meta name="description" content="About {title}">
<link rel="canonical" href="https://__ss_origin__.invalid/__ss_base__/{route}">
<link rel="alternate" hreflang="en-US" href="https://__ss_origin__.invalid/__ss_base__/{route}">
<link rel="alternate" hreflang="de-DE" href="https://__ss_origin__.invalid/__ss_base__/{route}">
<link rel="alternate" hreflang="x-default" href="https://__ss_origin__.invalid/__ss_base__/{route}">
<meta property="og:title" content="{title}"><meta property="og:description" content="d">
<meta property="og:image" content="https://__ss_origin__.invalid/__ss_base__/og.png">
<meta name="twitter:card" content="summary_large_image">
</head><body><h1>{title}</h1></body></html>"""


def write(root: Path, name: str, text: str) -> None:
    path = root / name
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


class SiteCase(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        patch = mock.patch.object(seo_pages, "SITES_DIR", self.root)
        patch.start()
        self.addCleanup(patch.stop)


class BuildEnvironmentTest(unittest.TestCase):
    def test_reads_the_placeholders_of_every_image_and_not_the_server_settings(self) -> None:
        for name in ("app", "docs", "landing"):
            env = seo_sites.build_environment(ROOT / "build" / name / "Containerfile")
            self.assertEqual(env["NUXT_APP_BASE_URL"], "/__ss_base__/", name)
            self.assertFalse([key for key in env if key.startswith("STATIC_SERVER_")], name)

    def test_the_site_images_name_their_address_with_placeholders(self) -> None:
        landing = seo_sites.build_environment(ROOT / "build" / "landing" / "Containerfile")
        self.assertEqual(
            landing["WINDKRAFT_LANDING_URL"], "https://__ss_origin__.invalid/__ss_base__"
        )
        docs = seo_sites.build_environment(ROOT / "build" / "docs" / "Containerfile")
        self.assertEqual(docs["WINDKRAFT_DOCS_URL"], "https://__ss_origin__.invalid/__ss_base__")


# Stands in for node_modules/.bin/nuxt. It records where and how it ran and writes what a build
# writes: a cache entry and the static files.
FAKE_NUXT = """#!{python}
import json, os, sys
from pathlib import Path

environment = {{k: v for k, v in os.environ.items() if k.startswith("NUXT_")}}
record = {{"cwd": os.getcwd(), "args": sys.argv[1:], "env": environment}}
record["sources"] = sorted(p.name for p in Path().iterdir())
Path({record!r}).write_text(json.dumps(record))
Path("node_modules/.cache").mkdir()
Path("node_modules/.cache/built").write_text("x")
if Path("fail").exists():
    sys.exit(3)
Path(".output/public").mkdir(parents=True)
Path(".output/public/index.html").write_text(Path("page.txt").read_text())
"""


class BuildTest(unittest.TestCase):
    KEPT = (".output/public/old.html", ".nuxt/state", ".data/db", "node_modules/.cache/entry")

    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.app = self.root / "apps" / "docs"
        self.copy = self.root / ".task" / "seo-build" / "docs"
        self.record = self.root / "record.json"
        write(self.root, "build/docs/Containerfile", "ENV NUXT_APP_BASE_URL=/__ss_base__/\n")
        write(self.app, "page.txt", "new")
        write(self.root, "apps/footer-version.ts", "shared")
        for path in self.KEPT:
            write(self.app, path, "kept")
        write(
            self.app,
            "node_modules/.bin/nuxt",
            FAKE_NUXT.format(python=sys.executable, record=str(self.record)),
        )
        (self.app / "node_modules" / ".bin" / "nuxt").chmod(0o755)
        for name, value in (
            ("ROOT", self.root),
            ("SITES_DIR", self.root / ".task" / "seo-sites"),
            ("BUILD_DIR", self.root / ".task" / "seo-build"),
        ):
            patch = mock.patch.object(seo_sites, name, value)
            patch.start()
            self.addCleanup(patch.stop)

    def site(self, name: str) -> str:
        return (self.root / ".task" / "seo-sites" / "docs" / name).read_text(encoding="utf-8")

    def test_leaves_the_folder_of_the_app_alone(self) -> None:
        result = seo_sites.build(["docs"])
        for path in self.KEPT:
            self.assertEqual((self.app / path).read_text(encoding="utf-8"), "kept", path)
        self.assertEqual(result, 0)
        self.assertEqual(self.site("index.html"), "new")
        self.assertFalse(self.copy.exists())

    def test_builds_in_a_copy_with_the_placeholders_of_the_image(self) -> None:
        self.assertEqual(seo_sites.build(["docs"]), 0)
        record = json.loads(self.record.read_text(encoding="utf-8"))
        self.assertEqual(record["cwd"], str(self.copy))
        self.assertEqual(record["args"], ["generate"])
        self.assertEqual(record["env"]["NUXT_APP_BASE_URL"], "/__ss_base__/")
        self.assertEqual(record["sources"], ["node_modules", "page.txt"])
        self.assertEqual(
            (self.copy.parent / "footer-version.ts").read_text(encoding="utf-8"), "shared"
        )
        self.assertFalse((self.app / "node_modules" / ".cache" / "built").exists())

    def test_drops_a_leftover_copy_and_keeps_the_copy_of_a_failed_build(self) -> None:
        write(self.copy, "fail", "left by an earlier run")
        self.assertEqual(seo_sites.build(["docs"]), 0)
        write(self.app, "fail", "")
        with contextlib.redirect_stderr(io.StringIO()) as errors:
            self.assertEqual(seo_sites.build(["docs"]), 1)
        self.assertIn("the build of docs failed", errors.getvalue())
        self.assertTrue(self.copy.is_dir())


class FillTest(unittest.TestCase):
    def test_writes_origin_and_base_and_folds_a_doubled_base(self) -> None:
        text = "https://__ss_origin__.invalid/__ss_base__/__ss_base__/a /__ss_base__/b"
        self.assertEqual(
            seo_sites.fill(text, "https://x.example", "/docs"), "https://x.example/docs/a /docs/b"
        )
        self.assertEqual(seo_sites.fill("/__ss_base__/b", "https://x.example", ""), "/b")


class PageProblemsTest(SiteCase):
    def site(self, **pages: str) -> None:
        for route, title in pages.items():
            write(self.root, f"landing/{route}/index.html", PAGE.format(title=title, route=route))

    def test_a_complete_page_has_no_problem(self) -> None:
        self.site(**{"en-US": "Home"})
        for layout in seo_pages.LAYOUTS:
            self.assertEqual(seo_pages.page_problems("landing", layout), [])

    def test_names_what_is_missing(self) -> None:
        write(
            self.root,
            "landing/en-US/index.html",
            "<html><head><title>T</title></head><body></body></html>",
        )
        problems = " ".join(seo_pages.page_problems("landing", "hosts"))
        for part in ("0 h1", "no description", "canonical", "x-default", "og:image"):
            self.assertIn(part, problems)

    def test_a_title_used_twice_is_reported(self) -> None:
        self.site(**{"en-US": "Same", "de-DE": "Same"})
        self.assertTrue(
            any("used on 2 pages" in p for p in seo_pages.page_problems("landing", "hosts"))
        )

    def test_a_noindex_page_and_a_redirect_are_no_indexable_page(self) -> None:
        write(self.root, "landing/index.html", '<meta name="robots" content="noindex, follow">')
        write(self.root, "landing/old/index.html", '<meta http-equiv="refresh" content="0;url=/x">')
        self.site(**{"en-US": "Home"})
        self.assertEqual(seo_pages.page_problems("landing", "paths"), [])

    def test_a_block_of_structured_data_has_to_parse(self) -> None:
        good = PAGE.format(title="Home", route="en-US").replace(
            "</head>", '<script type="application/ld+json">{"@type":"WebSite"}</script></head>'
        )
        write(self.root, "landing/en-US/index.html", good)
        self.assertEqual(seo_pages.page_problems("landing", "hosts"), [])
        write(self.root, "landing/en-US/index.html", good.replace('"WebSite"}', '"WebSite"'))
        self.assertTrue(any("no JSON" in p for p in seo_pages.page_problems("landing", "hosts")))

    def test_two_canonical_links_and_an_alternate_without_the_base_path_are_reported(self) -> None:
        page = PAGE.format(title="Home", route="en-US")
        write(
            self.root,
            "landing/en-US/index.html",
            page.replace(
                "</head>",
                page[page.index('<link rel="canonical"') : page.index('<link rel="alternate"')]
                + "</head>",
            ),
        )
        self.assertTrue(
            any("canonical is" in p for p in seo_pages.page_problems("landing", "hosts"))
        )
        # The alternate of de-DE misses the base path of the documentation in the layout with paths.
        write(
            self.root,
            "docs/en-US/index.html",
            PAGE.format(title="D", route="en-US").replace(
                'hreflang="de-DE" href="https://__ss_origin__.invalid/__ss_base__/en-US"',
                'hreflang="de-DE" href="https://__ss_origin__.invalid/en-US"',
            ),
        )
        problems = " ".join(seo_pages.page_problems("docs", "paths"))
        self.assertIn("is not below https://windkraft.example/docs/", problems)

    def test_an_og_image_from_another_origin_is_reported(self) -> None:
        page = PAGE.format(title="Home", route="en-US").replace(
            "https://__ss_origin__.invalid/__ss_base__/og.png", "https://cdn.example.net/og.png"
        )
        write(self.root, "landing/en-US/index.html", page)
        self.assertTrue(
            any("another origin" in p for p in seo_pages.page_problems("landing", "hosts"))
        )

    def test_every_page_of_the_app_needs_noindex(self) -> None:
        write(self.root, "app/index.html", '<meta name="robots" content="noindex, nofollow">')
        write(self.root, "app/en-US/login/index.html", "<title>x</title>")
        problems = seo_pages.app_problems("hosts")
        self.assertEqual(len(problems), 1)
        self.assertIn("login", problems[0])


def url_entry(route: str) -> str:
    """A sitemap entry with the alternate links that PAGE has in its head."""
    base = "https://__ss_origin__.invalid/__ss_base__"
    link = '<xhtml:link rel="alternate" href="{}" hreflang="{}" />'
    links = (
        link.format(f"{base}/{route}", "en-US")
        + link.format(f"{base}/{route}", "de-DE")
        + link.format(f"{base}/{route}", "x-default")
    )
    return f"<url><loc>{base}/{route}</loc>{links}</url>"


class SitemapProblemsTest(SiteCase):
    def test_lists_exactly_the_indexable_pages(self) -> None:
        for route in ("en-US", "de-DE"):
            write(self.root, f"landing/{route}/index.html", PAGE.format(title=route, route=route))
        urls = "".join(url_entry(route) for route in ("en-US", "de-DE"))
        write(self.root, "landing/sitemap.xml", f"<urlset>{urls}</urlset>")
        self.assertEqual(seo_pages.sitemap_problems("landing", "hosts"), [])
        write(self.root, "landing/sitemap.xml", f"<urlset>{url_entry('x')}</urlset>")
        problems = seo_pages.sitemap_problems("landing", "hosts")
        self.assertEqual(len(problems), 3)

    def test_follows_a_sitemap_index(self) -> None:
        write(self.root, "docs/en-US/index.html", PAGE.format(title="d", route="en-US"))
        loc = "https://__ss_origin__.invalid/__ss_base__/one.xml"
        write(
            self.root,
            "docs/sitemap.xml",
            f"<sitemapindex><sitemap><loc>{loc}</loc></sitemap></sitemapindex>",
        )
        write(self.root, "docs/one.xml", f"<urlset>{url_entry('en-US')}</urlset>")
        self.assertEqual(seo_pages.sitemap_problems("docs", "paths"), [])

    def test_a_missing_sitemap_is_reported(self) -> None:
        (self.root / "landing").mkdir()
        self.assertEqual(len(seo_pages.sitemap_problems("landing", "hosts")), 1)


class RobotsProblemsTest(SiteCase):
    def write_all(self, landing: str) -> None:
        write(self.root, "landing/robots.txt", landing)
        write(
            self.root,
            "docs/robots.txt",
            "Sitemap: https://__ss_origin__.invalid/__ss_base__/sitemap_index.xml\n",
        )
        write(self.root, "app/robots.txt", "User-agent: *\nAllow: /\n")

    def test_the_landing_page_names_its_sitemap_and_may_name_the_one_of_the_docs(self) -> None:
        self.write_all(
            "User-agent: *\nAllow: /\n\n"
            "Sitemap: https://__ss_origin__.invalid/__ss_base__/sitemap.xml\n"
            "Sitemap: https://__ss_docs_sitemap__.invalid\n"
        )
        self.assertEqual(seo_pages.robots_problems("hosts"), [])
        self.assertEqual(seo_pages.robots_problems("paths"), [])

    def test_nothing_disallows_the_app_because_a_crawler_would_never_read_noindex(self) -> None:
        self.write_all(
            "User-agent: *\nDisallow: /app/\n"
            "Sitemap: https://__ss_origin__.invalid/__ss_base__/sitemap.xml\n"
        )
        self.assertIn("hides noindex", " ".join(seo_pages.robots_problems("paths")))
        self.write_all(
            "User-agent: *\nSitemap: https://__ss_origin__.invalid/__ss_base__/sitemap.xml\n"
        )
        write(self.root, "app/robots.txt", "User-agent: *\nDisallow: /\n")
        self.assertIn("must allow crawling", " ".join(seo_pages.robots_problems("paths")))


class SitemapLocsTest(unittest.TestCase):
    def test_reads_an_index_and_a_list_of_pages(self) -> None:
        ns = 'xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"'
        index = f"<sitemapindex {ns}><sitemap><loc>https://x.example/a.xml</loc></sitemap></sitemapindex>"
        self.assertEqual(seo_browser.sitemap_locs(index), (True, ["https://x.example/a.xml"]))
        pages = f"<urlset {ns}><url><loc> https://x.example/p </loc></url></urlset>"
        self.assertEqual(seo_browser.sitemap_locs(pages), (False, ["https://x.example/p"]))

    def test_a_sitemap_that_is_no_xml_raises(self) -> None:
        with self.assertRaises(ElementTree.ParseError):
            seo_browser.sitemap_locs("<urlset>")


class SitemapAlternatesTest(SiteCase):
    def test_a_sitemap_without_an_address_and_a_missing_alternate_are_reported(self) -> None:
        page = PAGE.format(title="d", route="en-US")
        write(self.root, "docs/en-US/index.html", page)
        index = "<sitemapindex><sitemap><loc>https://__ss_origin__.invalid/__ss_base__/e.xml</loc></sitemap>"
        index += "<sitemap><loc>https://__ss_origin__.invalid/__ss_base__/empty.xml</loc></sitemap></sitemapindex>"
        write(self.root, "docs/sitemap.xml", index)
        write(self.root, "docs/empty.xml", "<urlset></urlset>")
        link = '<xhtml:link rel="alternate" href="{}" hreflang="{}" />'
        origin = "https://__ss_origin__.invalid/__ss_base__"
        links = link.format(f"{origin}/en-US", "en-US") + link.format(
            f"{origin}/en-US", "x-default"
        )
        write(
            self.root,
            "docs/e.xml",
            f"<urlset><url><loc>{origin}/en-US</loc>{links}</url></urlset>",
        )
        problems = " ".join(seo_pages.sitemap_problems("docs", "hosts"))
        self.assertIn("empty.xml lists no address", problems)
        self.assertIn("the sitemap has the alternates ['en-US', 'x-default']", problems)

    def test_a_bare_language_that_repeats_a_full_tag_is_no_difference(self) -> None:
        alternates = {"de": "https://x/de", "de-DE": "https://x/de", "en": "https://x/en-other"}
        self.assertEqual(
            seo_pages.full_alternates(alternates),
            {"de-DE": "https://x/de", "en": "https://x/en-other"},
        )


class GatewayTest(unittest.TestCase):
    def test_routes_by_the_longest_path_and_keeps_the_path(self) -> None:
        seen: list[str] = []

        class Backend(BaseHTTPRequestHandler):
            def do_GET(self) -> None:  # noqa: N802
                seen.append(f"{self.connection.getsockname()[1]}{self.path}")
                self.send_response(200)
                self.send_header("Content-Length", "2")
                self.end_headers()
                self.wfile.write(b"ok")

            def log_message(self, format: str, *args: object) -> None:  # noqa: A002
                """Stays quiet."""

        servers = [ThreadingHTTPServer(("127.0.0.1", 0), Backend) for _ in range(3)]
        for server in servers:
            threading.Thread(target=server.serve_forever, daemon=True).start()
            self.addCleanup(server.shutdown)
        routes = {
            "": servers[0].server_port,
            "/docs": servers[1].server_port,
            "/app": servers[2].server_port,
        }
        front = ThreadingHTTPServer(("127.0.0.1", 0), seo_browser.gateway(routes))
        threading.Thread(target=front.serve_forever, daemon=True).start()
        self.addCleanup(front.shutdown)
        for path in ("/", "/docs/a", "/app/b", "/application", "/docs"):
            with urllib.request.urlopen(f"http://127.0.0.1:{front.server_port}{path}") as answer:  # noqa: S310
                self.assertEqual(answer.read(), b"ok")
        ports = [server.server_port for server in servers]
        self.assertEqual(
            seen,
            [
                f"{ports[0]}/",
                f"{ports[1]}/docs/a",
                f"{ports[2]}/app/b",
                f"{ports[0]}/application",
                f"{ports[1]}/docs",
            ],
        )


class EngineTest(unittest.TestCase):
    def setUp(self) -> None:
        self.enterContext(mock.patch.object(seo_browser, "SITES_DIR", ROOT / "apps"))
        self.enterContext(mock.patch.object(seo_browser, "ThreadingHTTPServer"))
        self.enterContext(mock.patch.object(threading, "Thread"))

    def test_both_layouts_use_the_selected_engine_for_start_and_cleanup(self) -> None:
        cases = [
            ({}, "podman", False),
            ({"COMPOSE": '"docker" compose --profile seo'}, "docker", False),
            ({"COMPOSE": "podman compose", "CONTAINER": "docker"}, "podman", False),
            ({"CONTAINER": "docker"}, "docker", True),
            ({"COMPOSE": " ", "CONTAINER": "docker"}, "docker", True),
            ({"CONTAINER": " "}, "podman", False),
        ]
        for settings, engine, deprecated in cases:
            with (
                self.subTest(settings=settings),
                mock.patch.dict(os.environ, settings, clear=True),
                mock.patch.object(seo_browser, "wait_for", return_value=True),
                mock.patch.object(seo_browser, "served_problems", return_value=[]),
                mock.patch.object(subprocess, "run") as run,
                contextlib.redirect_stderr(io.StringIO()) as errors,
                contextlib.redirect_stdout(io.StringIO()),
            ):
                run.return_value.returncode = 0
                self.assertEqual(seo_browser.main([]), 0)
                commands = [c.args[0] for c in run.call_args_list if c.args[0][0] != "pnpm"]
                self.assertEqual(len(commands), 8)
                for layout in ("hosts", "paths"):
                    names = []
                    for site in ("landing", "docs", "app"):
                        name = f"windkraft-seo-{os.getpid()}-{layout}-{site}"
                        names.append(name)
                        start = commands.pop(0)
                        self.assertEqual(
                            start[:6], [engine, "run", "--rm", "--detach", "--name", name]
                        )
                        self.assertEqual(start[-1], seo_browser.base_image(site))
                        self.assertIn(f"{ROOT / 'apps' / site}:/public:ro", start)
                    self.assertEqual(commands.pop(0), [engine, "rm", "--force", *names])
                warning = errors.getvalue()
                if deprecated:
                    self.assertEqual(len(warning.splitlines()), 1)
                    self.assertIn("CONTAINER is deprecated", warning)
                    self.assertIn('COMPOSE="docker compose"', warning)
                    self.assertIn("next minor", warning)
                else:
                    self.assertEqual(warning, "")

    def test_failed_start_removes_every_attempted_container(self) -> None:
        with (
            mock.patch.dict(os.environ, {"COMPOSE": "docker compose"}, clear=True),
            mock.patch.object(
                subprocess,
                "run",
                side_effect=[None, subprocess.CalledProcessError(1, "docker"), None],
            ) as run,
            self.assertRaises(subprocess.CalledProcessError),
        ):
            seo_browser.main([])
        prefix = f"windkraft-seo-{os.getpid()}-hosts-"
        self.assertEqual(
            run.call_args_list[-1].args[0],
            ["docker", "rm", "--force", prefix + "landing", prefix + "docs"],
        )


class BrowserSettingsTest(unittest.TestCase):
    def test_every_site_gets_its_own_public_url_and_the_landing_page_knows_the_others(self) -> None:
        sites = {
            "landing": seo_browser.Site("landing", 1, ""),
            "docs": seo_browser.Site("docs", 3, "/docs"),
            "app": seo_browser.Site("app", 5, "/app"),
        }
        landing = seo_browser.server_environment(sites["landing"], sites, "http://localhost:9")
        self.assertEqual(landing["STATIC_SERVER_PUBLIC_URL"], "http://localhost:1")
        self.assertEqual(landing["STATIC_SERVER_VAR_DOCS_URL"], "http://localhost:3/docs")
        self.assertNotIn("STATIC_SERVER_VAR_API_URL", landing)
        app = seo_browser.server_environment(sites["app"], sites, "http://localhost:9")
        self.assertEqual(app["STATIC_SERVER_VAR_API_URL"], "http://localhost:9")

    def test_the_manifest_of_each_site_declares_the_variables_it_gets(self) -> None:
        sites = {
            "landing": seo_browser.Site("landing", 1, ""),
            "docs": seo_browser.Site("docs", 3, ""),
            "app": seo_browser.Site("app", 5, ""),
        }
        for name, site in sites.items():
            manifest = (ROOT / "build" / name / "static-server.yaml").read_text(encoding="utf-8")
            for key in seo_browser.server_environment(site, sites, "http://localhost:9"):
                variable = key.removeprefix("STATIC_SERVER_VAR_").lower()
                if key.startswith("STATIC_SERVER_VAR_"):
                    declared = rf"(?m)^  {variable}: \{{type: (url|text)"
                    self.assertRegex(manifest, declared, f"{name}: {key}")

    def test_the_base_image_is_pinned_by_digest(self) -> None:
        for site in ("app", "docs", "landing"):
            self.assertRegex(
                seo_browser.base_image(site),
                r"^ghcr\.io/ostendorf-cloud/static-server:\S+@sha256:[0-9a-f]{64}$",
            )


if __name__ == "__main__":
    unittest.main()
