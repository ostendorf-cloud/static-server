# SPDX-License-Identifier: Apache-2.0
"""Serves the landing page with the real server and takes screenshots of it for review.

Usage:
    python scripts/landing_screenshots.py <output folder>
"""

from __future__ import annotations

import os
import signal
import subprocess
import sys
import time
import urllib.error
import urllib.request
from collections.abc import Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PORT = 3299


def server_environment(port: int) -> Mapping[str, str]:
    """The settings of the server for the screenshots: the build and a local address."""
    return {
        "STATIC_SERVER_DIR": str(ROOT / "apps" / "landing" / ".output" / "public"),
        "STATIC_SERVER_MANIFEST": str(ROOT / "build" / "landing" / "static-server.yaml"),
        "STATIC_SERVER_LISTEN_ADDR": f"127.0.0.1:{port}",
        "STATIC_SERVER_PUBLIC_URL": f"http://127.0.0.1:{port}",
        "STATIC_SERVER_VAR_DOCS_URL": "https://docs.example.com",
        "STATIC_SERVER_VAR_REPOSITORY_URL": "https://github.com/example/static-server",
    }


def wait_healthy(port: int) -> None:
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/healthz", timeout=2):  # noqa: S310
                return
        except urllib.error.URLError, OSError:
            time.sleep(0.2)
    raise RuntimeError("the server did not start")


def main(argv: Sequence[str]) -> int:
    if len(argv) != 2:
        print("usage: landing_screenshots.py <output folder>", file=sys.stderr)
        return 2
    out = Path(argv[1]).resolve()
    env = {**os.environ, **server_environment(PORT)}
    server = subprocess.Popen(  # noqa: S603
        [str(ROOT / "bin" / "static-server"), "serve"], env=env, stdout=subprocess.DEVNULL
    )
    try:
        wait_healthy(PORT)
        command = [
            "pnpm", "--filter", "@static-server/landing", "exec", "node",
            "scripts/screenshots.ts", f"http://127.0.0.1:{PORT}", str(out),
        ]  # fmt: skip
        return subprocess.run(command, check=False, cwd=ROOT).returncode  # noqa: S603
    finally:
        server.send_signal(signal.SIGTERM)
        server.wait(timeout=20)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
