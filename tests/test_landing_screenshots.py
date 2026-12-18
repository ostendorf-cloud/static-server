# SPDX-License-Identifier: Apache-2.0
"""Tests of the settings of the screenshot run."""

import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import landing_screenshots  # noqa: E402


class ServerEnvironment(unittest.TestCase):
    def test_serves_the_build_on_the_loopback_with_its_own_address(self) -> None:
        env = landing_screenshots.server_environment(3299)
        self.assertEqual(env["STATIC_SERVER_LISTEN_ADDR"], "127.0.0.1:3299")
        self.assertEqual(env["STATIC_SERVER_PUBLIC_URL"], "http://127.0.0.1:3299")
        self.assertTrue(env["STATIC_SERVER_MANIFEST"].endswith("build/landing/static-server.yaml"))

    def test_uses_example_addresses_only(self) -> None:
        env = landing_screenshots.server_environment(1)
        for key in ("STATIC_SERVER_VAR_DOCS_URL", "STATIC_SERVER_VAR_REPOSITORY_URL"):
            self.assertIn("example", env[key])


if __name__ == "__main__":
    unittest.main()
