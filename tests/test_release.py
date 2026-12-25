# SPDX-License-Identifier: Apache-2.0
"""Tests of the release steps, with every command replaced."""

import contextlib
import io
import json
import os
import subprocess
import sys
import tempfile
import unittest
from collections.abc import Mapping, Sequence
from datetime import UTC, datetime
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import release  # noqa: E402

DIGEST = "sha256:" + "a" * 64
REVISION = "b" * 40
NOW = datetime(2026, 12, 18, 12, 0, 0, tzinfo=UTC)
REPO = "Owner/static-server"


class Recorder:
    """Records commands. A command that starts like a key of `fail` fails with its output.
    A command that starts like a key of `answers` returns that text."""

    def __init__(
        self, answers: dict[str, str] | None = None, fail: dict[str, str] | None = None
    ) -> None:
        self.commands: list[list[str]] = []
        self.answers = answers or {}
        self.fail = fail or {}

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None
    ) -> str:
        self.commands.append(list(command))
        text = " ".join(command)
        for prefix, output in self.fail.items():
            if text.startswith(prefix):
                raise subprocess.CalledProcessError(1, list(command), output=output)
        for prefix, output in self.answers.items():
            if text.startswith(prefix):
                return output
        return ""

    def started(self, prefix: str) -> list[list[str]]:
        return [c for c in self.commands if " ".join(c).startswith(prefix)]


class Tags(unittest.TestCase):
    def test_a_release_tag_gives_its_version(self) -> None:
        self.assertEqual(release.version_from_tag("v1.2.3"), "1.2.3")
        self.assertEqual(release.version_from_tag("v1.2.3-rc.1"), "1.2.3-rc.1")

    def test_anything_else_is_refused(self) -> None:
        for tag in ("1.2.3", "v1.2", "latest", "v1.2.3; rm", ""):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                release.version_from_tag(tag)

    def test_publishing_needs_the_release_workflow(self) -> None:
        with self.assertRaises(ValueError):
            release.require_workflow({})
        with self.assertRaises(ValueError):
            release.require_workflow({"GITHUB_ACTIONS": "true", "GITHUB_WORKFLOW": "check"})
        release.require_workflow({"GITHUB_ACTIONS": "true", "GITHUB_WORKFLOW": "release"})

    def test_the_signer_identity_names_the_workflow_on_main(self) -> None:
        self.assertEqual(
            release.signer_identity(REPO),
            "https://github.com/Owner/static-server/.github/workflows/release.yaml@refs/heads/main",
        )
        with self.assertRaises(ValueError):
            release.signer_identity("not a repository")


# What helm prints for a chart version that is not in the registry.
NO_CHART = (
    'Error: failed to perform "FetchReference" on source: '
    "ghcr.io/owner/charts/static-server:1.2.3: not found"
)
DIGEST_ARM = "sha256:" + "c" * 64
INDEX = "sha256:" + "d" * 64
BASE_INDEX = "sha256:" + "e" * 64


def index_json(platforms: Sequence[str] = ("amd64", "arm64"), attested: bool = True) -> str:
    """The raw index of an image: one image per platform and one attestation for each."""
    manifests: list[dict[str, object]] = []
    for position, arch in enumerate(platforms):
        image = "sha256:" + str(position + 1) * 64
        manifests.append({"digest": image, "platform": {"os": "linux", "architecture": arch}})
        if attested:
            manifests.append(
                {
                    "digest": "sha256:" + str(position + 5) * 64,
                    "platform": {"os": "unknown", "architecture": "unknown"},
                    "annotations": {
                        "vnd.docker.reference.type": "attestation-manifest",
                        "vnd.docker.reference.digest": image,
                    },
                }
            )
    return json.dumps({"manifests": manifests})


