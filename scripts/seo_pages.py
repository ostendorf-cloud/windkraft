# SPDX-License-Identifier: Elastic-2.0
"""Checks the built pages of the sites for search engines.

Two checks read the sites that `seo_sites.py build` made, with the values of a layout written in
as the file server does:

- `pages`: every indexable page of the landing page and the documentation has one h1, a title,
  a description, an absolute canonical link that names the page itself, an alternate link for
  every language and one for x-default, and the Open Graph and Twitter card data. No title is
  used twice. Every page of the web app says noindex.
- `sitemap`: the sitemaps of a site list exactly the indexable pages, in every language.

Both run for two layouts: every site at the root of its own host, and one host with paths.

Usage:
    python scripts/seo_pages.py pages
    python scripts/seo_pages.py sitemap
"""

from __future__ import annotations

import json
import re
import sys
from collections import Counter
from dataclasses import dataclass, field
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import urlsplit

from seo_sites import SITES_DIR, fill

# The two layouts: the origin and the base path of each site.
LAYOUTS = {
    "hosts": {
        "landing": ("https://windkraft.example", ""),
        "docs": ("https://docs.windkraft.example", ""),
        "app": ("https://app.windkraft.example", ""),
    },
    "paths": {
        "landing": ("https://windkraft.example", ""),
        "docs": ("https://windkraft.example", "/docs"),
        "app": ("https://windkraft.example", "/app"),
    },
}
LOCALES = ("en-US", "de-DE")
# Files that are no page of the site: the page of an unknown address and the fallback of the app.
NOT_PAGES = {"200.html", "404.html"}
# No folder of files is left out: the previews of the documentation layer are removed from the
# build, and a page that comes back is a page the checks read.
NOT_PAGE_PREFIXES: tuple[str, ...] = ()


@dataclass
class Page:
    """What a search engine reads of one HTML page."""

    path: str
    title: str = ""
    h1: int = 0
    meta: dict[str, list[str]] = field(default_factory=dict)
    canonicals: list[str] = field(default_factory=list)
    alternates: dict[str, str] = field(default_factory=dict)
    refresh: bool = False
    # The text of every block of structured data.
    ld: list[str] = field(default_factory=list)

    @property
    def noindex(self) -> bool:
        return any("noindex" in value for value in self.meta.get("robots", []))


class _Reader(HTMLParser):
    def __init__(self, page: Page) -> None:
        super().__init__()
        self.page = page
        self.in_title = False
        self.in_ld = False

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        a = {key: value or "" for key, value in attrs}
        if tag == "title":
            self.in_title = True
        elif tag == "script" and a.get("type") == "application/ld+json":
            self.in_ld = True
            self.page.ld.append("")
        elif tag == "h1":
            self.page.h1 += 1
        elif tag == "meta":
            name = a.get("name") or a.get("property") or ""
            if a.get("http-equiv", "").lower() == "refresh":
                self.page.refresh = True
            if name:
                self.page.meta.setdefault(name.lower(), []).append(a.get("content", ""))
        elif tag == "link":
            rel = a.get("rel", "")
            if rel == "canonical":
                self.page.canonicals.append(a.get("href", ""))
            elif rel == "alternate" and a.get("hreflang"):
                self.page.alternates[a["hreflang"]] = a.get("href", "")

    def handle_endtag(self, tag: str) -> None:
        if tag == "title":
            self.in_title = False
        elif tag == "script":
            self.in_ld = False

    def handle_data(self, data: str) -> None:
        if self.in_title:
            self.page.title += data
        elif self.in_ld:
            self.page.ld[-1] += data


def read_page(path: str, text: str) -> Page:
    page = Page(path)
    _Reader(page).feed(text)
    page.title = page.title.strip()
    return page


def url_of(path: str, origin: str, base: str) -> str:
    """The address of a built file: `guides/x/index.html` is `<origin><base>/guides/x`."""
    route = re.sub(r"(^|/)index\.html$", "", path)
    return f"{origin}{base}/{route}".rstrip("/") if route else f"{origin}{base}"


def pages_of(site: str, layout: str) -> list[Page]:
    """Every HTML page of a site, with the values of a layout written in."""
    origin, base = LAYOUTS[layout][site]
    out = []
    root = SITES_DIR / site
    for file in sorted(root.rglob("*.html")):
        relative = file.relative_to(root).as_posix()
        if relative in NOT_PAGES or relative.startswith(NOT_PAGE_PREFIXES):
            continue
        text = fill(file.read_text(encoding="utf-8"), origin, base)
        out.append(read_page(relative, text))
    return out


