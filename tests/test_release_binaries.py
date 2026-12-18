# SPDX-License-Identifier: Apache-2.0
"""Tests of the binaries of a release, with every command replaced."""

import hashlib
import io
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zipfile
from collections.abc import Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import release_binaries as binaries  # noqa: E402

REVISION = "b" * 40
REPO = "Owner/static-server"
TAG = "v1.2.3"
MTIME = 1797595200
ARCHIVES = [
    "static-server_darwin_amd64.tar.gz",
    "static-server_darwin_arm64.tar.gz",
    "static-server_linux_amd64.tar.gz",
    "static-server_linux_arm64.tar.gz",
    "static-server_windows_amd64.zip",
    "static-server_windows_arm64.zip",
]
CHECKSUMS = "static-server_1.2.3_checksums.txt"
BUNDLE = CHECKSUMS + ".sigstore.json"


class Tools:
    """Stands in for go, gh and cosign. The build writes a binary that names its system."""

    def __init__(self, assets: Sequence[str] = (), published: str | None = None) -> None:
        self.commands: list[list[str]] = []
        self.envs: list[Mapping[str, str] | None] = []
        self.assets = list(assets)
        self.published = published

    def __call__(
        self, command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None
    ) -> str:
        self.commands.append(list(command))
        self.envs.append(env)
        text = " ".join(command)
        if text.startswith("go build"):
            output = Path(command[command.index("-o") + 1])
            target = env or {}
            system = f"{target.get('GOOS', 'host')} {target.get('GOARCH', 'host')}"
            output.write_bytes(f"binary {system}".encode())
        elif command[0].endswith("/host/static-server"):
            # The binary for this machine prints the man page and the completions.
            return "printed by " + " ".join(command[1:]) + "\n"
        elif text.startswith("gh release view"):
            return "\n".join(self.assets) + "\n"
        elif text.startswith("gh release download"):
            target = (
                Path(command[command.index("--dir") + 1]) / command[command.index("--pattern") + 1]
            )
            target.write_text(self.published or "")
        elif text.startswith("cosign sign-blob"):
            Path(command[command.index("--bundle") + 1]).write_text("{}")
        return ""

    def started(self, prefix: str) -> list[list[str]]:
        return [c for c in self.commands if " ".join(c).startswith(prefix)]

    def uploaded(self) -> list[str]:
        return [Path(c[-1]).name for c in self.started("gh release upload")]


