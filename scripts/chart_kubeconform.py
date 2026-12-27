# SPDX-License-Identifier: Apache-2.0
"""Checks that the rendered chart is valid Kubernetes, once with each file in ci/.

kubeconform keeps the schemas in .task/kubeconform. A schema that cannot be downloaded is
requested again after a pause. An invalid resource, a missing schema and every other error fail
at once.

Usage:
    python scripts/chart_kubeconform.py
"""

from __future__ import annotations

import json
import subprocess
import sys
import tempfile
import time
from collections.abc import Callable, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHART = ROOT / "charts" / "static-server"
CACHE = ROOT / ".task" / "kubeconform"
KUBERNETES_VERSION = "1.33.0"
# Both sources are pinned to a commit, because the cache is keyed by URL. It is one location,
# because kubeconform does not cache the 404 of a first one.
SCHEMAS = (
    "https://raw.githubusercontent.com/"
    '{{if eq .Group "gateway.networking.k8s.io"}}'
    "datreeio/CRDs-catalog/3b743852b824013b4c6f16fbe7668882adb3e9af/"
    "{{.Group}}/{{.ResourceKind}}_{{.ResourceAPIVersion}}"
    "{{else}}"
    "yannh/kubernetes-json-schema/d1c4696e4196b30341bd6831f1eaead0585ce936/"
    "{{.NormalizedKubernetesVersion}}-standalone{{.StrictSuffix}}/"
    "{{.ResourceKind}}{{.KindSuffix}}"
    "{{end}}.json"
)
PAUSES = (30, 60, 120, 240, 480)
# Without a connection kubeconform runs for minutes before it gives up.
RUN_LIMIT = 90
REFUSED = "failed downloading schema"

# Runs kubeconform on one file. Raises subprocess.TimeoutExpired when it was stopped.
Validate = Callable[[Path], subprocess.CompletedProcess[str]]


def render(directory: Path) -> list[Path]:
    """Renders the chart once per values file in ci/."""
    rendered = []
    for values in sorted((CHART / "ci").glob("*-values.yaml")):
        target = directory / values.name
        with target.open("w", encoding="utf-8") as output:
            subprocess.run(
                ["helm", "template", "site", str(CHART), "--values", str(values)],
                check=True,
                stdout=output,
            )
        rendered.append(target)
    if not rendered:
        raise ValueError(f"no values file in {CHART / 'ci'}")
    return rendered


def kubeconform(file: Path) -> subprocess.CompletedProcess[str]:
    CACHE.mkdir(parents=True, exist_ok=True)
    command = [
        "kubeconform", "-strict", "-output", "json",
        "-kubernetes-version", KUBERNETES_VERSION,
        "-cache", str(CACHE),
        "-schema-location", SCHEMAS,
        str(file),
    ]  # fmt: skip
    return subprocess.run(command, check=False, capture_output=True, text=True, timeout=RUN_LIMIT)


def is_refused(resource: dict[str, str]) -> bool:
    return resource["status"] == "statusError" and resource["msg"].startswith(REFUSED)


def check_file(file: Path, validate: Validate) -> tuple[list[str], list[str]]:
    """Returns the errors of the chart and the refused downloads of one file."""
    result = validate(file)
    if result.returncode == 0:
        return [], []
    try:
        resources = json.loads(result.stdout)["resources"]
    except ValueError, KeyError:
        resources = []
    if not resources:
        output = (result.stderr or result.stdout).strip()
        return [f"{file.name}: kubeconform failed: {output}"], []
    errors = [
        f"{file.name}: {entry['kind']} {entry['name']}: {entry['msg']}"
        for entry in resources
        if not is_refused(entry)
    ]
    refused = {f"{file.name}: {entry['msg']}" for entry in resources if is_refused(entry)}
    return errors, sorted(refused)


def check(files: Sequence[Path], validate: Validate, sleep: Callable[[float], None]) -> list[str]:
    """Returns one line per problem. Only refused downloads are repeated, after a pause."""
    refused: list[str] = []
    for pause in (0, *PAUSES):
        if pause:
            print("\n".join(refused), file=sys.stderr)
            print(f"next try in {pause} seconds", file=sys.stderr, flush=True)
            sleep(pause)
        refused = []
        for file in files:
            try:
                errors, downloads = check_file(file, validate)
            except subprocess.TimeoutExpired:
                refused.append(f"{file.name}: kubeconform did not finish in {RUN_LIMIT} seconds")
                break
            if errors:
                return errors
            refused += downloads
        if not refused:
            return []
    return refused


def main() -> int:
    with tempfile.TemporaryDirectory() as directory:
        try:
            files = render(Path(directory))
            problems = check(files, kubeconform, time.sleep)
        except (OSError, ValueError, subprocess.CalledProcessError) as error:
            problems = [str(error)]
    for problem in problems:
        print(f"chart_kubeconform: {problem}", file=sys.stderr)
    if problems:
        return 1
    print(f"the chart is valid with {', '.join(file.name for file in files)}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
