# SPDX-License-Identifier: Apache-2.0
"""Tests that Renovate finds the pinned image of the chart test in values.yaml."""

import json
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def manager() -> dict[str, object]:
    config = json.loads((ROOT / "renovate.json").read_text(encoding="utf-8"))
    (candidate,) = config["customManagers"]
    assert isinstance(candidate, dict)
    return candidate


def matches(text: str) -> list[re.Match[str]]:
    """Applies the match string. JavaScript writes a group (?<name>...), Python (?P<name>...)."""
    strings = manager()["matchStrings"]
    assert isinstance(strings, list)
    return [
        found
        for pattern in strings
        for found in re.finditer(re.sub(r"\(\?<(\w+)>", r"(?P<\1>", pattern), text)
    ]


class TestImageIsFound(unittest.TestCase):
    def test_only_the_shared_preset_sets_update_policy(self) -> None:
        config = json.loads((ROOT / "renovate.json").read_text(encoding="utf-8"))
        self.assertEqual(config["extends"], ["github>ostendorf-cloud/skills//renovate/default"])
        for key in ("minimumReleaseAge", "automerge", "packageRules"):
            self.assertNotIn(key, config)

    def test_the_tag_only_helm_manager_skips_the_digest_pinned_chart(self) -> None:
        config = json.loads((ROOT / "renovate.json").read_text(encoding="utf-8"))
        self.assertEqual(
            config.get("helm-values"), {"ignorePaths": ["charts/static-server/values.yaml"]}
        )

    def test_the_manager_reads_the_values_file_of_the_chart_with_the_docker_datasource(
        self,
    ) -> None:
        candidate = manager()
        self.assertEqual(candidate["customType"], "regex")
        self.assertEqual(candidate["datasourceTemplate"], "docker")
        patterns = candidate["managerFilePatterns"]
        assert isinstance(patterns, list)
        self.assertRegex("charts/static-server/values.yaml", patterns[0].strip("/"))

    def test_it_finds_name_tag_and_digest_in_the_real_values_file(self) -> None:
        text = (ROOT / "charts" / "static-server" / "values.yaml").read_text(encoding="utf-8")
        (found,) = matches(text)
        self.assertEqual(found["depName"], "curlimages/curl")
        self.assertRegex(found["currentValue"], r"^\d+\.\d+\.\d+$")
        self.assertRegex(found["currentDigest"], r"^sha256:[a-f0-9]{64}$")

    def test_it_matches_the_three_keys_even_with_comments_between_them(self) -> None:
        text = (
            'testImage:\n  # -- a\n  repository: example/tool\n  # -- b\n  tag: "1.2.3"\n'
            '  # -- c\n  digest: "sha256:' + "a" * 64 + '"\n'
        )
        (found,) = matches(text)
        self.assertEqual((found["depName"], found["currentValue"]), ("example/tool", "1.2.3"))

    def test_it_does_not_match_a_digest_that_is_no_digest(self) -> None:
        text = 'repository: example/tool\ntag: "1.2.3"\ndigest: "latest"\n'
        self.assertEqual(matches(text), [])

    def test_the_chart_pins_the_default_by_digest(self) -> None:
        text = (ROOT / "charts" / "static-server" / "values.yaml").read_text(encoding="utf-8")
        self.assertRegex(text, r'digest: "sha256:[a-f0-9]{64}"')


if __name__ == "__main__":
    unittest.main()
