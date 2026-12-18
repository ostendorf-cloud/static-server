"""Tests of the release steps, with every command replaced."""

import json
import subprocess
import sys
import unittest
from collections.abc import Mapping, Sequence
from datetime import UTC, datetime
from pathlib import Path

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


class Build(unittest.TestCase):
    def test_the_image_has_one_tag_and_no_latest(self) -> None:
        command = release.build_command("1.2.3", REVISION, "Owner", "now", "m.json", True)
        tags = [command[i + 1] for i, part in enumerate(command) if part == "--tag"]
        self.assertEqual(tags, ["ghcr.io/owner/static-server:1.2.3"])

    def test_a_publish_build_pushes_with_sbom_and_provenance(self) -> None:
        command = release.build_command("1.2.3", REVISION, "Owner", "now", "m.json", True)
        self.assertIn("--push", command)
        self.assertIn("mode=max", command)
        self.assertTrue(
            any(part.startswith("generator=docker/buildkit-syft-scanner") for part in command)
        )
        self.assertIn("linux/amd64,linux/arm64", command)

    def test_a_build_without_publish_pushes_nothing(self) -> None:
        command = release.build_command("1.2.3", REVISION, "Owner", "now", "", False)
        for part in ("--push", "--sbom", "--provenance"):
            self.assertNotIn(part, command)


class Publish(unittest.TestCase):
    def test_without_publish_only_a_build_runs(self) -> None:
        run = Recorder()
        release.release_image(run, "v1.2.3", "Owner", REPO, REVISION, False, NOW)
        self.assertEqual(len(run.commands), 1)
        self.assertEqual(run.commands[0][:3], ["docker", "buildx", "build"])

    def test_a_new_version_is_built_pushed_and_signed(self) -> None:
        metadata = json.dumps({"containerimage.digest": DIGEST})

        def run(command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None) -> str:
            recorder.commands.append(list(command))
            text = " ".join(command)
            if text.startswith("docker buildx imagetools inspect"):
                raise subprocess.CalledProcessError(1, list(command), output="manifest unknown")
            if text.startswith("cosign verify"):
                raise subprocess.CalledProcessError(1, list(command), output="no signatures found")
            if text.startswith("docker buildx build"):
                Path(command[command.index("--metadata-file") + 1]).write_text(metadata)
            return ""

        recorder = Recorder()
        release.release_image(run, "v1.2.3", "Owner", REPO, REVISION, True, NOW)
        self.assertEqual(len(recorder.started("docker buildx build")), 1)
        self.assertEqual(
            recorder.started("cosign sign")[0],
            ["cosign", "sign", "--yes", f"ghcr.io/owner/static-server@{DIGEST}"],
        )

    def test_a_published_version_is_never_built_again(self) -> None:
        run = Recorder(answers={"docker buildx imagetools inspect": DIGEST})
        release.release_image(run, "v1.2.3", "Owner", REPO, REVISION, True, NOW)
        self.assertEqual(run.started("docker buildx build"), [])
        self.assertEqual(len(run.started("cosign verify")), 1)
        self.assertEqual(run.started("cosign sign"), [])

    def test_an_unsigned_published_version_is_signed(self) -> None:
        run = Recorder(
            answers={"docker buildx imagetools inspect": DIGEST},
            fail={"cosign verify": "no signatures found"},
        )
        release.release_image(run, "v1.2.3", "Owner", REPO, REVISION, True, NOW)
        self.assertEqual(len(run.started("cosign sign")), 1)

    def test_a_denied_answer_for_an_existing_package_is_an_error(self) -> None:
        run = Recorder(fail={"docker buildx imagetools inspect": "denied"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.published_digest(run, "Owner", "1.2.3")

    def test_a_denied_answer_for_a_package_that_does_not_exist_is_absent(self) -> None:
        run = Recorder(
            fail={"docker buildx imagetools inspect": "denied", "gh api": "HTTP 404: Not Found"}
        )
        self.assertIsNone(release.published_digest(run, "Owner", "1.2.3"))

    def test_another_signature_error_stops_the_run(self) -> None:
        run = Recorder(fail={"cosign verify": "the transparency log is down"})
        with self.assertRaises(subprocess.CalledProcessError):
            release.sign_if_missing(run, "ghcr.io/owner/static-server", DIGEST, REPO)

    def test_the_metadata_needs_a_digest(self) -> None:
        self.assertEqual(
            release.digest_from_metadata(json.dumps({"containerimage.digest": DIGEST})), DIGEST
        )
        with self.assertRaises(ValueError):
            release.digest_from_metadata("{}")


class Verify(unittest.TestCase):
    def test_a_tag_on_main_passes(self) -> None:
        release.verify_tag(Recorder(), "v1.2.3")

    def test_a_tag_off_main_fails(self) -> None:
        run = Recorder(fail={"git merge-base": ""})
        with self.assertRaises(ValueError):
            release.verify_tag(run, "v1.2.3")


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
