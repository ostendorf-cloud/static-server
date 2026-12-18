# SPDX-License-Identifier: Apache-2.0
"""Tests of the pure parts of the chart install check."""

import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import chart_install  # noqa: E402


class Layouts(unittest.TestCase):
    def test_both_layouts_have_a_values_file_that_exists(self) -> None:
        for values, _ in chart_install.LAYOUTS.values():
            self.assertTrue((chart_install.CHART / "ci" / values).is_file(), values)

    def test_every_layout_asks_both_sites(self) -> None:
        for _, expectations in chart_install.LAYOUTS.values():
            self.assertEqual({e.component for e in expectations}, {"landing", "docs"})


class NegativeCase(unittest.TestCase):
    def test_the_patch_points_the_service_at_a_port_without_a_listener(self) -> None:
        command = chart_install.break_service_command("landing")
        self.assertIn(chart_install.service_name("landing"), command)
        self.assertIn(f'"targetPort":{chart_install.WRONG_PORT}', command[-1])
        self.assertNotEqual(chart_install.WRONG_PORT, 3000)


class Diagnosis(unittest.TestCase):
    def test_a_failed_test_prints_the_pods_their_description_and_their_logs(self) -> None:
        commands = [" ".join(c) for c in chart_install.diagnostic_commands("ns")]
        self.assertTrue(any(c.endswith("get pods --output wide") for c in commands))
        self.assertTrue(any("describe pods" in c for c in commands))
        self.assertTrue(any("logs" in c and "--all-containers" in c for c in commands))
        self.assertTrue(any("get events" in c for c in commands))
        self.assertTrue(all("--namespace ns" in c for c in commands))


class Commands(unittest.TestCase):
    def test_the_install_uses_the_local_images_and_never_pulls(self) -> None:
        command = chart_install.install_command("hosts-values.yaml")
        self.assertIn("landing.imagePullPolicy=Never", command)
        self.assertIn("docs.imageTag=local", command)
        self.assertIn("landing.imageRepository=localhost/static-server-landing", command)

    def test_the_install_leaves_out_the_httproutes_that_the_cluster_cannot_hold(self) -> None:
        self.assertIn("httpRouteEnabled=false", chart_install.install_command("hosts-values.yaml"))

    def test_the_site_images_are_built_on_the_base_image(self) -> None:
        commands = chart_install.build_commands("podman")
        self.assertEqual(len(commands), 3)
        self.assertIn(f"BASE={chart_install.BASE}", commands[1])
        self.assertIn(f"BASE={chart_install.BASE}", commands[2])


class Missing(unittest.TestCase):
    def test_an_answer_without_the_text_is_reported(self) -> None:
        expectation = chart_install.Expectation("docs", "/x", "https://example.com/x")
        self.assertEqual(len(chart_install.missing([expectation], {expectation: "nothing"})), 1)
        self.assertEqual(
            chart_install.missing([expectation], {expectation: "see https://example.com/x"}), []
        )
        self.assertEqual(len(chart_install.missing([expectation], {})), 1)


if __name__ == "__main__":
    unittest.main()
