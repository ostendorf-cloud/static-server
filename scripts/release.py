# SPDX-License-Identifier: Apache-2.0
"""The publish steps of a release: the images and the chart.

The release workflow calls these steps through the tasks `release:verify`,
`release:image-platform`, `release:image-manifest`, `release:chart` and `release:publish`. The
steps `image-platform`, `image-manifest` and `publish` refuse to run outside the workflow
`release` of GitHub Actions. The step `image` builds all platforms locally and pushes nothing.
The step `chart` only packages the chart. With `--publish` it pushes and signs it, and then it
refuses to run outside the workflow too.

The tag comes from RELEASE_TAG, for example `v1.2.3`. The registry owner comes
from REPO_OWNER and is written in lower case. The revision is the full commit
hash of the checkout. The image gets one tag: the version. No tag moves.

An image is published in two steps. `image-platform` builds one platform on a runner of that
platform, pushes it by digest without a tag, with its SBOM and provenance, and writes the digest
into `dist/digests`. `image-manifest` joins the digests into one index, tags it with the
version, checks that it holds both platforms with their attestations and signs it.

The base image is built first. The docs and the landing image start from its index, by its digest.

A step completes what is missing and never overwrites: an image or a chart that is already
in the registry is only signed if it has no signature. The first push of the chart, which
creates its package, is tried three times.

Usage:
    python scripts/release.py verify
    python scripts/release.py image static-server|docs|landing
    python scripts/release.py image-platform static-server|docs|landing linux/amd64|linux/arm64
    python scripts/release.py image-manifest static-server|docs|landing
    python scripts/release.py [--publish] chart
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
import time
from collections.abc import Callable, Mapping, Sequence
from datetime import UTC, datetime
from pathlib import Path
from urllib.parse import quote

REGISTRY = "ghcr.io"
CHART_FILE = Path(__file__).resolve().parent.parent / "charts" / "static-server" / "Chart.yaml"
# The images: the Containerfile and the name in the registry. The docs and the landing image
# start from the base image.
IMAGES = {
    "static-server": ("build/static-server/Containerfile", "static-server"),
    "docs": ("build/docs/Containerfile", "static-server-docs"),
    "landing": ("build/landing/Containerfile", "static-server-landing"),
}
BASE_NAME = "static-server"
IMAGE_PLATFORMS = ("linux/amd64", "linux/arm64")
DIGEST_DIR = Path(__file__).resolve().parent.parent / "dist" / "digests"
ATTESTATION = ("vnd.docker.reference.type", "attestation-manifest")
WORKFLOW = "release"
# The scanner of the build writes one SBOM attestation per platform into the image index. The
# signature of the index covers them. The scanner is pinned like every other image.
SBOM_SCANNER = (
    "docker/buildkit-syft-scanner:1.9.0@sha256:"
    "e930c2697be77cb7271d316ecfa78768b5eac73de3b16018ed38eb0ea0b5a7cb"
)
OIDC_ISSUER = "https://token.actions.githubusercontent.com"
TAG_PATTERN = re.compile(r"v(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)")
DIGEST_PATTERN = re.compile(r"sha256:[0-9a-f]{64}\b")
# What a registry or a tool says about something that is not there. Any other error stops the run.
# buildx and helm print the reference with its tag before "not found", gh prints "HTTP 404". A bare
# "not found" or 404 is not enough: a missing program or the tag 1.2.404 would match.
NOT_FOUND = re.compile(
    rf"{re.escape(REGISTRY)}/[\w./-]+:[\w.-]+: not found"
    r"|manifest unknown|name unknown|no such manifest|\bHTTP 404\b",
    re.I,
)
# ghcr answers like this for a package that does not exist yet, and for one it refuses.
DENIED = re.compile(r"\bdenied\b|\bunauthorized\b|\b40[13]\b", re.I)
NO_SIGNATURE = re.compile(r"no signatures found|no matching signatures", re.I)

# The registry creates the package on the first push. That push sometimes fails for a short time.
PUSH_ATTEMPTS = 3
PUSH_PAUSE = 5.0  # seconds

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


def digest_file(name: str, platform: str, directory: Path = DIGEST_DIR) -> Path:
    """The file that holds the digest of one platform of an image, like `landing-arm64`."""
    if platform not in IMAGE_PLATFORMS:
        raise ValueError(f"{platform!r} is not one of {', '.join(IMAGE_PLATFORMS)}")
    return directory / f"{name}-{platform.split('/')[1]}"


def build_command(
    name: str, version: str, revision: str, owner: str, created: str, base: str = ""
) -> list[str]:
    """The local build of one image for all platforms. It pushes nothing.

    The docs and the landing image take the reference of the base image in `base`.
    """
    containerfile, image = IMAGES[name]
    reference = registry_path(owner, image)
    command = [
        "docker", "buildx", "build",
        "--platform", ",".join(IMAGE_PLATFORMS),
        "--file", containerfile,
        "--build-arg", f"VERSION={version}",
        "--build-arg", f"REVISION={revision}",
        "--label", f"org.opencontainers.image.created={created}",
    ]  # fmt: skip
    if base:
        command += ["--build-arg", f"BASE={base}"]
    return [*command, "--tag", f"{reference}:{version}", "."]


def platform_command(
    name: str,
    platform: str,
    version: str,
    revision: str,
    owner: str,
    created: str,
    metadata_file: str,
    base: str = "",
) -> list[str]:
    """The build of one platform. It pushes the image by digest, without a tag, with SBOM and
    provenance. The index that carries the tag is made by `manifest_command`."""
    containerfile, image = IMAGES[name]
    reference = registry_path(owner, image)
    output = f"type=image,name={reference},push-by-digest=true,name-canonical=true,push=true"
    command = [
        "docker", "buildx", "build",
        "--platform", platform,
        "--file", containerfile,
        "--build-arg", f"VERSION={version}",
        "--build-arg", f"REVISION={revision}",
        "--label", f"org.opencontainers.image.created={created}",
    ]  # fmt: skip
    if base:
        command += ["--build-arg", f"BASE={base}"]
    command += [
        "--sbom", f"generator={SBOM_SCANNER}",
        "--provenance", "mode=max",
        "--metadata-file", metadata_file,
        "--output", output,
        ".",
    ]  # fmt: skip
    return command


def manifest_command(reference: str, version: str, digests: Sequence[str]) -> list[str]:
    """Creates the index of the platforms and tags it. The attestations of each platform are
    copied into the index."""
    return [
        "docker", "buildx", "imagetools", "create",
        "--tag", f"{reference}:{version}",
        *[f"{reference}@{digest}" for digest in digests],
    ]  # fmt: skip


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
    env: Mapping[str, str] | None = None,
) -> str:
    """Runs a lookup. Only "not found" raises Missing. Any other error stops the run.

    The registry answers "denied" for a package that does not exist yet. That counts as absent
    only when the GitHub API confirms that the package does not exist. A denied answer for a
    package that exists is an error. A push cannot tell: the registry overwrites a tag silently,
    so trying the push first could replace a published version.
    """
    try:
        return run(command, env, None)
    except subprocess.CalledProcessError as error:
        output = error.output or ""
        if NOT_FOUND.search(output):
            raise Missing from error
        if DENIED.search(output) and package_exists_check and not package_exists_check():
            raise Missing from error
        raise


def published_digest(run: Runner, owner: str, image: str, version: str) -> str | None:
    """The digest of an image version that is already in the registry. None only when the registry
    says that the version is not there. An answer without exactly one digest stops the run."""
    reference = registry_path(owner, image)
    command = ["docker", "buildx", "imagetools", "inspect", f"{reference}:{version}"]
    try:
        output = lookup(
            run,
            [*command, "--format", "{{.Manifest.Digest}}"],
            lambda: package_exists(run, owner, image),
        )
    except Missing:
        return None
    found = DIGEST_PATTERN.findall(output)
    if len(found) != 1:
        raise ValueError(f"the lookup of {reference}:{version} did not print exactly one digest")
    return found[0]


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


def base_reference(run: Runner, owner: str, version: str, required: bool) -> str:
    """The base of a site image: the base image by the digest of its index, so every platform
    stays reachable. Without `required` a base that is not published falls back to its tag."""
    reference = registry_path(owner, BASE_NAME)
    digest = published_digest(run, owner, BASE_NAME, version)
    if digest is None:
        if required:
            raise ValueError(f"the base image {reference}:{version} is not in the registry yet")
        return f"{reference}:{version}"
    return f"{reference}@{digest}"


def release_image(
    run: Runner, name: str, tag: str, owner: str, revision: str, now: datetime
) -> None:
    """The local build of all platforms. It pushes and signs nothing."""
    version = version_from_tag(tag)
    created = now.strftime("%Y-%m-%dT%H:%M:%SZ")
    base = "" if name == BASE_NAME else base_reference(run, owner, version, False)
    run(build_command(name, version, revision, owner, created, base), None, None)


def release_image_platform(
    run: Runner,
    name: str,
    platform: str,
    tag: str,
    owner: str,
    revision: str,
    now: datetime,
    directory: Path = DIGEST_DIR,
) -> None:
    """Builds one platform and pushes it by digest. A version that is in the registry is not
    built again, and its digest file stays empty."""
    version = version_from_tag(tag)
    target = digest_file(name, platform, directory)
    target.parent.mkdir(parents=True, exist_ok=True)
    if published_digest(run, owner, IMAGES[name][1], version) is not None:
        target.write_text("")
        return
    created = now.strftime("%Y-%m-%dT%H:%M:%SZ")
    base = "" if name == BASE_NAME else base_reference(run, owner, version, True)
    with tempfile.TemporaryDirectory() as tmp:
        metadata = Path(tmp) / "metadata.json"
        command = platform_command(
            name, platform, version, revision, owner, created, str(metadata), base
        )
        run(command, None, None)
        digest = digest_from_metadata(metadata.read_text())
    target.write_text(digest)


def check_index(run: Runner, reference: str, digest: str) -> None:
    """Requires an index with an image for every platform and an attestation for each of them."""
    command = ["docker", "buildx", "imagetools", "inspect", f"{reference}@{digest}", "--raw"]
    manifests = json.loads(run(command, None, None)).get("manifests", [])
    images: dict[str, str] = {}
    attested: set[str] = set()
    for manifest in manifests:
        annotations = manifest.get("annotations") or {}
        if annotations.get(ATTESTATION[0]) == ATTESTATION[1]:
            attested.add(annotations.get("vnd.docker.reference.digest", ""))
            continue
        platform = manifest.get("platform") or {}
        images[f"{platform.get('os')}/{platform.get('architecture')}"] = manifest.get("digest", "")
    missing = []
    for platform in IMAGE_PLATFORMS:
        if platform not in images:
            missing.append(f"an image for {platform}")
        elif images[platform] not in attested:
            missing.append(f"an attestation for {platform}")
    if missing:
        raise ValueError(f"the index {reference}@{digest} lacks {', '.join(missing)}")
    platforms = ", ".join(IMAGE_PLATFORMS)
    print(f"release: the index {reference}@{digest} holds {platforms} with attestations")


def release_image_manifest(
    run: Runner,
    name: str,
    tag: str,
    owner: str,
    repository: str,
    directory: Path = DIGEST_DIR,
) -> None:
    """Creates the index of an image from the digests of its platforms, tags it, checks it and
    signs it. A version that is in the registry is never created again: it is checked and only
    signed if it has no signature."""
    version = version_from_tag(tag)
    image = IMAGES[name][1]
    reference = registry_path(owner, image)
    digest = published_digest(run, owner, image, version)
    if digest is None:
        digests = []
        for platform in IMAGE_PLATFORMS:
            target = digest_file(name, platform, directory)
            found = target.read_text().strip() if target.is_file() else ""
            if not DIGEST_PATTERN.fullmatch(found):
                raise ValueError(f"{target} holds no image digest")
            digests.append(found)
        run(manifest_command(reference, version, digests), None, None)
        digest = published_digest(run, owner, image, version)
        if digest is None:
            raise ValueError(f"the index of {reference}:{version} is not in the registry")
    check_index(run, reference, digest)
    sign_if_missing(run, reference, digest, repository)


def chart_versions(text: str) -> tuple[str, str]:
    """The `version` and the `appVersion` of a Chart.yaml."""
    version = re.search(r"^version:\s*[\"']?([^\s\"']+)", text, re.M)
    app_version = re.search(r"^appVersion:\s*[\"']?([^\s\"']+)", text, re.M)
    if not version or not app_version:
        raise ValueError("Chart.yaml has no version or no appVersion")
    return version.group(1), app_version.group(1)


def check_chart_versions(text: str, version: str) -> None:
    """The tag and both versions of the chart must agree. Nothing is overwritten to make them."""
    chart_version, app_version = chart_versions(text)
    if chart_version != version or app_version != version:
        raise ValueError(
            f"the tag is {version}, Chart.yaml has version {chart_version} "
            f"and appVersion {app_version}"
        )


def push_chart(
    run: Runner,
    command: Sequence[str],
    env: Mapping[str, str] | None,
    sleep: Callable[[float], None],
) -> str:
    """Runs the push up to PUSH_ATTEMPTS times and returns the output of the one that works.

    The push runs only after the lookup confirmed that the version is absent, and every attempt
    pushes the same package bytes. So a repeat after a push that half succeeded gives the same
    digest and replaces nothing published.
    """
    for attempt in range(1, PUSH_ATTEMPTS + 1):
        try:
            return run(command, env, None)
        except subprocess.CalledProcessError:
            if attempt == PUSH_ATTEMPTS:
                raise
            sleep(PUSH_PAUSE)
    raise AssertionError("unreachable")


def release_chart(
    run: Runner,
    tag: str,
    owner: str,
    repository: str,
    publish: bool,
    dist: Path | None = None,
    chart_file: Path = CHART_FILE,
    sleep: Callable[[float], None] = time.sleep,
) -> None:
    """Packages the chart and with publish pushes it as OCI and signs its digest."""
    version = version_from_tag(tag)
    check_chart_versions(chart_file.read_text(), version)
    dist = dist or chart_file.parent.parent.parent / "dist"
    dist.mkdir(parents=True, exist_ok=True)
    run(["helm", "package", str(chart_file.parent), "--destination", str(dist)], None, None)
    if not publish:
        return
    reference = registry_path(owner, "charts", "static-server")
    env = {"HELM_REGISTRY_CONFIG": str(Path.home() / ".docker" / "config.json")}
    with tempfile.TemporaryDirectory() as tmp:
        pull = ["helm", "pull", f"oci://{reference}", "--version", version, "--destination", tmp]
        try:
            output = lookup(
                run, pull, lambda: package_exists(run, owner, "charts/static-server"), env
            )
        except Missing:
            package = str(dist / f"static-server-{version}.tgz")
            output = push_chart(
                run,
                ["helm", "push", package, f"oci://{registry_path(owner, 'charts')}"],
                env,
                sleep,
            )
    found = DIGEST_PATTERN.findall(output)
    if not found:
        raise ValueError("the command printed no digest")
    sign_if_missing(run, reference, found[-1], repository)


def verify_tag(run: Runner, tag: str) -> None:
    """Before anything is built: the tag is a release tag on main and matches the chart."""
    version = version_from_tag(tag)
    try:
        run(["git", "merge-base", "--is-ancestor", f"refs/tags/{tag}", "origin/main"], None, None)
    except subprocess.CalledProcessError as error:
        raise ValueError(f"the tag {tag} is not an ancestor of main") from error
    shown = run(["git", "show", f"refs/tags/{tag}:charts/static-server/Chart.yaml"], None, None)
    check_chart_versions(shown, version)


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
    parser.add_argument("--publish", action="store_true", help="push and sign the chart")
    sub = parser.add_subparsers(dest="step", required=True)
    image = sub.add_parser("image")
    image.add_argument("name", choices=sorted(IMAGES))
    platform = sub.add_parser("image-platform")
    platform.add_argument("name", choices=sorted(IMAGES))
    platform.add_argument("platform", choices=IMAGE_PLATFORMS)
    manifest = sub.add_parser("image-manifest")
    manifest.add_argument("name", choices=sorted(IMAGES))
    for step in ("chart", "verify", "publish"):
        sub.add_parser(step)
    args = parser.parse_args(argv[1:])

    env = os.environ
    tag = env.get("RELEASE_TAG", "")
    run = subprocess_runner
    try:
        if args.publish or args.step in ("verify", "publish", "image-platform", "image-manifest"):
            require_workflow(env)
        owner = env.get("REPO_OWNER", "")
        if args.step == "image":
            release_image(run, args.name, tag, owner, git_revision(run), datetime.now(UTC))
        elif args.step == "image-platform":
            release_image_platform(
                run, args.name, args.platform, tag, owner, git_revision(run), datetime.now(UTC)
            )
        elif args.step == "image-manifest":
            release_image_manifest(run, args.name, tag, owner, env.get("GITHUB_REPOSITORY", ""))
        elif args.step == "chart":
            release_chart(
                run, tag, env.get("REPO_OWNER", ""), env.get("GITHUB_REPOSITORY", ""), args.publish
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
