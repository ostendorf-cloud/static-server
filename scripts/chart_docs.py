# SPDX-License-Identifier: Apache-2.0
"""Checks that the reference of the chart values in the docs and the schema match values.yaml.

The source is the table that helm-docs writes from values.yaml. The reference pages
(`docs/04.reference/6.chart-values.md` and the German one) must list exactly the same keys with
the same type and default. A key that both components have with the same type and default is
listed once as `<component>.key`. The schema (`values.schema.json`) must name exactly the same
keys. The descriptions are the words of the page and are not compared.

Usage:
    python scripts/chart_docs.py check
    python scripts/chart_docs.py rows
"""

from __future__ import annotations

import json
import re
import subprocess
import sys
from collections.abc import Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHART = ROOT / "charts" / "static-server"
PAGES = (
    ROOT / "docs" / "04.reference" / "6.chart-values.md",
    ROOT / "docs" / "de" / "04.reference" / "6.chart-values.md",
)
COMPONENTS = ("landing", "docs")

Row = tuple[str, str, str]


def table_rows(text: str) -> list[Row]:
    """The (key, type, default) of every row of the first table in a text that has four columns."""
    rows: list[Row] = []
    for line in text.splitlines():
        if not line.startswith("|") or set(line.replace("|", "").strip()) <= {"-", " "}:
            continue
        cells = [cell.strip() for cell in re.split(r"(?<!\\)\|", line.strip().strip("|"))]
        if len(cells) < 4:
            continue
        key = cells[0].strip("`")
        if key in {"Key", "Schlüssel"}:
            continue
        rows.append((key, cells[1], cells[2]))
    return rows


def grouped(rows: Sequence[Row]) -> list[Row]:
    """Lists a key of both components once, as `<component>.key`, when type and default agree."""
    by_suffix: dict[str, dict[str, Row]] = {}
    for key, kind, default in rows:
        component, _, suffix = key.partition(".")
        if component in COMPONENTS and suffix:
            by_suffix.setdefault(suffix, {})[component] = (key, kind, default)
    out: list[Row] = []
    for key, kind, default in rows:
        component, _, suffix = key.partition(".")
        if component not in COMPONENTS or not suffix:
            out.append((key, kind, default))
            continue
        pair = by_suffix[suffix]
        same = len(pair) == len(COMPONENTS) and len({(r[1], r[2]) for r in pair.values()}) == 1
        if not same:
            out.append((key, kind, default))
        elif component == COMPONENTS[0]:
            out.append((f"<component>.{suffix}", kind, default))
    return sorted(out)


def compare(expected: Sequence[Row], found: Sequence[Row], name: str) -> list[str]:
    """Findings for the differences between two lists of rows."""
    findings = []
    have = {key: (kind, default) for key, kind, default in found}
    want = {key: (kind, default) for key, kind, default in expected}
    for key in sorted(want.keys() - have.keys()):
        findings.append(f"{name}: the key {key} is missing")
    for key in sorted(have.keys() - want.keys()):
        findings.append(f"{name}: the key {key} is not in values.yaml")
    for key in sorted(want.keys() & have.keys()):
        if want[key] != have[key]:
            findings.append(
                f"{name}: {key} has type {have[key][0]} and default {have[key][1]}, "
                f"values.yaml has {want[key][0]} and {want[key][1]}"
            )
    return findings


def schema_findings(schema: dict[str, object], rows: Sequence[Row]) -> list[str]:
    """Findings when the schema names other keys than values.yaml."""
    properties = schema.get("properties")
    assert isinstance(properties, dict)
    want_top = {key.split(".", 1)[0] for key, _, _ in rows if not key.startswith("<component>.")}
    want_top |= set(COMPONENTS)
    findings = []
    for key in sorted(want_top ^ set(properties)):
        side = "the schema" if key in properties else "values.yaml"
        findings.append(f"values.schema.json: the key {key} is only in {side}")
    for component in COMPONENTS:
        sub = properties.get(component)
        assert isinstance(sub, dict)
        have = set(sub.get("properties", {}))
        want = {key.split(".", 1)[1] for key, _, _ in rows if key.startswith(component + ".")}
        for key in sorted(want ^ have):
            side = "the schema" if key in have else "values.yaml"
            findings.append(f"values.schema.json: {component}.{key} is only in {side}")
    return findings


def values_table() -> str:
    """The README that helm-docs writes for the chart, without writing it."""
    result = subprocess.run(  # noqa: S603
        ["helm-docs", "--chart-search-root", "charts", "--log-level", "error", "--dry-run"],
        cwd=ROOT,
        check=True,
        capture_output=True,
        text=True,
    )
    return result.stdout


def check() -> list[str]:
    rows = table_rows(values_table())
    findings = schema_findings(json.loads((CHART / "values.schema.json").read_text()), rows)
    expected = grouped(rows)
    for page in PAGES:
        found = table_rows(page.read_text(encoding="utf-8"))
        findings += compare(expected, found, str(page.relative_to(ROOT)))
    return findings


def main(argv: Sequence[str]) -> int:
    if len(argv) != 2 or argv[1] not in {"check", "rows"}:
        print("usage: chart_docs.py check|rows", file=sys.stderr)
        return 2
    if argv[1] == "rows":
        for key, kind, default in grouped(table_rows(values_table())):
            print(f"| `{key}` | {kind} | {default} |")
        return 0
    findings = check()
    for finding in findings:
        print(f"chart docs: {finding}", file=sys.stderr)
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
