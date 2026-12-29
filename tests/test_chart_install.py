# SPDX-License-Identifier: Apache-2.0
"""Tests of the chart install check."""

import re
import sys
import unittest
from contextlib import redirect_stderr, redirect_stdout
from io import StringIO
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest.mock import patch

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import chart_install  # noqa: E402

KUBECONFIG = "/tmp/kubeconfig"


class Layouts(unittest.TestCase):
    def test_both_layouts_have_a_values_file_that_exists(self) -> None:
        for values, _ in chart_install.LAYOUTS.values():
            self.assertTrue((chart_install.CHART / "ci" / values).is_file(), values)

    def test_every_layout_asks_both_sites(self) -> None:
        for _, expectations in chart_install.LAYOUTS.values():
            self.assertEqual({e.component for e in expectations}, {"landing", "docs"})


class NegativeCase(unittest.TestCase):
    def test_the_patch_points_the_service_at_a_port_without_a_listener(self) -> None:
        command = chart_install.break_service_command(KUBECONFIG, "landing")
        self.assertIn(chart_install.service_name("landing"), command)
        self.assertIn(f'"targetPort":{chart_install.WRONG_PORT}', command[-1])
        self.assertNotEqual(chart_install.WRONG_PORT, 3000)


class Diagnosis(unittest.TestCase):
    def test_a_failed_test_prints_the_pods_their_description_and_their_logs(self) -> None:
        commands = [" ".join(c) for c in chart_install.diagnostic_commands(KUBECONFIG, "ns")]
        self.assertTrue(any(c.endswith("get pods --output wide") for c in commands))
        self.assertTrue(any("describe pods" in c for c in commands))
        self.assertTrue(any("logs" in c and "--all-containers" in c for c in commands))
        self.assertTrue(any("get events" in c for c in commands))
        self.assertTrue(all("--namespace ns" in c for c in commands))


class Commands(unittest.TestCase):
    def test_the_install_uses_the_local_images_and_never_pulls(self) -> None:
        command = chart_install.install_command(KUBECONFIG, "hosts-values.yaml")
        self.assertIn("landing.imagePullPolicy=Never", command)
        self.assertIn("docs.imageTag=local", command)
        self.assertIn("landing.imageRepository=localhost/static-server-landing", command)

    def test_the_install_leaves_out_the_httproutes_that_the_cluster_cannot_hold(self) -> None:
        command = chart_install.install_command(KUBECONFIG, "hosts-values.yaml")
        self.assertIn("httpRouteEnabled=false", command)

    def test_the_site_images_are_built_on_the_base_image(self) -> None:
        commands = chart_install.build_commands("podman")
        self.assertEqual(len(commands), 3)
        self.assertIn(f"BASE={chart_install.BASE}", commands[1])
        self.assertIn(f"BASE={chart_install.BASE}", commands[2])


class Cluster(unittest.TestCase):
    def test_the_k3s_image_is_pinned_by_tag_and_digest(self) -> None:
        pattern = r"^rancher/k3s:v\d+\.\d+\.\d+-k3s\d+@sha256:[a-f0-9]{64}$"
        self.assertRegex(chart_install.K3S_IMAGE, pattern)

    def test_the_k3s_tag_is_the_kubernetes_version_of_kubectl(self) -> None:
        mise = (ROOT / "mise.toml").read_text(encoding="utf-8")
        match = re.search(r'^kubectl = "([^"]+)"', mise, re.MULTILINE)
        assert match is not None
        self.assertIn(f":v{match.group(1)}-k3s", chart_install.K3S_IMAGE)

    def test_the_cluster_is_privileged_local_and_enforces_the_policy(self) -> None:
        command = chart_install.cluster_command("docker", "n", 4242)
        self.assertIn("--privileged", command)
        self.assertIn("127.0.0.1:4242:6443", command)
        self.assertEqual([c for c in command if c.startswith("127.0.0.1")], ["127.0.0.1:4242:6443"])
        for component in ("traefik", "servicelb", "metrics-server"):
            self.assertIn(f"--disable={component}", command)
        self.assertNotIn("--disable-network-policy", command)

    def test_the_cluster_name_holds_the_process_id(self) -> None:
        self.assertEqual(chart_install.cluster_name(7), "static-server-chart-7")

    def test_docker_saves_the_platform_of_the_machine(self) -> None:
        save = chart_install.save_command
        self.assertEqual(
            save("docker", "img", "a.tar", "x86_64"),
            ["docker", "save", "--output", "a.tar", "--platform", "linux/amd64", "img"],
        )
        self.assertIn("linux/arm64", save("docker", "img", "a.tar", "aarch64"))
        self.assertEqual(
            save("podman", "img", "a.tar", "x86_64"), ["podman", "save", "--output", "a.tar", "img"]
        )

    def test_the_kubeconfig_gets_the_published_port(self) -> None:
        raw = "server: https://127.0.0.1:6443\n"
        text = chart_install.kubeconfig_text(raw, 5555)
        self.assertEqual(text, "server: https://127.0.0.1:5555\n")


