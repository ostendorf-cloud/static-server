# SPDX-License-Identifier: Apache-2.0
"""Builds the base image and the two example images, and runs them as hardened as a user can.

The check fails when an image has a shell, runs as root, lacks a label, does not start
with a read-only file system, all capabilities dropped and no network, does not answer
its health check, or does not stop with exit code 0 on SIGTERM. A second run publishes
the port on the loopback address and reads real answers.

Usage:
    python scripts/image_check.py [--engine podman]
"""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
import time
import urllib.error
import urllib.request
from collections.abc import Mapping, Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BASE_IMAGE = "localhost/static-server:check"
EXAMPLES = ("site", "spa")
# The images of the sites of the product. They are built from the root of the repository.
SITE_IMAGES = ("docs", "landing")
# The page that the published run of each image is asked for, and the path the site lives below.
PAGES = {
    "site": "/app/",
    "spa": "/",
    "docs": "/docs/getting-started/what-is-static-server",
    "landing": "/en-US",
}
PREFIXES = {"site": "/app", "spa": "", "docs": "/docs", "landing": ""}
EXAMPLE_ENV: Mapping[str, Mapping[str, str]] = {
    "site": {
        "STATIC_SERVER_PUBLIC_URL": "https://example.com/app",
        "STATIC_SERVER_VAR_DOCS_URL": "https://example.com/docs",
    },
    "spa": {"STATIC_SERVER_VAR_API_URL": "https://api.example.com"},
    "docs": {"STATIC_SERVER_PUBLIC_URL": "https://example.com/docs"},
    "landing": {
        "STATIC_SERVER_PUBLIC_URL": "https://example.com",
        "STATIC_SERVER_VAR_DOCS_URL": "https://docs.example.com",
    },
}
REQUIRED_LABELS = (
    "org.opencontainers.image.title",
    "org.opencontainers.image.source",
    "org.opencontainers.image.licenses",
    "org.opencontainers.image.version",
    "org.opencontainers.image.revision",
)
HEALTH_WAIT_SECONDS = 20


def build_base_command(engine: str, image: str, version: str, revision: str) -> list[str]:
    """The build of the base image."""
    return [
        engine, "build", "--file", "build/static-server/Containerfile",
        "--build-arg", f"VERSION={version}", "--build-arg", f"REVISION={revision}",
        "--tag", image, ".",
    ]  # fmt: skip


def build_example_command(engine: str, name: str, base: str, image: str) -> list[str]:
    """The build of an example on the base image."""
    return [
        engine, "build", "--file", f"build/examples/{name}/Containerfile",
        "--build-arg", f"BASE={base}", "--tag", image, f"build/examples/{name}",
    ]  # fmt: skip


def build_site_command(engine: str, name: str, base: str, image: str) -> list[str]:
    """The build of the docs or the landing image, from the root of the repository."""
    return [
        engine, "build", "--file", f"build/{name}/Containerfile",
        "--build-arg", f"BASE={base}", "--tag", image, ".",
    ]  # fmt: skip


def hardened_run_command(
    engine: str, container: str, image: str, env: Mapping[str, str], publish: bool
) -> list[str]:
    """Runs an image detached, read-only, without capabilities; without network unless published."""
    command = [
        engine, "run", "--detach", "--name", container, "--read-only", "--read-only-tmpfs=false",
        "--cap-drop=ALL", "--security-opt=no-new-privileges",
    ]  # fmt: skip
    command += ["--publish", "127.0.0.1::3000"] if publish else ["--network=none"]
    for key, value in sorted(env.items()):
        command += ["--env", f"{key}={value}"]
    return [*command, image]


def image_findings(config: Mapping[str, object]) -> list[str]:
    """Findings in the configuration of an image, as `podman image inspect` shows it."""
    findings = []
    if config.get("User") != "65532:65532":
        findings.append(f"the image runs as {config.get('User')!r}, want '65532:65532'")
    if config.get("Entrypoint") != ["/static-server"]:
        findings.append(f"the entrypoint is {config.get('Entrypoint')!r}, want ['/static-server']")
    labels = config.get("Labels") or {}
    assert isinstance(labels, dict)
    findings += [f"the label {name} is missing" for name in REQUIRED_LABELS if not labels.get(name)]
    return findings


