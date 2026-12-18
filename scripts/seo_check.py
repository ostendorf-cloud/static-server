# SPDX-License-Identifier: Apache-2.0
"""Search engine checks of the landing page and the documentation, against the real server.

The two sites are built as the images build them (placeholders in the files). This script starts
`bin/static-server` for each site with the settings of a layout and reads what it answers:

- one origin with paths: the landing page at the root and the documentation at /docs, behind a
  small front server that sends /docs to the documentation, as an ingress does;
- every site at its own origin.

In each layout every page that a sitemap lists must answer 200 and have one h1, a unique title, a
description, one absolute canonical link that names the page, alternate links for every language
and x-default, Open Graph and Twitter card data, and no placeholder. The picture of the link
preview must exist at 1200 by 630 pixels on the origin of the page. robots.txt must name the
sitemaps, and a page that is not listed is not checked.

Usage:
    python scripts/seo_check.py
"""

from __future__ import annotations

import json
import os
import re
import signal
import socket
import struct
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass, field
from html.parser import HTMLParser
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent.parent
BINARY = ROOT / "bin" / "static-server"
LOCALES = ("en-US", "de-DE")
DEFAULT_LOCALE = "en-US"
MARKER = "__ss_"
OG_SIZE = (1200, 630)
# The pages of the documentation that show placeholders, written with the escape of a marker.
MARKER_PAGES = (
    "/concepts/placeholders",
    "/guides/move-a-site-image",
    "/guides/serve-a-site-below-a-path",
    "/reference/manifest",
    "/reference/settings",
)


@dataclass
class Page:
    """What a search engine reads from the head and the body of a page."""

    lang: str = ""
    title: str = ""
    h1: int = 0
    meta: dict[str, str] = field(default_factory=dict)
    canonicals: list[str] = field(default_factory=list)
    alternates: dict[str, str] = field(default_factory=dict)
    jsonld: list[str] = field(default_factory=list)


class _Reader(HTMLParser):
    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.page = Page()
        self._in_title = False
        self._in_jsonld = False
        self._buffer = ""

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        a = {key: value or "" for key, value in attrs}
        if tag == "html":
            self.page.lang = a.get("lang", "")
        elif tag == "title":
            self._in_title = True
        elif tag == "h1":
            self.page.h1 += 1
        elif tag == "meta":
            key = a.get("name") or a.get("property")
            if key:
                self.page.meta[key] = a.get("content", "")
        elif tag == "link":
            rel = a.get("rel", "").split()
            if "canonical" in rel:
                self.page.canonicals.append(a.get("href", ""))
            if "alternate" in rel and a.get("hreflang"):
                self.page.alternates[a["hreflang"]] = a.get("href", "")
        elif tag == "script" and a.get("type") == "application/ld+json":
            self._in_jsonld = True
            self._buffer = ""

    def handle_endtag(self, tag: str) -> None:
        if tag == "title":
            self._in_title = False
        elif tag == "script" and self._in_jsonld:
            self._in_jsonld = False
            self.page.jsonld.append(self._buffer)

    def handle_data(self, data: str) -> None:
        if self._in_title:
            self.page.title += data
        elif self._in_jsonld:
            self._buffer += data


def parse_page(text: str) -> Page:
    reader = _Reader()
    reader.feed(text)
    reader.close()
    return reader.page


def parse_sitemap(text: str) -> list[str]:
    """The addresses of a sitemap or of a sitemap index, in order."""
    return re.findall(r"<loc>\s*([^<\s]+)\s*</loc>", text)


def png_size(data: bytes) -> tuple[int, int] | None:
    """The width and height of a PNG file, or None when the bytes are no PNG."""
    if len(data) < 24 or data[:8] != b"\x89PNG\r\n\x1a\n":
        return None
    width, height = struct.unpack(">II", data[16:24])
    return width, height


def locale_of(url: str, base: str) -> str:
    """The language of a page address: the first segment below the base path."""
    path = urlsplit(url).path
    rest = path[len(base) :] if path.startswith(base) else path
    first = rest.strip("/").split("/")[0]
    return first if first in LOCALES else DEFAULT_LOCALE


def counterpart(url: str, base: str, locale: str) -> str:
    """The address of the same page in another language. The default has no prefix."""
    parts = urlsplit(url)
    rest = parts.path[len(base) :]
    segments = [s for s in rest.split("/") if s]
    if segments and segments[0] in LOCALES:
        segments = segments[1:]
    if locale != DEFAULT_LOCALE:
        segments.insert(0, locale)
    return f"{parts.scheme}://{parts.netloc}{base}/{'/'.join(segments)}".rstrip("/") or url


