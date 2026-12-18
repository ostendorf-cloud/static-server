# SPDX-License-Identifier: Apache-2.0
"""Tests of the lines the landing page shows."""

import json
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import start_output  # noqa: E402


def line(message: str) -> str:
    return json.dumps({"time": "2026-12-18T09:00:00Z", "level": "INFO", "msg": message})


class SelectLines(unittest.TestCase):
    def test_keeps_the_start_and_stop_lines(self) -> None:
        lines = [line("starting"), line("listening"), line("request"), line("shutting down")]
        self.assertEqual(
            start_output.select_lines(lines),
            [line("starting"), line("listening"), line("shutting down")],
        )

    def test_drops_text_that_is_no_log_line(self) -> None:
        self.assertEqual(start_output.select_lines(["panic: x", "", line("request")]), [])


class Render(unittest.TestCase):
    def test_shows_both_commands_and_their_output(self) -> None:
        text = start_output.render("ok: mode site\n", [line("starting")])
        self.assertTrue(text.startswith("$ static-server check\nok: mode site\n"))
        self.assertIn("$ static-server serve\n" + line("starting"), text)
        self.assertTrue(text.endswith("\n"))


class Command(unittest.TestCase):
    def test_the_command_is_a_hardened_run_of_the_example(self) -> None:
        command = start_output.engine_command("check")
        for part in ("--read-only", "--cap-drop=ALL", start_output.IMAGE):
            self.assertIn(part, command)
        self.assertEqual(command[-1], "check")


class Committed(unittest.TestCase):
    def test_the_committed_file_holds_real_log_lines(self) -> None:
        path = start_output.OUTPUT
        if not path.exists():
            self.skipTest("the landing page content is not generated yet")
        lines = path.read_text(encoding="utf-8").splitlines()
        messages = [json.loads(item)["msg"] for item in lines if item.startswith("{")]
        self.assertEqual(messages, ["starting", "listening", "shutting down"])


if __name__ == "__main__":
    unittest.main()
