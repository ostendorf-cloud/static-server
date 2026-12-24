# SPDX-License-Identifier: Apache-2.0
"""Tests of the agent skill, the manifests of its plugin and the version of the plugin."""

import json
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SKILL = ROOT / "skills" / "static-server" / "SKILL.md"


def read(path: str) -> str:
    return (ROOT / path).read_text(encoding="utf-8")


def skill_parts() -> tuple[dict[str, str], str]:
    """Returns the front matter, one line for each key, and the body of the skill."""
    _, front, body = SKILL.read_text(encoding="utf-8").split("---\n", 2)
    pairs = (line.split(": ", 1) for line in front.splitlines())
    return {key: value.strip('"') for key, value in pairs}, body


class Skill(unittest.TestCase):
    def test_the_name_is_the_folder(self) -> None:
        front, _ = skill_parts()
        self.assertEqual(front["name"], SKILL.parent.name)

    def test_the_description_and_the_body_stay_short(self) -> None:
        front, body = skill_parts()
        self.assertLessEqual(len(front["description"]), 240)
        self.assertLessEqual(len(body.split()), 300)

    def test_the_body_and_the_references_name_each_other(self) -> None:
        _, body = skill_parts()
        linked = set(re.findall(r"\]\((references/[^)#]+)\)", body))
        files = {f"references/{path.name}" for path in (SKILL.parent / "references").iterdir()}
        self.assertEqual(linked, files)


class Plugin(unittest.TestCase):
    def test_the_plugin_and_the_marketplace_are_named_alike(self) -> None:
        plugin = json.loads(read(".claude-plugin/plugin.json"))
        marketplace = json.loads(read(".claude-plugin/marketplace.json"))
        self.assertEqual(plugin["name"], "static-server")
        self.assertEqual(marketplace["name"], "static-server")
        self.assertEqual([entry["name"] for entry in marketplace["plugins"]], ["static-server"])

    def test_the_version_is_the_version_of_the_chart(self) -> None:
        chart = re.search(r"^version: (\S+)$", read("charts/static-server/Chart.yaml"), re.M)
        self.assertIsNotNone(chart)
        self.assertEqual(json.loads(read(".claude-plugin/plugin.json"))["version"], chart[1])

    def test_a_release_sets_the_version(self) -> None:
        entry = "  - path: .claude-plugin/plugin.json\n    updater: json\n    key: version\n"
        self.assertIn(entry, read("release-me.yaml"))


if __name__ == "__main__":
    unittest.main()
