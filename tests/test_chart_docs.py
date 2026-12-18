# SPDX-License-Identifier: Apache-2.0
"""Tests of the comparison between values.yaml, the schema and the reference pages."""

import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import chart_docs  # noqa: E402

README = """\
| Key | Type | Default | Description |
|-----|------|---------|-------------|
| docs.enabled | bool | `true` | Deploy the docs. |
| docs.replicaCount | int | `1` | Pods. |
| imprintUrl | string | `""` | Imprint. |
| landing.enabled | bool | `true` | Deploy the landing page. |
| landing.replicaCount | int | `1` | Pods. |
| landing.docsUrl | string | `""` | Docs address. |
"""


class Rows(unittest.TestCase):
    def test_reads_key_type_and_default(self) -> None:
        rows = chart_docs.table_rows(README)
        self.assertIn(("imprintUrl", "string", '`""`'), rows)
        self.assertEqual(len(rows), 6)

    def test_lists_a_key_of_both_components_once(self) -> None:
        rows = chart_docs.grouped(chart_docs.table_rows(README))
        keys = [key for key, _, _ in rows]
        self.assertIn("<component>.replicaCount", keys)
        self.assertNotIn("docs.replicaCount", keys)
        self.assertIn("landing.docsUrl", keys)

    def test_keeps_both_keys_when_the_defaults_differ(self) -> None:
        text = README + '| docs.x | string | `"a"` | A. |\n| landing.x | string | `"b"` | B. |\n'
        keys = [key for key, _, _ in chart_docs.grouped(chart_docs.table_rows(text))]
        self.assertIn("docs.x", keys)
        self.assertIn("landing.x", keys)


class Compare(unittest.TestCase):
    expected = [("a", "bool", "`true`"), ("b", "string", '`""`')]

    def test_equal_lists_have_no_finding(self) -> None:
        self.assertEqual(chart_docs.compare(self.expected, self.expected, "p"), [])

    def test_a_missing_and_an_extra_key_are_found(self) -> None:
        found = [("a", "bool", "`true`"), ("c", "int", "`1`")]
        result = chart_docs.compare(self.expected, found, "p")
        self.assertEqual(len(result), 2)
        self.assertTrue(any("b is missing" in item for item in result))
        self.assertTrue(any("c is not in values.yaml" in item for item in result))

    def test_a_changed_default_is_found(self) -> None:
        found = [("a", "bool", "`false`"), ("b", "string", '`""`')]
        self.assertEqual(len(chart_docs.compare(self.expected, found, "p")), 1)


class Schema(unittest.TestCase):
    schema = {
        "properties": {
            "imprintUrl": {},
            "landing": {"properties": {"enabled": {}}},
            "docs": {"properties": {"enabled": {}}},
        }
    }

    def test_a_matching_schema_has_no_finding(self) -> None:
        rows = [("imprintUrl", "s", "d"), ("landing.enabled", "b", "d"), ("docs.enabled", "b", "d")]
        self.assertEqual(chart_docs.schema_findings(self.schema, rows), [])

    def test_a_key_that_the_schema_lacks_is_found(self) -> None:
        rows = [
            ("imprintUrl", "s", "d"),
            ("landing.enabled", "b", "d"),
            ("landing.extra", "b", "d"),
            ("docs.enabled", "b", "d"),
        ]
        result = chart_docs.schema_findings(self.schema, rows)
        self.assertEqual(result, ["values.schema.json: landing.extra is only in values.yaml"])


class RealFiles(unittest.TestCase):
    def test_the_pages_exist(self) -> None:
        for page in chart_docs.PAGES:
            self.assertTrue(page.is_file(), page)


if __name__ == "__main__":
    unittest.main()
