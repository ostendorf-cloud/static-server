# SPDX-License-Identifier: Apache-2.0
"""Builds the docs and the landing page the way their images build them.

The environment of the build is read from the Containerfile, from the ENV lines of the stage that
builds the site. A check never tests a build that differs from an image: there is one place for
the placeholders.

Usage:
    python scripts/site_build.py docs|landing
"""

from __future__ import annotations

import os
import re
import shutil
import subprocess
import sys
from collections.abc import Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SITES = ("docs", "landing")


def build_environment(containerfile_text: str) -> dict[str, str]:
    """The ENV values of the stage that builds the site, up to the line `FROM ${BASE}`.

    The runtime stage sets the variables of the server (STATIC_SERVER_*), which are no build
    settings.
    """
    stage = re.split(r"^FROM \$\{BASE\}", containerfile_text, maxsplit=1, flags=re.M)[0]
    joined = re.sub(r"\\\n\s*", " ", stage)
    values: dict[str, str] = {}
    for line in joined.splitlines():
        match = re.match(r"ENV\s+(.*)", line.strip())
        if not match:
            continue
        for pair in match.group(1).split():
            key, _, value = pair.partition("=")
            if key and not key.startswith("STATIC_SERVER_"):
                values[key] = value
    return values


def build_command(name: str) -> list[str]:
    return ["pnpm", "--filter", f"@static-server/{name}", "exec", "nuxt", "generate"]


def build(name: str, env: Mapping[str, str] | None = None) -> int:
    containerfile = ROOT / "build" / name / "Containerfile"
    values = build_environment(containerfile.read_text(encoding="utf-8"))
    output = ROOT / "apps" / name / ".output"
    shutil.rmtree(output, ignore_errors=True)
    merged = {**os.environ, **(env or {}), **values}
    result = subprocess.run(build_command(name), check=False, env=merged, cwd=ROOT)  # noqa: S603
    return result.returncode


def main(argv: Sequence[str]) -> int:
    if len(argv) != 2 or argv[1] not in SITES:
        print("usage: site_build.py docs|landing", file=sys.stderr)
        return 2
    return build(argv[1])


if __name__ == "__main__":
    sys.exit(main(sys.argv))