class Commands(unittest.TestCase):
    def test_the_local_build_has_both_platforms_one_tag_and_pushes_nothing(self) -> None:
        command = release.build_command("static-server", "1.2.3", REVISION, "Owner", "now")
        self.assertIn("linux/amd64,linux/arm64", command)
        tags = [command[i + 1] for i, part in enumerate(command) if part == "--tag"]
        self.assertEqual(tags, ["ghcr.io/owner/static-server:1.2.3"])
        for part in ("--push", "--sbom", "--provenance", "--output"):
            self.assertNotIn(part, command)
        self.assertFalse(any(part.startswith("BASE=") for part in command))

    def test_a_site_image_gets_the_base(self) -> None:
        base = f"ghcr.io/owner/static-server@{DIGEST}"
        command = release.build_command("docs", "1.2.3", REVISION, "Owner", "now", base)
        self.assertIn(f"BASE={base}", command)
        self.assertIn("build/docs/Containerfile", command)
        self.assertIn("ghcr.io/owner/static-server-docs:1.2.3", command)

    def test_a_platform_build_pushes_by_digest_with_sbom_and_provenance(self) -> None:
        command = release.platform_command(
            "static-server", "linux/arm64", "1.2.3", REVISION, "Owner", "now", "m.json"
        )
        self.assertEqual(command[command.index("--platform") + 1], "linux/arm64")
        self.assertIn("mode=max", command)
        self.assertTrue(
            any(part.startswith("generator=docker/buildkit-syft-scanner") for part in command)
        )
        output = command[command.index("--output") + 1]
        self.assertEqual(
            output,
            "type=image,name=ghcr.io/owner/static-server,"
            "push-by-digest=true,name-canonical=true,push=true",
        )
        self.assertNotIn("--tag", command)
        self.assertNotIn("--push", command)

    def test_a_platform_build_of_a_site_image_gets_the_base(self) -> None:
        base = f"ghcr.io/owner/static-server@{DIGEST}"
        command = release.platform_command(
            "landing", "linux/amd64", "1.2.3", REVISION, "Owner", "now", "m.json", base
        )
        self.assertIn(f"BASE={base}", command)

    def test_the_manifest_has_one_tag_and_one_source_per_digest(self) -> None:
        command = release.manifest_command(
            "ghcr.io/owner/static-server", "1.2.3", [DIGEST, DIGEST_ARM]
        )
        self.assertEqual(
            command,
            [
                "docker", "buildx", "imagetools", "create",
                "--tag", "ghcr.io/owner/static-server:1.2.3",
                f"ghcr.io/owner/static-server@{DIGEST}",
                f"ghcr.io/owner/static-server@{DIGEST_ARM}",
            ],
        )  # fmt: skip

    def test_the_digest_file_is_named_after_the_image_and_the_architecture(self) -> None:
        directory = Path("d")
        self.assertEqual(
            release.digest_file("landing", "linux/arm64", directory), directory / "landing-arm64"
        )
        with self.assertRaises(ValueError):
            release.digest_file("landing", "linux/riscv64", directory)

    def test_the_metadata_needs_a_digest(self) -> None:
        self.assertEqual(
            release.digest_from_metadata(json.dumps({"containerimage.digest": DIGEST})), DIGEST
        )
        with self.assertRaises(ValueError):
            release.digest_from_metadata("{}")


