# SPDX-License-Identifier: Apache-2.0
"""Tests that Renovate finds the pinned image of the chart test in values.yaml."""

import json
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def manager() -> dict[str, object]:
    config = json.loads((ROOT / "renovate.json").read_text())
    for candidate in config["customManagers"]:
        if any("values" in pattern for pattern in candidate["managerFilePatterns"]):
            return candidate
    raise AssertionError("no custom manager for values.yaml")


def match(text: str) -> re.Match[str] | None:
    """Applies the match string. JavaScript writes a group (?<name>...), Python (?P<name>...)."""
    strings = manager()["matchStrings"]
    assert isinstance(strings, list)
    return re.search(re.sub(r"\(\?<(\w+)>", r"(?P<\1>", strings[0]), text)


class TestImageIsFound(unittest.TestCase):
    def test_the_manager_reads_the_values_file_of_the_chart_with_the_docker_datasource(
        self,
    ) -> None:
        candidate = manager()
        self.assertEqual(candidate["customType"], "regex")
        self.assertEqual(candidate["datasourceTemplate"], "docker")
        self.assertTrue(
            re.match(
                str(candidate["managerFilePatterns"][0]).strip("/"),
                "charts/static-server/values.yaml",
            )
        )

    def test_it_finds_name_tag_and_digest_in_the_real_values_file(self) -> None:
        text = (ROOT / "charts" / "static-server" / "values.yaml").read_text()
        found = match(text)
        self.assertIsNotNone(found)
        assert found is not None
        self.assertEqual(found["depName"], "curlimages/curl")
        self.assertRegex(found["currentValue"], r"^\d+\.\d+\.\d+$")
        self.assertRegex(found["currentDigest"], r"^sha256:[a-f0-9]{64}$")

    def test_it_matches_the_three_keys_even_with_comments_between_them(self) -> None:
        text = (
            'testImage:\n  # -- a\n  repository: example/tool\n  # -- b\n  tag: "1.2.3"\n'
            '  # -- c\n  digest: "sha256:' + "a" * 64 + '"\n'
        )
        found = match(text)
        assert found is not None
        self.assertEqual((found["depName"], found["currentValue"]), ("example/tool", "1.2.3"))

    def test_it_does_not_match_a_digest_that_is_no_digest(self) -> None:
        text = 'repository: example/tool\ntag: "1.2.3"\ndigest: "latest"\n'
        self.assertIsNone(match(text))

    def test_the_chart_pins_the_default_by_digest(self) -> None:
        text = (ROOT / "charts" / "static-server" / "values.yaml").read_text()
        self.assertRegex(text, r'digest: "sha256:[a-f0-9]{64}"')


if __name__ == "__main__":
    unittest.main()