def check_page(page: Page, url: str, base: str, locales: Sequence[str]) -> list[str]:
    """Findings for one indexable page."""
    findings = []
    origin = "{0.scheme}://{0.netloc}".format(urlsplit(url))
    if not page.title.strip():
        findings.append("no title")
    if not page.meta.get("description", "").strip():
        findings.append("no description")
    if page.h1 != 1:
        findings.append(f"{page.h1} h1 elements, want 1")
    if len(page.canonicals) != 1:
        findings.append(f"{len(page.canonicals)} canonical links, want 1")
    elif page.canonicals[0].rstrip("/") != url.rstrip("/"):
        findings.append(f"the canonical link is {page.canonicals[0]}, want {url}")
    if not page.lang:
        findings.append("the html element has no lang")
    for want in [*locales, "x-default"]:
        href = page.alternates.get(want)
        if not href:
            findings.append(f"no alternate link for {want}")
        elif not href.startswith(origin + base):
            findings.append(
                f"the alternate link for {want} is {href}, want it below {origin}{base}"
            )
    for key in ("og:title", "og:description", "og:image", "og:url", "og:type", "twitter:card"):
        if not page.meta.get(key):
            findings.append(f"no {key}")
    image = page.meta.get("og:image", "")
    if image and not image.startswith(origin):
        findings.append(f"og:image is not on the origin of the page: {image}")
    for block in page.jsonld:
        try:
            json.loads(block)
        except json.JSONDecodeError:
            findings.append("the structured data is no JSON")
    return findings


def check_unique_titles(titles: Mapping[str, str]) -> list[str]:
    """Findings for pages that share a title."""
    seen: dict[str, str] = {}
    findings = []
    for url, title in sorted(titles.items()):
        key = title.strip()
        if key in seen:
            findings.append(f"{url}: the title {key!r} is the title of {seen[key]} too")
        seen.setdefault(key, url)
    return findings


Fetch = Callable[[str], tuple[int, dict[str, str], bytes]]


def fetch(url: str) -> tuple[int, dict[str, str], bytes]:
    request = urllib.request.Request(url, headers={"Accept-Encoding": "identity"})  # noqa: S310
    try:
        with urllib.request.urlopen(request, timeout=10) as response:  # noqa: S310
            return response.status, dict(response.headers), response.read()
    except urllib.error.HTTPError as error:
        return error.code, dict(error.headers), error.read()


def check_site(
    name: str,
    origin: str,
    base: str,
    sitemap: str,
    extra_sitemaps: Sequence[str] = (),
    get: Fetch = fetch,
) -> list[str]:
    """Reads the sitemap of a site and checks every page it lists, and robots.txt.

    `sitemap` is the path of the sitemap of this site below its base path. robots.txt must name it,
    and must name every address in `extra_sitemaps` too.
    """
    prefix = f"{name}: "
    findings: list[str] = []
    root = origin + base
    status, _, robots = get(root + "/robots.txt")
    robots_text = robots.decode("utf-8", "replace")
    if status != 200:
        findings.append(f"{prefix}robots.txt answers {status}")
    named = [
        line.split(":", 1)[1].strip()
        for line in robots_text.splitlines()
        if line.lower().startswith("sitemap:")
    ]
    index_url = root + sitemap
    if index_url not in named:
        findings.append(f"{prefix}robots.txt does not name {index_url}: {robots_text!r}")
        return findings
    findings += [
        f"{prefix}robots.txt does not name {url}" for url in extra_sitemaps if url not in named
    ]
    status, _, body = get(index_url)
    if status != 200:
        return [*findings, f"{prefix}the sitemap {index_url} answers {status}"]
    pages: list[str] = []
    for loc in parse_sitemap(body.decode()):
        if loc.endswith(".xml"):
            status, _, sub = get(loc)
            if status != 200:
                findings.append(f"{prefix}the sitemap {loc} answers {status}")
                continue
            pages += parse_sitemap(sub.decode())
        else:
            pages.append(loc)
    if not pages:
        findings.append(f"{prefix}the sitemap lists no page")
    titles: dict[str, str] = {}
    for url in pages:
        if MARKER in url:
            findings.append(f"{prefix}{url}: the sitemap holds a placeholder")
            continue
        status, headers, content = get(url)
        text = content.decode("utf-8", "replace")
        if status != 200:
            findings.append(f"{prefix}{url} answers {status}")
            continue
        if (
            MARKER in text
            and not url.endswith(MARKER_PAGES)
            and not any(m in url for m in MARKER_PAGES)
        ):
            findings.append(f"{prefix}{url}: the page holds a placeholder")
        if (
            "noindex" in headers.get("X-Robots-Tag", "")
            or "noindex" in text.lower().split("<body")[0]
        ):
            findings.append(f"{prefix}{url}: an indexable page says noindex")
        page = parse_page(text)
        titles[url] = page.title
        findings += [f"{prefix}{url}: {f}" for f in check_page(page, url, base, LOCALES)]
        if page.lang != locale_of(url, base):
            findings.append(f"{prefix}{url}: lang is {page.lang}, want {locale_of(url, base)}")
    findings += [f"{prefix}{f}" for f in check_unique_titles(titles)]
    # The picture of the link preview of the first page.
    if pages:
        first = parse_page(get(pages[0])[2].decode("utf-8", "replace"))
        image = first.meta.get("og:image", "")
        if image:
            status, headers, data = get(image)
            size = png_size(data)
            if status != 200 or not headers.get("Content-Type", "").startswith("image/"):
                findings.append(f"{prefix}the preview picture {image} answers {status}")
            elif size is not None and size != OG_SIZE:
                findings.append(
                    f"{prefix}the preview picture is {size[0]}x{size[1]}, "
                    f"want {OG_SIZE[0]}x{OG_SIZE[1]}"
                )
    return findings


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def start_site(
    name: str, port: int, public_url: str, variables: Mapping[str, str]
) -> subprocess.Popen[bytes]:
    env = {
        **os.environ,
        "STATIC_SERVER_DIR": str(ROOT / "apps" / name / ".output" / "public"),
        "STATIC_SERVER_MANIFEST": str(ROOT / "build" / name / "static-server.yaml"),
        "STATIC_SERVER_LISTEN_ADDR": f"127.0.0.1:{port}",
        "STATIC_SERVER_PUBLIC_URL": public_url,
        "STATIC_SERVER_LOG_LEVEL": "warn",
        **{f"STATIC_SERVER_VAR_{key.upper()}": value for key, value in variables.items()},
    }
    process = subprocess.Popen([str(BINARY), "serve"], env=env, stdout=subprocess.DEVNULL)  # noqa: S603
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        try:
            if fetch(f"http://127.0.0.1:{port}/healthz")[0] == 200:
                return process
        except OSError:
            time.sleep(0.1)
    process.kill()
    raise RuntimeError(f"{name} did not start")


