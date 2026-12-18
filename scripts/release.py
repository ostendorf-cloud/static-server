"""The publish steps of a release: the image.

The release workflow calls these steps through the tasks `release:verify`,
`release:image` and `release:publish`. Without `--publish` a step builds what it can without pushing
or signing anything. With `--publish` it refuses to run outside the workflow
`release` of GitHub Actions.

The tag comes from RELEASE_TAG, for example `v1.2.3`. The registry owner comes
from REPO_OWNER and is written in lower case. The revision is the full commit
hash of the checkout. The image gets one tag: the version. No tag moves.

A step completes what is missing and never overwrites: an image that is already
in the registry is only signed if it has no signature.

Usage:
    python scripts/release.py verify
    python scripts/release.py [--publish] image
    python scripts/release.py publish
"""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
import tempfile
from collections.abc import Callable, Mapping, Sequence
from datetime import UTC, datetime
from pathlib import Path
from urllib.parse import quote

REGISTRY = "ghcr.io"
IMAGE_NAME = "static-server"
IMAGE_PLATFORMS = ("linux/amd64", "linux/arm64")
WORKFLOW = "release"
# The scanner of the build writes one SBOM attestation per platform into the image index. The
# signature of the index covers them. The scanner is pinned like every other image.
SBOM_SCANNER = (
    "docker/buildkit-syft-scanner:1.9.0@sha256:"
    "e930c2697be77cb7271d316ecfa78768b5eac73de3b16018ed38eb0ea0b5a7cb"
)
OIDC_ISSUER = "https://token.actions.githubusercontent.com"
TAG_PATTERN = re.compile(r"v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)")
DIGEST_PATTERN = re.compile(r"sha256:[0-9a-f]{64}")
# What a registry or a tool says about something that is not there. Any other error stops the run.
NOT_FOUND = re.compile(r"not found|manifest unknown|name unknown|no such manifest|\b404\b", re.I)
# ghcr answers like this for a package that does not exist yet, and for one it refuses.
DENIED = re.compile(r"\bdenied\b|\bunauthorized\b|\b40[13]\b", re.I)
NO_SIGNATURE = re.compile(r"no signatures found|no matching signatures", re.I)

Runner = Callable[[Sequence[str], Mapping[str, str] | None, str | None], str]


class Missing(Exception):
    """A lookup found nothing."""


def version_from_tag(tag: str) -> str:
    """Returns the version of a release tag, without the v. Refuses anything else."""
    match = TAG_PATTERN.fullmatch(tag)
    if not match:
        raise ValueError(f"{tag!r} is not a release tag like v1.2.3")
    return match.group(1)


def registry_path(owner: str, *parts: str) -> str:
    """The lower case registry path below an owner."""
    if not owner:
        raise ValueError("the registry owner is empty")
    return "/".join([REGISTRY, owner.lower(), *parts]).lower()


def require_workflow(env: Mapping[str, str]) -> None:
    """Publishing happens in the release workflow of GitHub Actions and nowhere else."""
    if env.get("GITHUB_ACTIONS") != "true" or env.get("GITHUB_WORKFLOW") != WORKFLOW:
        raise ValueError(f"this step runs only in the workflow {WORKFLOW!r} of GitHub Actions")


def signer_identity(repository: str) -> str:
    """The identity in the certificate of a signature made by the release workflow."""
    if not re.fullmatch(r"[\w.-]+/[\w.-]+", repository):
        raise ValueError(f"{repository!r} is not a repository like owner/name")
    return f"https://github.com/{repository}/.github/workflows/{WORKFLOW}.yaml@refs/heads/main"


def build_command(
    version: str, revision: str, owner: str, created: str, metadata_file: str, publish: bool
) -> list[str]:
    """The multi-platform build. With publish it pushes and adds the SBOM and the provenance."""
    reference = registry_path(owner, IMAGE_NAME)
    command = [
        "docker", "buildx", "build",
        "--platform", ",".join(IMAGE_PLATFORMS),
        "--file", "build/static-server/Containerfile",
        "--build-arg", f"VERSION={version}",
        "--build-arg", f"REVISION={revision}",
        "--label", f"org.opencontainers.image.created={created}",
    ]  # fmt: skip
    if publish:
        command += ["--metadata-file", metadata_file, "--sbom", f"generator={SBOM_SCANNER}"]
        command += ["--provenance", "mode=max", "--push"]
    command += ["--tag", f"{reference}:{version}"]
    return [*command, "."]


def digest_from_metadata(text: str) -> str:
    """Reads the digest of the pushed image from the metadata file of buildx."""
    digest = json.loads(text).get("containerimage.digest", "")
    if not DIGEST_PATTERN.fullmatch(digest):
        raise ValueError("the build metadata has no image digest")
    return digest


def package_exists(run: Runner, owner: str, package: str) -> bool:
    """Whether the registry has this package at all, asked of the GitHub API."""
    path = f"orgs/{owner.lower()}/packages/container/{quote(package, safe='')}"
    try:
        run(["gh", "api", path, "--silent"], None, None)
    except subprocess.CalledProcessError as error:
        if NOT_FOUND.search(error.output or ""):
            return False
        raise
    return True