class Lookups(unittest.TestCase):
    def test_a_denied_answer_for_an_existing_package_is_an_error(self) -> None:
        run = Recorder(fail={"docker buildx imagetools inspect": "denied"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.published_digest(run, "Owner", "static-server", "1.2.3")

    def test_a_denied_answer_for_a_package_that_does_not_exist_is_absent(self) -> None:
        run = Recorder(
            fail={"docker buildx imagetools inspect": "denied", "gh api": "HTTP 404: Not Found"}
        )
        self.assertIsNone(release.published_digest(run, "Owner", "static-server", "1.2.3"))

    def test_only_a_confirmed_missing_version_is_absent(self) -> None:
        for output in (
            "ERROR: ghcr.io/owner/static-server:1.2.3: not found",
            "ERROR: ghcr.io/owner/static-server:1.2.3-rc.1: not found",
            NO_CHART,
            "gh: Package not found. (HTTP 404)",
            "manifest unknown",
            "name unknown",
        ):
            with self.subTest(output=output):
                run = Recorder(fail={"docker buildx imagetools inspect": output})
                self.assertIsNone(release.published_digest(run, "Owner", "static-server", "1.2.3"))

    def test_any_other_error_stops_the_run(self) -> None:
        for output in (
            "ERROR: ghcr.io/owner/static-server:1.2.404: connection reset by peer",
            'exec: "docker-credential-x": executable file not found in $PATH',
            "sh: docker: not found",
            f"ERROR: ghcr.io/owner/static-server@{DIGEST}: not found",
        ):
            with self.subTest(output=output):
                run = Recorder(fail={"docker buildx imagetools inspect": output})
                with self.assertRaises(subprocess.CalledProcessError):
                    release.published_digest(run, "Owner", "static-server", "1.2.404")

    def test_a_lookup_without_exactly_one_digest_builds_and_pushes_nothing(self) -> None:
        directory = Path(tempfile.mkdtemp())
        for output in ("", "no digest", f"{DIGEST}\n{INDEX}", DIGEST[:-1], DIGEST + "a"):
            for step in ("platform", "manifest"):
                with self.subTest(output=output, step=step):
                    run = Recorder(answers={"docker buildx imagetools inspect": output})
                    with self.assertRaisesRegex(ValueError, "exactly one digest"):
                        if step == "platform":
                            release.release_image_platform(
                                run, "static-server", "linux/arm64", "v1.2.3", "Owner",
                                REVISION, NOW, directory,
                            )  # fmt: skip
                        else:
                            release.release_image_manifest(
                                run, "static-server", "v1.2.3", "Owner", REPO, directory
                            )
                    self.assertEqual(len(run.commands), 1)

    def test_another_signature_error_stops_the_run(self) -> None:
        run = Recorder(fail={"cosign verify": "the transparency log is down"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.sign_if_missing(run, "ghcr.io/owner/static-server", DIGEST, REPO)


class LocalImage(unittest.TestCase):
    def test_only_a_build_runs(self) -> None:
        run = Recorder()
        release.release_image(run, "static-server", "v1.2.3", "Owner", REVISION, NOW)
        self.assertEqual(len(run.commands), 1)
        self.assertEqual(run.commands[0][:3], ["docker", "buildx", "build"])

    def test_a_site_image_without_a_published_base_falls_back_to_the_tag(self) -> None:
        run = Recorder(fail={"docker buildx imagetools inspect": "manifest unknown"})
        release.release_image(run, "docs", "v1.2.3", "Owner", REVISION, NOW)
        build = run.started("docker buildx build")[0]
        self.assertIn("BASE=ghcr.io/owner/static-server:1.2.3", build)


class FakeRegistry:
    """A runner that knows which tags are published and writes the build metadata."""

    def __init__(
        self,
        published: dict[str, str] | None = None,
        signed: bool = False,
        index: str | None = None,
    ) -> None:
        self.commands: list[list[str]] = []
        self.published = dict(published or {})
        self.signed = signed
        self.index = index if index is not None else index_json()

    def started(self, prefix: str) -> list[list[str]]:
        return [c for c in self.commands if " ".join(c).startswith(prefix)]

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None
    ) -> str:
        self.commands.append(list(command))
        text = " ".join(command)
        if text.startswith("docker buildx imagetools inspect") and "--raw" in command:
            return self.index
        if text.startswith("docker buildx imagetools inspect"):
            reference = command[4]
            if reference in self.published:
                return self.published[reference]
            raise subprocess.CalledProcessError(1, list(command), output="manifest unknown")
        if text.startswith("docker buildx imagetools create"):
            tag = command[command.index("--tag") + 1]
            self.published[tag] = INDEX
        if text.startswith("cosign verify") and not self.signed:
            raise subprocess.CalledProcessError(1, list(command), output="no signatures found")
        if text.startswith("docker buildx build"):
            metadata = json.dumps({"containerimage.digest": DIGEST})
            Path(command[command.index("--metadata-file") + 1]).write_text(metadata)
        return ""


class ImagePlatform(unittest.TestCase):
    def setUp(self) -> None:
        self.directory = Path(tempfile.mkdtemp())

    def release(self, run: FakeRegistry, name: str = "static-server") -> None:
        release.release_image_platform(
            run, name, "linux/arm64", "v1.2.3", "Owner", REVISION, NOW, self.directory
        )

    def test_a_new_version_is_built_and_its_digest_written(self) -> None:
        run = FakeRegistry()
        self.release(run)
        self.assertEqual(len(run.started("docker buildx build")), 1)
        self.assertEqual((self.directory / "static-server-arm64").read_text(), DIGEST)
        self.assertEqual(run.started("cosign"), [])

    def test_a_published_version_is_not_built_and_its_file_is_empty(self) -> None:
        run = FakeRegistry({"ghcr.io/owner/static-server:1.2.3": DIGEST})
        self.release(run)
        self.assertEqual(run.started("docker buildx build"), [])
        self.assertEqual((self.directory / "static-server-arm64").read_text(), "")

    def test_a_site_image_is_built_on_the_index_digest_of_the_base(self) -> None:
        run = FakeRegistry({"ghcr.io/owner/static-server:1.2.3": BASE_INDEX})
        self.release(run, "landing")
        build = run.started("docker buildx build")[0]
        self.assertIn(f"BASE=ghcr.io/owner/static-server@{BASE_INDEX}", build)
        self.assertTrue((self.directory / "landing-arm64").is_file())

    def test_a_site_image_needs_the_published_base(self) -> None:
        run = FakeRegistry()
        with self.assertRaises(ValueError) as caught:
            self.release(run, "docs")
        self.assertIn("base image", str(caught.exception))
        self.assertEqual(run.started("docker buildx build"), [])

    def test_an_unknown_platform_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.release_image_platform(
                FakeRegistry(), "static-server", "linux/s390x", "v1.2.3", "Owner",
                REVISION, NOW, self.directory,
            )  # fmt: skip


class ImageManifest(unittest.TestCase):
    def setUp(self) -> None:
        self.directory = Path(tempfile.mkdtemp())
        (self.directory / "static-server-amd64").write_text(DIGEST)
        (self.directory / "static-server-arm64").write_text(DIGEST_ARM)

    def release(self, run: FakeRegistry) -> None:
        release.release_image_manifest(
            run, "static-server", "v1.2.3", "Owner", REPO, self.directory
        )

    def test_the_index_is_made_from_both_digests_checked_and_signed(self) -> None:
        run = FakeRegistry()
        self.release(run)
        create = run.started("docker buildx imagetools create")
        self.assertEqual(len(create), 1)
        self.assertIn(f"ghcr.io/owner/static-server@{DIGEST}", create[0])
        self.assertIn(f"ghcr.io/owner/static-server@{DIGEST_ARM}", create[0])
        self.assertEqual(len(run.started("docker buildx imagetools inspect")), 3)
        self.assertEqual(
            run.started("cosign sign")[0],
            ["cosign", "sign", "--yes", f"ghcr.io/owner/static-server@{INDEX}"],
        )

    def test_a_published_version_is_not_created_again_and_signed_if_unsigned(self) -> None:
        run = FakeRegistry({"ghcr.io/owner/static-server:1.2.3": INDEX})
        self.release(run)
        self.assertEqual(run.started("docker buildx imagetools create"), [])
        self.assertEqual(len(run.started("cosign sign")), 1)

    def test_a_signed_published_version_is_only_verified(self) -> None:
        run = FakeRegistry({"ghcr.io/owner/static-server:1.2.3": INDEX}, signed=True)
        self.release(run)
        self.assertEqual(run.started("docker buildx imagetools create"), [])
        self.assertEqual(run.started("cosign sign"), [])
        self.assertEqual(len(run.started("cosign verify")), 1)

    def test_a_missing_or_empty_digest_file_is_an_error(self) -> None:
        (self.directory / "static-server-arm64").unlink()
        with self.assertRaises(ValueError):
            self.release(FakeRegistry())
        (self.directory / "static-server-arm64").write_text("")
        run = FakeRegistry()
        with self.assertRaises(ValueError):
            self.release(run)
        self.assertEqual(run.started("docker buildx imagetools create"), [])

    def test_an_index_that_misses_a_platform_is_not_signed(self) -> None:
        run = FakeRegistry(index=index_json(("amd64",)))
        with self.assertRaises(ValueError):
            self.release(run)
        self.assertEqual(run.started("cosign sign"), [])


class CheckIndex(unittest.TestCase):
    def check(self, index: str) -> None:
        release.check_index(Recorder(answers={"docker buildx imagetools inspect": index}),
                            "ghcr.io/owner/static-server", INDEX)  # fmt: skip

    def test_an_index_with_both_platforms_and_their_attestations_passes(self) -> None:
        self.check(index_json())

    def test_a_missing_platform_fails(self) -> None:
        with self.assertRaises(ValueError) as caught:
            self.check(index_json(("amd64",)))
        self.assertIn("linux/arm64", str(caught.exception))

    def test_a_missing_attestation_fails(self) -> None:
        with self.assertRaises(ValueError) as caught:
            self.check(index_json(attested=False))
        self.assertIn("attestation", str(caught.exception))

    def test_the_attestation_of_another_image_does_not_count(self) -> None:
        index = json.loads(index_json())
        for manifest in index["manifests"]:
            if manifest.get("annotations"):
                manifest["annotations"]["vnd.docker.reference.digest"] = "sha256:" + "9" * 64
        with self.assertRaises(ValueError):
            self.check(json.dumps(index))


class Main(unittest.TestCase):
    def test_the_publish_steps_refuse_to_run_outside_the_workflow(self) -> None:
        for argv in (
            ["release.py", "image-platform", "static-server", "linux/amd64"],
            ["release.py", "image-manifest", "static-server"],
        ):
            with (
                self.subTest(argv=argv),
                mock.patch.dict(os.environ, {"RELEASE_TAG": "v1.2.3"}, clear=True),
                mock.patch.object(release, "subprocess_runner") as runner,
                contextlib.redirect_stderr(io.StringIO()) as err,
            ):
                self.assertEqual(release.main(argv), 1)
                self.assertIn("workflow", err.getvalue())
                runner.assert_not_called()


CHART = 'version: 1.2.3\nappVersion: "1.2.3"\n'


class Verify(unittest.TestCase):
    def test_a_tag_on_main_with_a_matching_chart_passes(self) -> None:
        release.verify_tag(Recorder(answers={"git show": CHART}), "v1.2.3")

    def test_a_chart_of_another_version_fails(self) -> None:
        run = Recorder(answers={"git show": 'version: 1.2.2\nappVersion: "1.2.3"\n'})
        with self.assertRaises(ValueError):
            release.verify_tag(run, "v1.2.3")

    def test_a_tag_off_main_fails(self) -> None:
        run = Recorder(fail={"git merge-base": ""}, answers={"git show": CHART})
        with self.assertRaises(ValueError):
            release.verify_tag(run, "v1.2.3")


class Chart(unittest.TestCase):
    def chart_file(self, text: str) -> Path:
        directory = Path(tempfile.mkdtemp())
        path = directory / "charts" / "static-server" / "Chart.yaml"
        path.parent.mkdir(parents=True)
        path.write_text(text)
        return path

    def test_the_versions_of_the_chart_must_match_the_tag(self) -> None:
        release.check_chart_versions(CHART, "1.2.3")
        with self.assertRaises(ValueError):
            release.check_chart_versions(CHART, "1.2.4")

    def test_without_publish_the_chart_is_only_packaged(self) -> None:
        run = Recorder()
        release.release_chart(
            run, "v1.2.3", "Owner", REPO, False, chart_file=self.chart_file(CHART)
        )
        self.assertEqual(len(run.commands), 1)
        self.assertEqual(run.commands[0][:2], ["helm", "package"])

    def test_a_new_chart_is_pushed_and_signed(self) -> None:
        run = Recorder(
            fail={"helm pull": NO_CHART, "cosign verify": "no signatures found"},
            answers={"helm push": f"Digest: {DIGEST}"},
        )
        release.release_chart(
            run,
            "v1.2.3",
            "Owner",
            REPO,
            True,
            chart_file=self.chart_file(CHART),
            sleep=lambda _: None,
        )
        self.assertEqual(len(run.started("helm push")), 1)
        self.assertEqual(
            run.started("cosign sign")[0],
            ["cosign", "sign", "--yes", f"ghcr.io/owner/charts/static-server@{DIGEST}"],
        )

    def test_a_failed_first_push_is_tried_again(self) -> None:
        pushes: list[int] = []
        recorder = Recorder(fail={"helm pull": NO_CHART, "cosign verify": "no signatures found"})

        def run(command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None) -> str:
            if list(command)[:2] == ["helm", "push"]:
                recorder.commands.append(list(command))
                pushes.append(1)
                if len(pushes) == 1:
                    raise subprocess.CalledProcessError(1, list(command), output="unavailable")
                return f"Digest: {DIGEST}"
            return recorder(command, env, stdin)

        pauses: list[float] = []
        release.release_chart(
            run,
            "v1.2.3",
            "Owner",
            REPO,
            True,
            chart_file=self.chart_file(CHART),
            sleep=pauses.append,
        )
        self.assertEqual(len(recorder.started("helm push")), 2)
        self.assertEqual(
            recorder.started("cosign sign")[0],
            ["cosign", "sign", "--yes", f"ghcr.io/owner/charts/static-server@{DIGEST}"],
        )
        self.assertEqual(pauses, [release.PUSH_PAUSE])

    def test_a_push_that_keeps_failing_stops_the_run(self) -> None:
        run = Recorder(fail={"helm pull": NO_CHART, "helm push": "unavailable"})
        pauses: list[float] = []
        with self.assertRaises(subprocess.CalledProcessError):
            release.release_chart(
                run,
                "v1.2.3",
                "Owner",
                REPO,
                True,
                chart_file=self.chart_file(CHART),
                sleep=pauses.append,
            )
        self.assertEqual(len(run.started("helm push")), release.PUSH_ATTEMPTS)
        self.assertEqual(run.started("cosign sign"), [])
        self.assertEqual(len(pauses), release.PUSH_ATTEMPTS - 1)

    def test_a_published_chart_is_never_pushed_again(self) -> None:
        run = Recorder(answers={"helm pull": f"Digest: {DIGEST}"})
        release.release_chart(
            run,
            "v1.2.3",
            "Owner",
            REPO,
            True,
            chart_file=self.chart_file(CHART),
            sleep=lambda _: None,
        )
        self.assertEqual(run.started("helm push"), [])

    def test_a_chart_that_does_not_match_the_tag_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.release_chart(
                Recorder(),
                "v1.2.3",
                "Owner",
                REPO,
                False,
                chart_file=self.chart_file('version: 0.0.0\nappVersion: "0.0.0"\n'),
            )


class PublishRelease(unittest.TestCase):
    def test_the_draft_becomes_public(self) -> None:
        run = Recorder()
        release.publish_release(run, "v1.2.3")
        self.assertEqual(run.commands, [["gh", "release", "edit", "v1.2.3", "--draft=false"]])

    def test_a_bad_tag_is_refused(self) -> None:
        with self.assertRaises(ValueError):
            release.publish_release(Recorder(), "latest")


if __name__ == "__main__":
    unittest.main()
