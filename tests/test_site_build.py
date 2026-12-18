# SPDX-License-Identifier: Apache-2.0
"""Tests of the build environment of the sites."""

import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import site_build  # noqa: E402

CONTAINERFILE = """\
ARG BASE=x
FROM node AS site
ENV A=1 \\
    B=https://__ss_origin__.invalid/__ss_base__
RUN build
FROM ${BASE}
ENV STATIC_SERVER_PUBLIC_URL=https://example.com C=3
"""


class BuildEnvironment(unittest.TestCase):
    def test_takes_the_env_of_the_site_stage_with_continued_lines(self) -> None:
        self.assertEqual(
            site_build.build_environment(CONTAINERFILE),
            {"A": "1", "B": "https://__ss_origin__.invalid/__ss_base__"},
        )

    def test_leaves_out_the_runtime_stage(self) -> None:
        self.assertNotIn("C", site_build.build_environment(CONTAINERFILE))

    def test_reads_the_real_containerfiles(self) -> None:
        for name in site_build.SITES:
            text = (ROOT / "build" / name / "Containerfile").read_text(encoding="utf-8")
            values = site_build.build_environment(text)
            self.assertEqual(values["NUXT_APP_BASE_URL"], "/__ss_base__/")
            self.assertTrue(all(not key.startswith("STATIC_SERVER_") for key in values))

    def test_the_command_builds_one_app(self) -> None:
        self.assertEqual(
            site_build.build_command("docs")[:3], ["pnpm", "--filter", "@static-server/docs"]
        )


if __name__ == "__main__":
    unittest.main()
