# SPDX-License-Identifier: Apache-2.0
"""Tests of the findings of the image check. They run without a container engine."""

import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import image_check  # noqa: E402

GOOD_CONFIG = {
    "User": "65532:65532",
    "Entrypoint": ["/static-server"],
    "Labels": {name: "x" for name in image_check.REQUIRED_LABELS},
}
GOOD_CONTAINER = {
    "HostConfig": {
        "ReadonlyRootfs": True,
        "SecurityOpt": ["no-new-privileges"],
        "NetworkMode": "none",
    },
    "EffectiveCaps": None,
    "BoundingCaps": None,
}
GOOD_HEADERS = {
    "Content-Security-Policy": "default-src 'self'; object-src 'none'; frame-ancestors 'none'",
    "X-Content-Type-Options": "nosniff",
    "Referrer-Policy": "same-origin",
    "Cross-Origin-Opener-Policy": "same-origin",
}


class ImageFindings(unittest.TestCase):
    def test_a_good_image_has_none(self) -> None:
        self.assertEqual(image_check.image_findings(GOOD_CONFIG), [])

    def test_root_is_found(self) -> None:
        findings = image_check.image_findings({**GOOD_CONFIG, "User": ""})
        self.assertEqual(len(findings), 1)
        self.assertIn("runs as", findings[0])

    def test_a_shell_entrypoint_is_found(self) -> None:
        findings = image_check.image_findings({**GOOD_CONFIG, "Entrypoint": ["/bin/sh"]})
        self.assertIn("entrypoint", findings[0])

    def test_a_missing_label_is_found(self) -> None:
        labels = dict(GOOD_CONFIG["Labels"])
        del labels["org.opencontainers.image.licenses"]
        findings = image_check.image_findings({**GOOD_CONFIG, "Labels": labels})
        self.assertEqual(findings, ["the label org.opencontainers.image.licenses is missing"])


class ContainerFindings(unittest.TestCase):
    def test_a_hardened_container_has_none(self) -> None:
        self.assertEqual(image_check.container_findings(GOOD_CONTAINER, True), [])

    def test_a_writable_file_system_is_found(self) -> None:
        host = {**GOOD_CONTAINER["HostConfig"], "ReadonlyRootfs": False}
        findings = image_check.container_findings({**GOOD_CONTAINER, "HostConfig": host}, True)
        self.assertEqual(findings, ["the root file system is writable"])

    def test_capabilities_are_found(self) -> None:
        findings = image_check.container_findings(
            {**GOOD_CONTAINER, "BoundingCaps": ["CAP_KILL"]}, True
        )
        self.assertEqual(findings, ["the container holds capabilities"])

    def test_privilege_gain_is_found(self) -> None:
        host = {**GOOD_CONTAINER["HostConfig"], "SecurityOpt": []}
        findings = image_check.container_findings({**GOOD_CONTAINER, "HostConfig": host}, True)
        self.assertEqual(findings, ["the container may gain privileges"])

    def test_the_network_counts_only_for_an_isolated_run(self) -> None:
        host = {**GOOD_CONTAINER["HostConfig"], "NetworkMode": "bridge"}
        container = {**GOOD_CONTAINER, "HostConfig": host}
        self.assertEqual(len(image_check.container_findings(container, True)), 1)
        self.assertEqual(image_check.container_findings(container, False), [])


class HeaderFindings(unittest.TestCase):
    def test_good_headers_have_none(self) -> None:
        self.assertEqual(image_check.header_findings(GOOD_HEADERS), [])

    def test_header_names_are_case_insensitive(self) -> None:
        lowered = {key.lower(): value for key, value in GOOD_HEADERS.items()}
        self.assertEqual(image_check.header_findings(lowered), [])

    def test_unsafe_code_is_found(self) -> None:
        headers = {
            **GOOD_HEADERS,
            "Content-Security-Policy": GOOD_HEADERS["Content-Security-Policy"]
            + "; script-src 'unsafe-inline'",
        }
        self.assertEqual(image_check.header_findings(headers), ["the policy allows unsafe code"])

    def test_webassembly_is_no_unsafe_code(self) -> None:
        policy = GOOD_HEADERS["Content-Security-Policy"] + "; script-src 'self' 'wasm-unsafe-eval'"
        headers = {**GOOD_HEADERS, "Content-Security-Policy": policy}
        self.assertEqual(image_check.header_findings(headers), [])

    def test_a_missing_header_is_found(self) -> None:
        headers = {
            key: value for key, value in GOOD_HEADERS.items() if key != "X-Content-Type-Options"
        }
        self.assertEqual(len(image_check.header_findings(headers)), 1)


class Commands(unittest.TestCase):
    def test_the_hardened_run_has_every_flag(self) -> None:
        command = image_check.hardened_run_command("podman", "c", "i", {"A": "1"}, False)
        for flag in (
            "--read-only",
            "--cap-drop=ALL",
            "--security-opt=no-new-privileges",
            "--network=none",
        ):
            self.assertIn(flag, command)
        self.assertEqual(command[-1], "i")
        self.assertIn("A=1", command)

    def test_a_published_run_has_a_network_and_a_loopback_port(self) -> None:
        command = image_check.hardened_run_command("podman", "c", "i", {}, True)
        self.assertNotIn("--network=none", command)
        self.assertIn("127.0.0.1::3000", command)

    def test_a_site_image_is_built_from_the_root_on_the_base(self) -> None:
        command = image_check.build_site_command("podman", "docs", "base", "img")
        self.assertEqual(command[-1], ".")
        self.assertIn("BASE=base", command)
        self.assertIn("build/docs/Containerfile", command)

    def test_every_image_has_a_page_a_prefix_and_settings(self) -> None:
        for name in (*image_check.EXAMPLES, *image_check.SITE_IMAGES):
            self.assertIn(name, image_check.PAGES)
            self.assertIn(name, image_check.PREFIXES)
            self.assertIn(name, image_check.EXAMPLE_ENV)
            self.assertTrue(image_check.PAGES[name].startswith(image_check.PREFIXES[name] or "/"))

    def test_the_base_build_gets_version_and_revision(self) -> None:
        command = image_check.build_base_command("podman", "img", "1.2.3", "abc")
        self.assertIn("VERSION=1.2.3", command)
        self.assertIn("REVISION=abc", command)


if __name__ == "__main__":
    unittest.main()
