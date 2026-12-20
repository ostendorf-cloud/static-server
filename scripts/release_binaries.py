# SPDX-License-Identifier: Apache-2.0
"""The binaries of a release: one archive for each system, a checksums file and its signature.

The release workflow calls this step through the task `release:binaries`. Without `--publish`
it builds the archives and the checksums file into `dist/` and stops. The check `binaries` does
that on every pull request. With `--publish` it refuses to run outside the workflow `release`
of GitHub Actions. Then it signs the checksums file keyless with cosign and attaches every file
to the release of the tag.

The archives are `static-server_<os>_<arch>.tar.gz`, and `.zip` for Windows. Each holds the
binary, the license and the README. The archives for Linux and macOS also hold the man page
in `man/` and the completions in `completions/`. The checksums file is
`static-server_<version>_checksums.txt` in the format of `sha256sum`. Its signature is the
bundle `static-server_<version>_checksums.txt.sigstore.json`. The archives are in the
checksums file, so one signature covers them all.

The archives are the same bytes on every run of the same commit: files in a fixed order, the
time of the commit as their time and no name of a user. So the step can complete what is
missing and never overwrites: when the release already holds a checksums file, this build must
give the same one, and only the files that the release lacks are attached.

The tag comes from RELEASE_TAG, for example `v1.2.3`.

Usage:
    python scripts/release_binaries.py [--publish]
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import io
import os
import subprocess
import sys
import tarfile
import tempfile
import time
import zipfile
from pathlib import Path

from release import (
    OIDC_ISSUER,
    Runner,
    git_revision,
    require_workflow,
    signer_identity,
    subprocess_runner,
    version_from_tag,
)

ROOT = Path(__file__).resolve().parent.parent
NAME = "static-server"
# The systems that get a binary, as GOOS and GOARCH.
TARGETS = (
    ("linux", "amd64"),
    ("linux", "arm64"),
    ("darwin", "amd64"),
    ("darwin", "arm64"),
    ("windows", "amd64"),
    ("windows", "arm64"),
)
# The files of the repository that every archive holds besides the binary.
EXTRA_FILES = ("LICENSE", "README.md")
# The time of the files in an archive when the commit gives none. A zip cannot hold an earlier one.
EARLIEST = 315532800  # 1980-01-01T00:00:00Z


def binary_name(goos: str) -> str:
    """The name of the binary inside an archive."""
    return NAME + (".exe" if goos == "windows" else "")


def archive_name(goos: str, goarch: str) -> str:
    """The name of the archive of one system."""
    return f"{NAME}_{goos}_{goarch}" + (".zip" if goos == "windows" else ".tar.gz")


def checksums_name(version: str) -> str:
    """The name of the checksums file of a version."""
    return f"{NAME}_{version}_checksums.txt"


def bundle_name(version: str) -> str:
    """The name of the signature of the checksums file."""
    return checksums_name(version) + ".sigstore.json"


def build_command(version: str, revision: str, output: str) -> list[str]:
    """The build of the binary, with the flags of the image build."""
    flags = f"-s -w -X main.version={version} -X main.revision={revision}"
    return [
        "go", "build", "-trimpath", "-buildvcs=false", "-ldflags", flags,
        "-o", output, "./cmd/static-server",
    ]  # fmt: skip


def build_env(goos: str, goarch: str) -> dict[str, str]:
    """The environment of the build for one system. The binary is static."""
    return {"GOOS": goos, "GOARCH": goarch, "CGO_ENABLED": "0"}


def tar_archive(files: list[tuple[str, bytes, int]], mtime: int) -> bytes:
    """A gzip compressed tar with the files in the given order, the same bytes on every run."""
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w", format=tarfile.PAX_FORMAT) as tar:
        for name, data, mode in files:
            info = tarfile.TarInfo(name)
            info.size, info.mode, info.mtime = len(data), mode, mtime
            tar.addfile(info, io.BytesIO(data))
    packed = io.BytesIO()
    with gzip.GzipFile(filename="", fileobj=packed, mode="wb", mtime=0) as stream:
        stream.write(raw.getvalue())
    return packed.getvalue()


def zip_archive(files: list[tuple[str, bytes, int]], mtime: int) -> bytes:
    """A zip with the files in the given order, the same bytes on every run."""
    stamp = time.gmtime(max(mtime, EARLIEST))[:6]
    packed = io.BytesIO()
    with zipfile.ZipFile(packed, "w", zipfile.ZIP_DEFLATED) as archive:
        for name, data, mode in files:
            info = zipfile.ZipInfo(name, date_time=stamp)
            info.compress_type = zipfile.ZIP_DEFLATED
            info.create_system = 3
            info.external_attr = (0o100000 | mode) << 16
            archive.writestr(info, data)
    return packed.getvalue()


def checksums_text(archives: dict[str, bytes]) -> str:
    """The checksums file: one line per archive, sorted by name, in the format of sha256sum."""
    lines = [
        f"{hashlib.sha256(data).hexdigest()}  {name}" for name, data in sorted(archives.items())
    ]
    return "\n".join(lines) + "\n"


# The man page and the completions in an archive for Linux and macOS, each with the command
# that prints it.
MANUAL_FILES = (
    ("man/static-server.1", ("man",)),
    ("completions/static-server.bash", ("completion", "bash")),
    ("completions/_static-server", ("completion", "zsh")),
    ("completions/static-server.fish", ("completion", "fish")),
)


def manual_files(
    run: Runner, version: str, revision: str, tmp: Path
) -> list[tuple[str, bytes, int]]:
    """The man page and the completions, printed by a binary built for this machine."""
    host = tmp / "host" / NAME
    host.parent.mkdir()
    run(build_command(version, revision, str(host)), {"CGO_ENABLED": "0"}, None)
    return [
        (name, run([str(host), *args], None, None).encode(), 0o644) for name, args in MANUAL_FILES
    ]


def build_archives(
    run: Runner, version: str, revision: str, mtime: int, root: Path
) -> dict[str, bytes]:
    """Builds the binary for every system and packs each into its archive."""
    extra = [(name, (root / name).read_bytes(), 0o644) for name in EXTRA_FILES]
    archives: dict[str, bytes] = {}
    with tempfile.TemporaryDirectory() as tmp:
        manual = manual_files(run, version, revision, Path(tmp))
        for goos, goarch in TARGETS:
            output = Path(tmp) / f"{goos}-{goarch}" / binary_name(goos)
            output.parent.mkdir()
            run(build_command(version, revision, str(output)), build_env(goos, goarch), None)
            files = [(binary_name(goos), output.read_bytes(), 0o755), *extra]
            if goos == "windows":
                archives[archive_name(goos, goarch)] = zip_archive(files, mtime)
            else:
                archives[archive_name(goos, goarch)] = tar_archive([*files, *manual], mtime)
    return archives


def write_dist(dist: Path, version: str, archives: dict[str, bytes]) -> Path:
    """Writes the archives and the checksums file into dist and returns the checksums file."""
    dist.mkdir(parents=True, exist_ok=True)
    for name, data in archives.items():
        (dist / name).write_bytes(data)
    checksums = dist / checksums_name(version)
    checksums.write_text(checksums_text(archives))
    return checksums


def release_assets(run: Runner, tag: str) -> set[str]:
    """The names of the files that the release of the tag already holds."""
    output = run(
        ["gh", "release", "view", tag, "--json", "assets", "--jq", ".assets[].name"], None, None
    )
    return {line.strip() for line in output.splitlines() if line.strip()}


def commit_time(run: Runner) -> int:
    """The time of the commit that is checked out, in seconds."""
    text = run(["git", "log", "-1", "--format=%ct"], None, None).strip()
    if not text.isdigit():
        raise ValueError("git gave no commit time")
    return int(text)


def release_binaries(
    run: Runner,
    tag: str,
    repository: str,
    revision: str,
    mtime: int,
    publish: bool,
    dist: Path,
    root: Path = ROOT,
) -> None:
    """Builds the archives. With publish it signs the checksums and attaches what is missing."""
    version = version_from_tag(tag)
    if publish:
        signer_identity(repository)
    archives = build_archives(run, version, revision, mtime, root)
    checksums = write_dist(dist, version, archives)
    if not publish:
        return

    present = release_assets(run, tag)
    bundle = dist / bundle_name(version)
    if checksums.name in present:
        # A version is never overwritten: this build must be the one that is published.
        with tempfile.TemporaryDirectory() as tmp:
            run(
                ["gh", "release", "download", tag, "--pattern", checksums.name, "--dir", tmp],
                None,
                None,
            )
            published = (Path(tmp) / checksums.name).read_text()
        if published != checksums.read_text():
            raise ValueError(
                f"the release {tag} holds a checksums file for other archives than this build. "
                "Nothing was attached."
            )
    if bundle.name not in present:
        run(["cosign", "sign-blob", "--yes", "--bundle", str(bundle), str(checksums)], None, None)
        verify = [
            "cosign", "verify-blob", "--bundle", str(bundle),
            "--certificate-identity", signer_identity(repository),
            "--certificate-oidc-issuer", OIDC_ISSUER,
            str(checksums),
        ]  # fmt: skip
        run(verify, None, None)
    # The checksums file and its signature go last, so a release that has them has every archive.
    wanted = [*sorted(archives), checksums.name, bundle.name]
    for name in wanted:
        if name not in present:
            run(["gh", "release", "upload", tag, str(dist / name)], None, None)


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description=(__doc__ or "").splitlines()[0])
    parser.add_argument("--publish", action="store_true", help="sign and attach to the release")
    parser.add_argument(
        "--twice", action="store_true", help="build a second time and fail when an archive differs"
    )
    args = parser.parse_args(argv[1:])

    env = os.environ
    run = subprocess_runner
    tag = env.get("RELEASE_TAG", "")
    try:
        if args.publish:
            require_workflow(env)
        revision, mtime = git_revision(run), commit_time(run)
        release_binaries(
            run, tag, env.get("GITHUB_REPOSITORY", ""), revision, mtime, args.publish, ROOT / "dist"
        )
        if args.twice:
            first = (ROOT / "dist" / checksums_name(version_from_tag(tag))).read_text()
            again = build_archives(run, version_from_tag(tag), revision, mtime, ROOT)
            if checksums_text(again) != first:
                raise ValueError("a second build gave other archives:\n" + checksums_text(again))
    except (ValueError, subprocess.CalledProcessError) as error:
        print(f"release: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