def lookup(
    run: Runner,
    command: Sequence[str],
    package_exists_check: Callable[[], bool] | None = None,
) -> str:
    """Runs a lookup. Only "not found" raises Missing. Any other error stops the run.

    The registry answers "denied" for a package that does not exist yet. That counts as absent
    only when the GitHub API confirms that the package does not exist. A denied answer for a
    package that exists is an error. A push cannot tell: the registry overwrites a tag silently,
    so trying the push first could replace a published version.
    """
    try:
        return run(command, None, None)
    except subprocess.CalledProcessError as error:
        output = error.output or ""
        if NOT_FOUND.search(output):
            raise Missing from error
        if DENIED.search(output) and package_exists_check and not package_exists_check():
            raise Missing from error
        raise


def published_digest(run: Runner, owner: str, version: str) -> str | None:
    """The digest of an image version that is already in the registry, or None."""
    reference = registry_path(owner, IMAGE_NAME)
    command = ["docker", "buildx", "imagetools", "inspect", f"{reference}:{version}"]
    try:
        output = lookup(
            run,
            [*command, "--format", "{{.Manifest.Digest}}"],
            lambda: package_exists(run, owner, IMAGE_NAME),
        )
    except Missing:
        return None
    found = DIGEST_PATTERN.findall(output)
    return found[0] if found else None


def is_signed(run: Runner, target: str, repository: str) -> bool:
    """Whether the release workflow already signed this digest."""
    command = [
        "cosign", "verify",
        "--certificate-identity", signer_identity(repository),
        "--certificate-oidc-issuer", OIDC_ISSUER,
        target,
    ]  # fmt: skip
    try:
        run(command, None, None)
    except subprocess.CalledProcessError as error:
        if NO_SIGNATURE.search(error.output or ""):
            return False
        raise
    return True


def sign_if_missing(run: Runner, reference: str, digest: str, repository: str) -> None:
    """Signs an image by digest, unless the workflow already did."""
    target = f"{reference}@{digest}"
    if not is_signed(run, target, repository):
        run(["cosign", "sign", "--yes", target], None, None)


def release_image(
    run: Runner, tag: str, owner: str, repository: str, revision: str, publish: bool, now: datetime
) -> None:
    version = version_from_tag(tag)
    reference = registry_path(owner, IMAGE_NAME)
    created = now.strftime("%Y-%m-%dT%H:%M:%SZ")
    if not publish:
        run(build_command(version, revision, owner, created, "", False), None, None)
        return
    digest = published_digest(run, owner, version)
    if digest is None:
        with tempfile.TemporaryDirectory() as tmp:
            metadata = Path(tmp) / "metadata.json"
            run(build_command(version, revision, owner, created, str(metadata), True), None, None)
            digest = digest_from_metadata(metadata.read_text())
    sign_if_missing(run, reference, digest, repository)


def verify_tag(run: Runner, tag: str) -> None:
    """Before anything is built: the tag is a release tag and is on main."""
    version_from_tag(tag)
    try:
        run(["git", "merge-base", "--is-ancestor", f"refs/tags/{tag}", "origin/main"], None, None)
    except subprocess.CalledProcessError as error:
        raise ValueError(f"the tag {tag} is not an ancestor of main") from error


def publish_release(run: Runner, tag: str) -> None:
    """Makes the draft release public once the image is there. Does nothing to a public one."""
    version_from_tag(tag)
    run(["gh", "release", "edit", tag, "--draft=false"], None, None)


def subprocess_runner(
    command: Sequence[str], env: Mapping[str, str] | None = None, stdin: str | None = None
) -> str:
    """Runs a command, lets its output through and returns it. A failure keeps the output."""
    merged = {**os.environ, **(env or {})}
    result = subprocess.run(  # noqa: S603
        list(command),
        check=False,
        env=merged,
        input=stdin,
        text=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
    )
    print(result.stdout, end="")
    if result.returncode != 0:
        raise subprocess.CalledProcessError(result.returncode, list(command), output=result.stdout)
    return result.stdout


def git_revision(run: Runner) -> str:
    """The full hash of the commit that is checked out."""
    revision = run(["git", "rev-parse", "HEAD"], None, None).strip()
    if not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("git gave no commit hash")
    return revision


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description=(__doc__ or "").splitlines()[0])
    parser.add_argument("--publish", action="store_true", help="push and sign")
    sub = parser.add_subparsers(dest="step", required=True)
    for step in ("image", "verify", "publish"):
        sub.add_parser(step)
    args = parser.parse_args(argv[1:])

    env = os.environ
    tag = env.get("RELEASE_TAG", "")
    run = subprocess_runner
    try:
        if args.publish or args.step in ("verify", "publish"):
            require_workflow(env)
        if args.step == "image":
            release_image(
                run,
                tag,
                env.get("REPO_OWNER", ""),
                env.get("GITHUB_REPOSITORY", ""),
                git_revision(run),
                args.publish,
                datetime.now(UTC),
            )
        elif args.step == "publish":
            publish_release(run, tag)
        else:
            verify_tag(run, tag)
    except (ValueError, subprocess.CalledProcessError) as error:
        print(f"release: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