def container_findings(inspect: Mapping[str, object], isolated: bool) -> list[str]:
    """Findings in the way a container was started. Dropped capabilities leave none in the sets."""
    host = inspect.get("HostConfig")
    assert isinstance(host, dict)
    findings = []
    if host.get("ReadonlyRootfs") is not True:
        findings.append("the root file system is writable")
    if inspect.get("EffectiveCaps") or inspect.get("BoundingCaps"):
        findings.append("the container holds capabilities")
    if "no-new-privileges" not in [
        str(option).split(":")[0] for option in host.get("SecurityOpt") or []
    ]:
        findings.append("the container may gain privileges")
    if isolated and host.get("NetworkMode") != "none":
        findings.append(f"the network mode is {host.get('NetworkMode')!r}, want 'none'")
    return findings


def header_findings(headers: Mapping[str, str]) -> list[str]:
    """Findings in the headers of an answer."""
    lowered = {key.lower(): value for key, value in headers.items()}
    findings = []
    policy = lowered.get("content-security-policy", "")
    for want in ("default-src 'self'", "object-src 'none'", "frame-ancestors 'none'"):
        if want not in policy:
            findings.append(f"the policy lacks {want}")
    # 'wasm-unsafe-eval' allows WebAssembly and never the evaluation of text.
    checked = policy.replace("wasm-unsafe-eval", "")
    if "unsafe-inline" in checked or "unsafe-eval" in checked:
        findings.append("the policy allows unsafe code")
    for name, want in (
        ("x-content-type-options", "nosniff"),
        ("referrer-policy", "same-origin"),
        ("cross-origin-opener-policy", "same-origin"),
    ):
        if lowered.get(name) != want:
            findings.append(f"{name} is {lowered.get(name)!r}, want {want!r}")
    return findings


def run(command: Sequence[str], check: bool = True) -> subprocess.CompletedProcess[str]:
    """Runs a command in the repository and returns its output."""
    print("+", " ".join(command), flush=True)
    result = subprocess.run(  # noqa: S603
        list(command), cwd=ROOT, check=False, text=True, capture_output=True
    )
    if check and result.returncode != 0:
        raise RuntimeError(f"{command[0]} failed ({result.returncode}): {result.stderr.strip()}")
    return result


def inspect_json(engine: str, kind: str, name: str) -> dict[str, object]:
    out = run([engine, kind, "inspect", name]).stdout
    data = json.loads(out)
    assert isinstance(data, list) and data
    return data[0]


def wait_healthy(engine: str, container: str) -> None:
    """Polls the health command of the binary inside the container."""
    deadline = time.monotonic() + HEALTH_WAIT_SECONDS
    while time.monotonic() < deadline:
        if (
            run(
                [engine, "exec", container, "/static-server", "healthcheck"], check=False
            ).returncode
            == 0
        ):
            return
        time.sleep(0.5)
    logs = run([engine, "logs", container], check=False)
    raise RuntimeError(
        f"{container} is not healthy after {HEALTH_WAIT_SECONDS}s\n{logs.stdout}{logs.stderr}"
    )


def fetch(url: str, method: str = "GET") -> tuple[int, dict[str, str], str]:
    request = urllib.request.Request(url, method=method)  # noqa: S310
    try:
        with urllib.request.urlopen(request, timeout=5) as response:  # noqa: S310
            return response.status, dict(response.headers), response.read().decode()
    except urllib.error.HTTPError as error:
        return error.code, dict(error.headers), error.read().decode()


def published_address(engine: str, container: str) -> str:
    return run([engine, "port", container, "3000/tcp"]).stdout.split()[0]