def indexable(pages: list[Page]) -> list[Page]:
    """The pages that belong in search results: no noindex and no redirect."""
    return [page for page in pages if not page.noindex and not page.refresh]


def page_problems(site: str, layout: str) -> list[str]:
    """What is wrong with the pages of the landing page or the documentation."""
    origin, base = LAYOUTS[layout][site]
    problems: list[str] = []
    pages = indexable(pages_of(site, layout))
    if not pages:
        return [f"{site}/{layout}: no indexable page"]
    known = {url_of(page.path, origin, base) for page in pages}
    titles: Counter[str] = Counter()
    for page in pages:
        where = f"{site}/{layout}: {page.path}"
        own = url_of(page.path, origin, base)
        if page.h1 != 1:
            problems.append(f"{where}: {page.h1} h1 elements, want 1")
        if not page.title:
            problems.append(f"{where}: no title")
        titles[page.title] += 1
        if not any(page.meta.get("description", [])):
            problems.append(f"{where}: no description")
        if page.canonicals != [own]:
            problems.append(f"{where}: canonical is {page.canonicals}, want [{own!r}]")
        # The German pages of the API reference say noindex, so a page of the reference has no
        # German alternate: a link to a page that must not be indexed is a mistake.
        wanted = ("en-US", "x-default") if page.path.startswith("api") else (*LOCALES, "x-default")
        for locale in wanted:
            href = page.alternates.get(locale)
            if not href or not href.startswith("https://"):
                problems.append(f"{where}: no absolute alternate link for {locale}")
        for locale, href in page.alternates.items():
            if href.startswith(f"{origin}{base}/") and href not in known:
                problems.append(
                    f"{where}: the alternate link for {locale} names {href}, no indexable page"
                )
        if own not in page.alternates.values():
            problems.append(f"{where}: no alternate link names the page itself")
        for key in ("og:title", "og:description", "og:image", "twitter:card"):
            if not any(page.meta.get(key, [])):
                problems.append(f"{where}: no {key}")
        image = (page.meta.get("og:image") or [""])[0]
        if image and urlsplit(image).netloc != urlsplit(origin).netloc:
            problems.append(f"{where}: og:image is from another origin: {image}")
        # Every address of the head is absolute and carries the base path of the site.
        for kind, address in [*page.alternates.items(), ("og:image", image)]:
            if address and not address.startswith(f"{origin}{base}/"):
                problems.append(f"{where}: {kind} {address} is not below {origin}{base}/")
        for key in ("og:url",):
            for address in page.meta.get(key, []):
                if not address.startswith(f"{origin}{base}"):
                    problems.append(f"{where}: {key} {address} is not below {origin}{base}")
        for block in page.ld:
            try:
                json.loads(block)
            except ValueError:
                problems.append(f"{where}: a block of structured data is no JSON")
    for title, count in titles.items():
        if count > 1:
            problems.append(f"{site}/{layout}: the title {title!r} is used on {count} pages")
    return problems


def app_problems(layout: str) -> list[str]:
    """Every page of the web app says noindex."""
    pages = pages_of("app", layout)
    problems = [f"app/{layout}: {page.path}: no noindex" for page in pages if not page.noindex]
    if not pages:
        problems.append(f"app/{layout}: no page")
    return problems


def sitemap_entries(site: str, layout: str) -> tuple[dict[str, dict[str, str]], list[str]] | None:
    """The addresses of the sitemaps with their alternate links, and the sitemaps with no address.

    None means that the site has no sitemap.xml.
    """
    origin, base = LAYOUTS[layout][site]
    root = SITES_DIR / site
    index = root / "sitemap.xml"
    if not index.exists():
        return None
    entries: dict[str, dict[str, str]] = {}
    empty: list[str] = []
    seen: set[Path] = set()
    queue = [index]
    if (root / "sitemap_index.xml").exists():
        queue.append(root / "sitemap_index.xml")
    while queue:
        file = queue.pop()
        if file in seen or not file.exists():
            continue
        seen.add(file)
        text = fill(file.read_text(encoding="utf-8"), origin, base)
        if "<sitemapindex" in text:
            for loc in re.findall(r"<loc>\s*([^<\s]+)\s*</loc>", text):
                queue.append(root / loc.removeprefix(f"{origin}{base}/"))
            continue
        blocks = re.findall(r"<url>(.*?)</url>", text, flags=re.DOTALL)
        if not blocks:
            empty.append(file.relative_to(root).as_posix())
        for block in blocks:
            loc = re.search(r"<loc>\s*([^<\s]+)\s*</loc>", block)
            if not loc:
                continue
            alternates = {}
            for tag in re.findall(r"<xhtml:link\b[^>]*>", block):
                href = re.search(r'href="([^"]*)"', tag)
                lang = re.search(r'hreflang="([^"]*)"', tag)
                if href and lang:
                    alternates[lang.group(1)] = href.group(1)
            entries[loc.group(1)] = alternates
    return entries, empty