def front_server(port: int, routes: Mapping[str, int]) -> ThreadingHTTPServer:
    """Sends a path prefix to a backend, like an ingress. The longest prefix wins."""

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self) -> None:  # noqa: N802
            prefix = max((p for p in routes if self.path.startswith(p)), key=len)
            url = f"http://127.0.0.1:{routes[prefix]}{self.path}"
            status, headers, body = fetch(url)
            self.send_response(status)
            for key, value in headers.items():
                if key.lower() not in {"transfer-encoding", "connection", "content-length"}:
                    self.send_header(key, value)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, format: str, *args: object) -> None:  # noqa: A002
            return

    server = ThreadingHTTPServer(("127.0.0.1", port), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server


def run_layout(layout: str) -> list[str]:
    processes: list[subprocess.Popen[bytes]] = []
    server: ThreadingHTTPServer | None = None
    try:
        landing_port, docs_port = free_port(), free_port()
        if layout == "one origin":
            front = free_port()
            origin = f"http://127.0.0.1:{front}"
            landing = (origin, "")
            docs = (origin, "/docs")
            server = front_server(front, {"": landing_port, "/docs": docs_port})
        else:
            landing = (f"http://127.0.0.1:{landing_port}", "")
            docs = (f"http://127.0.0.1:{docs_port}", "")
        docs_url = docs[0] + docs[1]
        processes.append(
            start_site("landing", landing_port, landing[0] + landing[1], {"docs_url": docs_url})
        )
        processes.append(start_site("docs", docs_port, docs_url, {}))
        # When the docs share the host, the landing page names their sitemap in its robots.txt: a
        # robots.txt counts only at the root of a host.
        shared = [docs_url + "/sitemap_index.xml"] if layout == "one origin" else []
        findings = check_site("landing", landing[0], landing[1], "/sitemap.xml", shared)
        findings += check_site("docs", docs[0], docs[1], "/sitemap_index.xml")
        return [f"{layout}: {finding}" for finding in findings]
    finally:
        if server:
            server.shutdown()
        for process in processes:
            process.send_signal(signal.SIGTERM)
            process.wait(timeout=20)


def main(argv: Sequence[str]) -> int:
    if len(argv) != 1:
        print("usage: seo_check.py", file=sys.stderr)
        return 2
    findings: list[str] = []
    for layout in ("one origin", "own origins"):
        findings += run_layout(layout)
    for finding in findings:
        print(f"seo: {finding}", file=sys.stderr)
    print("seo:", "failed" if findings else "ok")
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
