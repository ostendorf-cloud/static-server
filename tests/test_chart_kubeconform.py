# SPDX-License-Identifier: Apache-2.0
"""Tests of the chart check with fake kubeconform results and pauses."""

import contextlib
import io
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import chart_kubeconform  # noqa: E402

HOSTS, MINIMAL = FILES = [Path("hosts-values.yaml"), Path("minimal-values.yaml")]
URL = "https://schemas.example.org/v1.33.0-standalone-strict/service-v1.json"
REFUSED = f"failed downloading schema at {URL}: giving up after 3 attempt(s)"
STOPPED = subprocess.TimeoutExpired("kubeconform", 90)
ALL_PAUSES = [30, 60, 120, 240, 480]


def result(code: int, stdout: str = "", stderr: str = "") -> subprocess.CompletedProcess[str]:
    return subprocess.CompletedProcess(["kubeconform"], code, stdout, stderr)


def failure(*resources: tuple[str, str]) -> subprocess.CompletedProcess[str]:
    entries = [
        {"kind": "Service", "name": "site-docs", "status": status, "msg": message}
        for status, message in resources
    ]
    return result(1, json.dumps({"resources": entries}))


VALID = result(0, '{"resources": []}')
DOWNLOAD = failure(("statusError", REFUSED))


class Check(unittest.TestCase):
    def run_check(self, *results) -> list[str]:
        """Runs the check with one result for each run of kubeconform, and uses all of them."""
        self.pauses: list[float] = []
        validate = mock.Mock(side_effect=results)
        with contextlib.redirect_stderr(io.StringIO()):
            problems = chart_kubeconform.check(FILES, validate, self.pauses.append)
        self.files = [call.args[0] for call in validate.call_args_list]
        self.assertEqual(len(self.files), len(results))
        return problems

    def test_a_valid_chart_passes_without_a_pause(self):
        self.assertEqual(self.run_check(VALID, VALID), [])
        self.assertEqual(self.pauses, [])

    def test_a_refused_download_is_repeated(self):
        self.assertEqual(self.run_check(DOWNLOAD, VALID, VALID, VALID), [])
        self.assertEqual(self.pauses, [30])

    def test_a_download_refused_to_the_end_fails_and_names_the_schema(self):
        problems = self.run_check(*[DOWNLOAD, VALID] * 6)
        self.assertEqual(problems, [f"hosts-values.yaml: {REFUSED}"])
        self.assertEqual(self.pauses, ALL_PAUSES)

    def test_a_stopped_run_ends_the_try_and_is_repeated(self):
        self.assertEqual(self.run_check(STOPPED, VALID, VALID), [])
        self.assertEqual(self.files, [HOSTS, HOSTS, MINIMAL])
        self.assertEqual(self.pauses, [30])

    def test_a_run_stopped_to_the_end_fails_and_names_the_values_file_and_the_limit(self):
        problems = self.run_check(*[STOPPED] * 6)
        self.assertEqual(problems, ["hosts-values.yaml: kubeconform did not finish in 90 seconds"])
        self.assertEqual(self.pauses, ALL_PAUSES)

    def test_an_error_of_the_chart_fails_at_once_also_next_to_a_refused_download(self):
        for status, message in (
            ("statusInvalid", "replicas: expected integer, but got string"),
            ("statusError", "could not find schema for Service"),
        ):
            error = (status, message)
            for results in (
                [failure(error)],
                [failure(("statusError", REFUSED), error)],
                [DOWNLOAD, failure(error)],
            ):
                with self.subTest(status=status, results=results):
                    problems = self.run_check(*results)
                    name = FILES[len(results) - 1].name
                    self.assertEqual(problems, [f"{name}: Service site-docs: {message}"])
                    self.assertEqual(self.pauses, [])

    def test_an_error_without_json_fails_at_once(self):
        problems = self.run_check(result(1, stderr="failed opening cache folder\n"))
        self.assertEqual(
            problems, ["hosts-values.yaml: kubeconform failed: failed opening cache folder"]
        )
        self.assertEqual(self.pauses, [])


class Kubeconform(unittest.TestCase):
    def test_a_run_has_the_limit_and_the_cache_folder_exists(self):
        with (
            tempfile.TemporaryDirectory() as directory,
            mock.patch.object(chart_kubeconform, "CACHE", Path(directory) / "schemas"),
            mock.patch.object(subprocess, "run", return_value=VALID) as run,
        ):
            chart_kubeconform.kubeconform(HOSTS)
            self.assertTrue(chart_kubeconform.CACHE.is_dir())
        self.assertEqual(run.call_args.kwargs["timeout"], 90)


if __name__ == "__main__":
    unittest.main()