def stop_and_check_exit(engine: str, container: str) -> list[str]:
    run([engine, "stop", "--time", "15", container])
    code = inspect_json(engine, "container", container)["State"]
    assert isinstance(code, dict)
    return (
        []
        if code.get("ExitCode") == 0
        else [f"{container} exited with {code.get('ExitCode')} on SIGTERM"]
    )


def check_published(engine: str, name: str, container: str) -> list[str]:
    """Reads real answers from an example that publishes its port."""
    base = f"http://{published_address(engine, container)}"
    findings = []
    status, headers, body = fetch(base + PAGES[name])
    if status != 200:
        findings.append(f"{name}: the start page answers {status}")
    findings += [f"{name}: {finding}" for finding in header_findings(headers)]
    if "__ss_" in body:
        findings.append(f"{name}: the start page still has a placeholder")
    if name == "site" and "https://example.com/docs" not in body:
        findings.append("site: the documentation address is not in the start page")
    if name in SITE_IMAGES:
        public = EXAMPLE_ENV[name]["STATIC_SERVER_PUBLIC_URL"]
        if f'rel="canonical" href="{public}' not in body and "canonical" in body:
            findings.append(f"{name}: the canonical link does not carry {public}")
    if name == "landing" and EXAMPLE_ENV["landing"]["STATIC_SERVER_VAR_DOCS_URL"] not in body:
        findings.append("landing: the link to the documentation is not in the page")
    if name == "spa":
        _, _, config = fetch(base + "/config.json")
        if json.loads(config) != {"api_url": "https://api.example.com"}:
            findings.append(f"spa: config.json is {config!r}")
        if headers.get("X-Robots-Tag") != "noindex, nofollow":
            findings.append("spa: X-Robots-Tag is not set")
    prefix = base + PREFIXES[name]
    if fetch(prefix + "/.env")[0] != 404:
        findings.append(f"{name}: a dot file does not answer 404")
    if fetch(prefix + "/", "POST")[0] != 405:
        findings.append(f"{name}: POST does not answer 405")
    return findings


def check_example(engine: str, name: str, image: str) -> list[str]:
    """Runs one example without network and then with a published port."""
    findings = [
        f"{name}: {finding}"
        for finding in image_findings(inspect_json(engine, "image", image)["Config"])
    ]  # type: ignore[arg-type]
    shell = run(
        [engine, "run", "--rm", "--entrypoint", "/bin/sh", image, "-c", "true"], check=False
    )
    if shell.returncode == 0:
        findings.append(f"{name}: the image has a shell")
    for publish in (False, True):
        container = f"static-server-check-{name}-{'published' if publish else 'isolated'}"
        run([engine, "rm", "--force", container], check=False)
        try:
            run(hardened_run_command(engine, container, image, EXAMPLE_ENV[name], publish))
            wait_healthy(engine, container)
            findings += [
                f"{name}: {f}"
                for f in container_findings(
                    inspect_json(engine, "container", container), not publish
                )
            ]
            if publish:
                findings += check_published(engine, name, container)
            findings += stop_and_check_exit(engine, container)
        finally:
            run([engine, "rm", "--force", container], check=False)
    return findings


def main(argv: Sequence[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--engine", default="podman")
    args = parser.parse_args(argv)
    revision = (
        run(["git", "rev-parse", "--short=12", "HEAD"], check=False).stdout.strip() or "unknown"
    )
    run(build_base_command(args.engine, BASE_IMAGE, "check", revision))
    findings: list[str] = []
    for name in EXAMPLES:
        image = f"localhost/static-server-example-{name}:check"
        run(build_example_command(args.engine, name, BASE_IMAGE, image))
        findings += check_example(args.engine, name, image)
    for name in SITE_IMAGES:
        image = f"localhost/static-server-{name}:check"
        run(build_site_command(args.engine, name, BASE_IMAGE, image))
        findings += check_example(args.engine, name, image)
    for finding in findings:
        print(f"image check: {finding}", file=sys.stderr)
    print("image check:", "failed" if findings else "ok")
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