class Kubeconfig(unittest.TestCase):
    def test_every_command_names_the_kubeconfig(self) -> None:
        commands = [
            chart_install.install_command(KUBECONFIG, "hosts-values.yaml"),
            *chart_install.diagnostic_commands(KUBECONFIG, "ns"),
            chart_install.break_service_command(KUBECONFIG, "landing"),
            chart_install.policy_probe_command(KUBECONFIG, "img"),
        ]
        for command in commands:
            index = command.index("--kubeconfig")
            self.assertEqual(command[index + 1], KUBECONFIG)


class Policy(unittest.TestCase):
    def test_the_install_turns_the_network_policy_on(self) -> None:
        command = chart_install.install_command(KUBECONFIG, "hosts-values.yaml")
        self.assertIn("networkPolicyEnabled=true", command)

    def test_the_probe_runs_in_the_default_namespace_and_requests_both_ports(self) -> None:
        command = chart_install.policy_probe_command(KUBECONFIG, "img")
        self.assertEqual(command[command.index("--namespace") + 1], "default")
        self.assertIn("img", command)
        self.assertIn(":3000/healthz", command[-1])
        self.assertIn("-metrics.static-server:9091/metrics", command[-1])

    def test_probe_follows_chart_tag_and_digest_on_both_engines(self) -> None:
        values = (chart_install.CHART / "values.yaml").read_text(encoding="utf-8")
        block = values.split("\ntestImage:\n")[1].split("\n\n")[0]
        repository, tag, digest = re.findall(r'^  \w+: "?([^"\s]+)', block, re.MULTILINE)
        new_digest = "sha256:" + ("a" if digest[-1] != "a" else "b") * 64
        for engine in ("docker", "podman"):
            for version, pin in ((tag, digest), (tag, new_digest), ("test-tag", digest)):
                with self.subTest(engine=engine, tag=version, digest=pin):
                    updated = values.replace(digest, pin).replace(
                        f'tag: "{tag}"', f'tag: "{version}"'
                    )
                    self.check_probe(engine, updated, f"{repository}:{version}@{pin}")

    def check_probe(self, engine: str, values: str, expected: str) -> None:
        with (
            TemporaryDirectory() as tmp,
            patch.object(chart_install, "CHART", Path(tmp)),
            patch.object(chart_install, "run", return_value="http: open\nmetrics: blocked") as run,
            patch.object(chart_install, "start_cluster", return_value=KUBECONFIG),
            patch.object(chart_install, "port_forward"),
            patch.object(chart_install, "get"),
            patch.object(chart_install, "missing", return_value=[]),
            patch.object(chart_install, "check_negative", return_value=[]),
            redirect_stdout(StringIO()),
        ):
            (Path(tmp) / "values.yaml").write_text(values, encoding="utf-8")
            self.assertEqual(chart_install.main(["--engine", engine]), 0)
        commands = [call.args[0] for call in run.call_args_list]
        self.assertEqual(commands[0][0], engine)
        (probe,) = [cmd for cmd in commands if cmd[0] == "kubectl" and "policy-probe" in cmd]
        self.assertEqual(probe[probe.index("run") + 1], "policy-probe")
        self.assertEqual(probe.count("--image"), 1)
        image = probe[probe.index("--image") + 1]
        self.assertEqual(image, expected)
        self.assertEqual(image.count("sha256:"), 1)
        self.assertIn(":3000/healthz", probe[-1])
        self.assertIn("-metrics.static-server:9091/metrics", probe[-1])

    def test_only_the_top_level_test_image_supplies_the_pin(self) -> None:
        digest = "sha256:" + "f" * 64
        values = (
            "other:\n  testImage:\n    repository: ignored\n"
            "testImage: # Helm test\n  repository: 'example/tool'\n  # version\n"
            f'  tag: "v1" # stable\n  digest: {digest}\nsite:\n  tag: ignored\n'
        )
        self.assertEqual(chart_install.test_image_of(values), f"example/tool:v1@{digest}")

    def test_image_scalars_must_be_strings(self) -> None:
        digest = "sha256:" + "a" * 64
        values = f"testImage:\n  repository: 'true'\n  tag: \"123\"\n  digest: {digest}\n"
        self.assertEqual(chart_install.test_image_of(values), f"true:123@{digest}")
        self.check_error(
            values.replace("'true'", "true"), "line 2: expected a string for testImage.repository"
        )
        for scalar in ("123", "1.5", "1e4", "0x10", "1_000", "yes", "OFF"):
            self.check_error(
                values.replace('"123"', scalar), "line 3: expected a string for testImage.tag"
            )

    def test_invalid_chart_stops_before_any_command(self) -> None:
        digest = "sha256:" + "a" * 64
        values = f"testImage:\n  repository: example/tool\n  tag: v1\n  digest: {digest}\n"
        self.check_error(None, "Errno")
        self.check_error("other:\n  testImage:\n", "testImage")
        self.check_error(values * 2, "duplicate testImage")
        for key, value, invalid in (
            ("repository", "example/tool", ["example/tool:v1", "a b", "a//b"]),
            ("tag", "v1", ["-bad", "v1@bad", '"v1']),
            ("digest", digest, ["sha256:" + digest, digest[:-1], digest.upper(), digest + "a"]),
        ):
            field = f"  {key}: {value}\n"
            self.check_error(values.replace(field, "") + "other:\n" + field, key)
            self.check_error(values + field, key)
            for bad in ["", '""', "null", *invalid]:
                self.check_error(values.replace(value, bad), key)

    def check_error(self, values: str | None, reason: str) -> None:
        with (
            self.subTest(values=values, reason=reason),
            TemporaryDirectory() as tmp,
            patch.object(chart_install, "CHART", Path(tmp)),
            patch.object(
                chart_install, "run", side_effect=AssertionError("unexpected command")
            ) as run,
            redirect_stderr(StringIO()) as stderr,
        ):
            path = Path(tmp) / "values.yaml"
            if values is not None:
                path.write_text(values, encoding="utf-8")
            self.assertEqual(chart_install.main([]), 1)
            run.assert_not_called()
            (message,) = stderr.getvalue().splitlines()
            self.assertIn(str(path), message)
            self.assertIn(reason, message)
            if values and values.startswith("testImage:"):
                self.assertRegex(message, r"line \d+")

    def test_an_open_site_and_blocked_metrics_are_no_finding(self) -> None:
        self.assertEqual(chart_install.policy_findings("http: open\nmetrics: blocked\n"), [])

    def test_open_metrics_are_a_finding(self) -> None:
        findings = chart_install.policy_findings("http: open\nmetrics: open\n")
        self.assertEqual(len(findings), 1)
        self.assertIn("blocks nothing", findings[0])

    def test_a_blocked_site_is_a_finding(self) -> None:
        findings = chart_install.policy_findings("http: blocked\nmetrics: blocked\n")
        self.assertEqual(len(findings), 1)
        self.assertIn("cannot reach the site", findings[0])

    def test_a_missing_metrics_line_is_not_taken_for_a_policy_that_blocks_nothing(self) -> None:
        findings = chart_install.policy_findings("http: open\n")
        self.assertEqual(len(findings), 1)
        self.assertNotIn("blocks nothing", findings[0])

    def test_no_output_is_a_finding(self) -> None:
        self.assertEqual(len(chart_install.policy_findings("")), 1)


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
