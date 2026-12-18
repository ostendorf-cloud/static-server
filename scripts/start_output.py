# SPDX-License-Identifier: Apache-2.0
"""Writes the true output of the server for the landing page.

The hero of the landing page shows what the example site prints when it checks and when it starts.
This script runs the example image (`task image:examples`), with the settings below, and writes the
lines into `apps/landing/content/start-output.txt`. Nothing on the page is typed by hand, and the
paths in the lines are those of the image.

Usage:
    python scripts/start_output.py
"""

from __future__ import annotations

import json
import signal
import subprocess
import sys
import time
from collections.abc import Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
IMAGE = "localhost/static-server-example-site:dev"
OUTPUT = ROOT / "apps" / "landing" / "content" / "start-output.txt"
SHOWN = ("starting", "listening", "shutting down")
ENVIRONMENT: Mapping[str, str] = {
    "STATIC_SERVER_PUBLIC_URL": "https://example.com/app",
    "STATIC_SERVER_VAR_DOCS_URL": "https://example.com/docs",
}


def select_lines(lines: Sequence[str]) -> list[str]:
    """Keeps the log lines that tell how the server started and stopped, and drops the rest."""
    kept = []
    for line in lines:
        try:
            message = json.loads(line).get("msg")
        except json.JSONDecodeError:
            continue
        if message in SHOWN:
            kept.append(line.strip())
    return kept


def render(check_output: str, log_lines: Sequence[str]) -> str:
    """The text of the picture: the two commands with what they printed."""
    parts = ["$ static-server check", check_output.strip(), "", "$ static-server serve", *log_lines]
    return "\n".join(parts) + "\n"


def engine_command(*arguments: str) -> list[str]:
    """A `podman run` of the example image with the settings."""
    flags: list[str] = []
    for name, value in sorted(ENVIRONMENT.items()):
        flags += ["--env", f"{name}={value}"]
    return ["podman", "run", "--rm", "--read-only", "--cap-drop=ALL", *flags, IMAGE, *arguments]


def run() -> str:
    check = subprocess.run(  # noqa: S603
        engine_command("check"), check=True, capture_output=True, text=True
    )
    server = subprocess.Popen(  # noqa: S603
        engine_command("serve"), stdout=subprocess.PIPE, text=True
    )
    time.sleep(3.0)
    server.send_signal(signal.SIGTERM)
    out, _ = server.communicate(timeout=30)
    return render(check.stdout, select_lines(out.splitlines()))


def main(argv: Sequence[str]) -> int:
    if len(argv) != 1:
        print("usage: start_output.py", file=sys.stderr)
        return 2
    OUTPUT.parent.mkdir(parents=True, exist_ok=True)
    OUTPUT.write_text(run(), encoding="utf-8")
    print(f"start_output: wrote {OUTPUT.relative_to(ROOT)}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