class Case(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.root = self.tmp / "root"
        self.root.mkdir()
        (self.root / "LICENSE").write_text("license\n")
        (self.root / "README.md").write_text("readme\n")
        self.dist = self.tmp / "dist"

    def release(self, tools: Tools, publish: bool, tag: str = TAG, repository: str = REPO) -> None:
        binaries.release_binaries(
            tools, tag, repository, REVISION, MTIME, publish, self.dist, self.root
        )


class Names(unittest.TestCase):
    def test_the_archives_have_the_names_the_formula_looks_for(self) -> None:
        names = sorted(binaries.archive_name(goos, goarch) for goos, goarch in binaries.TARGETS)
        self.assertEqual(names, ARCHIVES)
        self.assertEqual(binaries.checksums_name("1.2.3"), CHECKSUMS)
        self.assertEqual(binaries.bundle_name("1.2.3"), BUNDLE)

    def test_the_binary_is_static_and_carries_version_and_revision(self) -> None:
        command = binaries.build_command("1.2.3", REVISION, "out/static-server")
        self.assertEqual(command[:2], ["go", "build"])
        self.assertIn("-trimpath", command)
        self.assertIn(f"-s -w -X main.version=1.2.3 -X main.revision={REVISION}", command)
        self.assertEqual(command[-3:], ["-o", "out/static-server", "./cmd/static-server"])
        env = binaries.build_env("windows", "arm64")
        self.assertEqual(env, {"GOOS": "windows", "GOARCH": "arm64", "CGO_ENABLED": "0"})


class Archives(unittest.TestCase):
    FILES = [("static-server", b"binary", 0o755), ("LICENSE", b"license\n", 0o644)]

    def test_a_tar_holds_the_files_and_is_the_same_on_every_run(self) -> None:
        first = binaries.tar_archive(self.FILES, MTIME)
        self.assertEqual(first, binaries.tar_archive(self.FILES, MTIME))
        with tarfile.open(fileobj=io.BytesIO(first), mode="r:gz") as tar:
            members = tar.getmembers()
            self.assertEqual([m.name for m in members], ["static-server", "LICENSE"])
            self.assertEqual([m.mode for m in members], [0o755, 0o644])
            self.assertEqual(
                {(m.mtime, m.uid, m.gid, m.uname, m.gname) for m in members},
                {(MTIME, 0, 0, "", "")},
            )
            extracted = tar.extractfile("static-server")
            self.assertIsNotNone(extracted)
            self.assertEqual(extracted.read() if extracted else b"", b"binary")

    def test_a_zip_holds_the_files_and_is_the_same_on_every_run(self) -> None:
        files = [("static-server.exe", b"binary", 0o755), ("LICENSE", b"license\n", 0o644)]
        first = binaries.zip_archive(files, MTIME)
        self.assertEqual(first, binaries.zip_archive(files, MTIME))
        with zipfile.ZipFile(io.BytesIO(first)) as archive:
            self.assertEqual(archive.namelist(), ["static-server.exe", "LICENSE"])
            self.assertEqual(archive.read("static-server.exe"), b"binary")
            self.assertEqual(archive.getinfo("LICENSE").date_time, (2026, 12, 18, 12, 0, 0))

    def test_a_zip_takes_no_time_before_1980(self) -> None:
        with zipfile.ZipFile(io.BytesIO(binaries.zip_archive(self.FILES, 0))) as archive:
            self.assertEqual(archive.getinfo("LICENSE").date_time, (1980, 1, 1, 0, 0, 0))

    def test_the_checksums_file_is_sorted_and_in_the_format_of_sha256sum(self) -> None:
        text = binaries.checksums_text({"b.zip": b"two", "a.tar.gz": b"one"})
        one, two = hashlib.sha256(b"one").hexdigest(), hashlib.sha256(b"two").hexdigest()
        self.assertEqual(text, f"{one}  a.tar.gz\n{two}  b.zip\n")


class Build(Case):
    def test_without_publish_it_builds_and_touches_nothing_else(self) -> None:
        tools = Tools()
        self.release(tools, publish=False, repository="")
        self.assertEqual(
            sorted(p.name for p in self.dist.iterdir()), sorted([*ARCHIVES, CHECKSUMS])
        )
        # One build for each system, and one for this machine that prints the man page.
        self.assertEqual(len(tools.started("go build")), 7)
        self.assertEqual(tools.started("gh"), [])
        self.assertEqual(tools.started("cosign"), [])
        self.assertEqual(
            sorted(
                env["GOOS"] + "/" + env["GOARCH"] for env in tools.envs if env and "GOOS" in env
            ),
            [
                "darwin/amd64",
                "darwin/arm64",
                "linux/amd64",
                "linux/arm64",
                "windows/amd64",
                "windows/arm64",
            ],
        )

    def test_each_archive_holds_its_binary_the_license_and_the_readme(self) -> None:
        self.release(Tools(), publish=False)
        with tarfile.open(self.dist / "static-server_linux_arm64.tar.gz") as tar:
            self.assertEqual(
                tar.getnames(),
                [
                    "static-server",
                    "LICENSE",
                    "README.md",
                    "man/static-server.1",
                    "completions/static-server.bash",
                    "completions/_static-server",
                    "completions/static-server.fish",
                ],
            )
            binary = tar.extractfile("static-server")
            self.assertEqual(binary.read() if binary else b"", b"binary linux arm64")
            page = tar.extractfile("man/static-server.1")
            self.assertEqual(page.read() if page else b"", b"printed by man\n")
            fish = tar.extractfile("completions/static-server.fish")
            self.assertEqual(fish.read() if fish else b"", b"printed by completion fish\n")
        with zipfile.ZipFile(self.dist / "static-server_windows_amd64.zip") as archive:
            self.assertEqual(archive.namelist(), ["static-server.exe", "LICENSE", "README.md"])
            self.assertEqual(archive.read("static-server.exe"), b"binary windows amd64")

    def test_the_checksums_file_names_every_archive_with_its_hash(self) -> None:
        self.release(Tools(), publish=False)
        lines = (self.dist / CHECKSUMS).read_text().splitlines()
        self.assertEqual([line.split("  ")[1] for line in lines], ARCHIVES)
        for line in lines:
            digest, name = line.split("  ")
            self.assertEqual(digest, hashlib.sha256((self.dist / name).read_bytes()).hexdigest())

    def test_a_tag_that_is_no_release_tag_builds_nothing(self) -> None:
        for tag in ("", "1.2.3", "v1.2.3/../x", "v1.2.3 --clobber"):
            tools = Tools()
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                self.release(tools, publish=True, tag=tag)
            self.assertEqual(tools.commands, [])

    def test_a_repository_that_is_none_publishes_nothing(self) -> None:
        tools = Tools()
        with self.assertRaises(ValueError):
            self.release(tools, publish=True, repository="owner/name --flag")
        self.assertEqual(tools.commands, [])


class Publish(Case):
    def checksums(self) -> str:
        """The checksums file of this build."""
        self.release(Tools(), publish=False)
        return (self.dist / CHECKSUMS).read_text()

    def test_a_new_release_gets_every_file_and_the_checksums_last(self) -> None:
        tools = Tools()
        self.release(tools, publish=True)
        self.assertEqual(tools.uploaded(), [*ARCHIVES, CHECKSUMS, BUNDLE])
        sign = tools.started("cosign sign-blob")
        self.assertEqual(len(sign), 1)
        self.assertEqual(sign[0][-1], str(self.dist / CHECKSUMS))
        verify = tools.started("cosign verify-blob")[0]
        self.assertIn(
            "https://github.com/Owner/static-server/.github/workflows/release.yaml@refs/heads/main",
            verify,
        )
        self.assertIn("https://token.actions.githubusercontent.com", verify)
        for command in tools.started("gh release upload"):
            self.assertNotIn("--clobber", command)
            self.assertEqual(command[:4], ["gh", "release", "upload", TAG])

    def test_a_complete_release_is_left_alone(self) -> None:
        tools = Tools(assets=[*ARCHIVES, CHECKSUMS, BUNDLE], published=self.checksums())
        self.release(tools, publish=True)
        self.assertEqual(tools.uploaded(), [])
        self.assertEqual(tools.started("cosign"), [])

    def test_a_repeat_attaches_only_what_is_missing(self) -> None:
        tools = Tools(assets=[*ARCHIVES[:4], CHECKSUMS], published=self.checksums())
        self.release(tools, publish=True)
        self.assertEqual(tools.uploaded(), [*ARCHIVES[4:], BUNDLE])
        self.assertEqual(len(tools.started("cosign sign-blob")), 1)

    def test_a_release_with_other_archives_is_never_overwritten(self) -> None:
        tools = Tools(assets=[*ARCHIVES, CHECKSUMS], published="0" * 64 + "  " + ARCHIVES[0] + "\n")
        with self.assertRaises(ValueError):
            self.release(tools, publish=True)
        self.assertEqual(tools.uploaded(), [])
        self.assertEqual(tools.started("cosign"), [])

    def test_a_failed_signature_attaches_nothing(self) -> None:
        class Failing(Tools):
            def __call__(
                self, command: Sequence[str], env: Mapping[str, str] | None, stdin: str | None
            ) -> str:
                if command[:2] == ["cosign", "sign-blob"]:
                    raise subprocess.CalledProcessError(1, list(command), output="no token")
                return super().__call__(command, env, stdin)

        tools = Failing()
        with self.assertRaises(subprocess.CalledProcessError):
            self.release(tools, publish=True)
        self.assertEqual(tools.uploaded(), [])


if __name__ == "__main__":
    unittest.main()