def sitemap_problems(site: str, layout: str) -> list[str]:
    """The sitemaps list exactly the indexable pages, with the alternate links of their heads."""
    origin, base = LAYOUTS[layout][site]
    pages = {url_of(page.path, origin, base): page for page in indexable(pages_of(site, layout))}
    found = sitemap_entries(site, layout)
    if found is None:
        return [f"{site}/{layout}: no sitemap.xml"]
    entries, empty = found
    where = f"{site}/{layout}"
    problems = [f"{where}: the sitemap {name} lists no address" for name in empty]
    problems += [f"{where}: in no sitemap: {url}" for url in sorted(set(pages) - set(entries))]
    problems += [
        f"{where}: in the sitemap, not an indexable page: {url}"
        for url in sorted(set(entries) - set(pages))
    ]
    for url, page in pages.items():
        head = full_alternates(page.alternates)
        if url in entries and entries[url] != head:
            problems.append(
                f"{where}: {url}: the sitemap has the alternates {sorted(entries[url])}, "
                f"the page head has {sorted(head)}"
            )
    return problems


def full_alternates(alternates: dict[str, str]) -> dict[str, str]:
    """The alternate links of a head without a bare language that repeats a full tag.

    The documentation layer writes `de` next to `de-DE` with the same address. The sitemap has the
    full tag only, and a search engine reads the two as one.
    """
    out = dict(alternates)
    for language, href in alternates.items():
        if "-" not in language and language != "x-default":
            full = [tag for tag in alternates if tag.startswith(f"{language}-")]
            if any(alternates[tag] == href for tag in full):
                del out[language]
    return out


def robots_problems(layout: str) -> list[str]:
    """robots.txt of every site names its sitemap, and the app disallows everything."""
    problems: list[str] = []
    for site in ("landing", "docs"):
        origin, base = LAYOUTS[layout][site]
        file = SITES_DIR / site / "robots.txt"
        if not file.exists():
            problems.append(f"{site}/{layout}: no robots.txt")
            continue
        text = fill(file.read_text(encoding="utf-8"), origin, base)
        # The landing page names the sitemap of the documentation when both share a host.
        # static-server adds or removes that line, and seo_browser.py checks it on the running
        # server.
        text = "\n".join(line for line in text.splitlines() if "__ss_docs_sitemap__" not in line)
        if f"Sitemap: {origin}{base}/sitemap" not in text:
            problems.append(f"{site}/{layout}: robots.txt names no sitemap of the site")
        if "__ss_" in text:
            problems.append(f"{site}/{layout}: robots.txt has a placeholder")
        if "Disallow: /app" in text:
            problems.append(f"{site}/{layout}: robots.txt disallows the app, which hides noindex")
    # A crawler that obeys Disallow never reads noindex, so the app lets crawlers in.
    app = SITES_DIR / "app" / "robots.txt"
    if not app.exists() or "Disallow: /" in app.read_text(encoding="utf-8"):
        problems.append(f"app/{layout}: robots.txt must allow crawling, so noindex is seen")
    return problems


def run(check: str) -> int:
    problems: list[str] = []
    for layout in LAYOUTS:
        if check == "pages":
            problems += (
                page_problems("landing", layout)
                + page_problems("docs", layout)
                + app_problems(layout)
            )
        else:
            problems += (
                sitemap_problems("landing", layout)
                + sitemap_problems("docs", layout)
                + robots_problems(layout)
            )
    for problem in problems:
        print(f"seo_pages: {problem}", file=sys.stderr)
    if problems:
        print(f"seo_pages: {len(problems)} problems", file=sys.stderr)
        return 1
    print(f"seo_pages: the {check} check passed in {len(LAYOUTS)} layouts")
    return 0


def main(argv: list[str]) -> int:
    if len(argv) != 2 or argv[1] not in {"pages", "sitemap"}:
        print("usage: seo_pages.py <pages|sitemap>", file=sys.stderr)
        return 2
    return run(argv[1])


if __name__ == "__main__":
    sys.exit(main(sys.argv))
