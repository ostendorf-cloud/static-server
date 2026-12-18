# SPDX-License-Identifier: Apache-2.0
"""Installs the chart into a throwaway kind cluster with the images built from this tree.

It builds the base image, the docs image and the landing image, creates a cluster, loads the
images, and installs the chart once for each layout of its values (every site at its own host,
and one host with paths). It waits until the pods are ready, runs `helm test`, and requests the
pages of both sites through their Services. The cluster has no ingress controller, so a request
goes to the Service with the path that the host would send. The pages must carry the public
address of the layout. The cluster is deleted at the end, also after a failure.

Usage:
    python scripts/chart_install.py [--engine podman]
"""

from __future__ import annotations

import argparse
import contextlib
import json
import os
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from collections.abc import Iterator, Sequence
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHART = ROOT / "charts" / "static-server"
CLUSTER = "static-server-ci"
NAMESPACE = "static-server"
RELEASE = "site"
BASE = "localhost/static-server:local"
DOCS = "localhost/static-server-docs:local"
LANDING = "localhost/static-server-landing:local"


@dataclass(frozen=True)
class Expectation:
    """A request to a Service and the text that the answer must hold."""

    component: str
    path: str
    contains: str


# The first column is the component, the second the path below the Service (the path the host
# would send), the third text that proves the page carries the address of the layout.
LAYOUTS: dict[str, tuple[str, list[Expectation]]] = {
    "hosts": (
        "hosts-values.yaml",
        [
            Expectation("landing", "/en-US", "https://example.com/en-US"),
            Expectation("landing", "/robots.txt", "Sitemap: https://example.com/sitemap.xml"),
            Expectation(
                "docs",
                "/getting-started/what-is-static-server",
                "https://docs.example.com/getting-started",
            ),
            Expectation(
                "docs", "/robots.txt", "Sitemap: https://docs.example.com/sitemap_index.xml"
            ),
        ],
    ),
    "one-host": (
        "one-host-values.yaml",
        [
            Expectation("landing", "/en-US", "https://example.com/en-US"),
            Expectation(
                "landing", "/robots.txt", "Sitemap: https://example.com/docs/sitemap_index.xml"
            ),
            Expectation(
                "docs",
                "/docs/getting-started/what-is-static-server",
                "https://example.com/docs/getting-started",
            ),
            Expectation(
                "docs", "/docs/robots.txt", "Sitemap: https://example.com/docs/sitemap_index.xml"
            ),
            Expectation("docs", "/docs/", "/docs/getting-started/what-is-static-server"),
        ],
    ),
}


def build_commands(engine: str) -> list[list[str]]:
    """The builds of the three images, in order."""
    return [
        [engine, "build", "-f", "build/static-server/Containerfile", "-t", BASE, "."],
        [
            engine,
            "build",
            "-f",
            "build/docs/Containerfile",
            "--build-arg",
            f"BASE={BASE}",
            "-t",
            DOCS,
            ".",
        ],
        [
            engine,
            "build",
            "-f",
            "build/landing/Containerfile",
            "--build-arg",
            f"BASE={BASE}",
            "-t",
            LANDING,
            ".",
        ],
    ]


def install_command(values_file: str) -> list[str]:
    """The helm install of one layout, with the local images and no pull."""
    command = [
        "helm", "upgrade", "--install", RELEASE, str(CHART), "--namespace", NAMESPACE,
        "--create-namespace", "--wait", "--timeout", "180s",
        "--values", str(CHART / "ci" / values_file),
    ]  # fmt: skip
    # The cluster has no Gateway API CRDs. The HTTPRoutes are checked by the unit tests and by
    # kubeconform with the schemas of the CRDs.
    command += ["--set", "httpRouteEnabled=false"]
    for component, image in (("landing", LANDING), ("docs", DOCS)):
        repository, _, tag = image.rpartition(":")
        command += [
            "--set", f"{component}.imageRepository={repository}",
            "--set", f"{component}.imageTag={tag}",
            "--set", f"{component}.imagePullPolicy=Never",
        ]  # fmt: skip
    return command


def service_name(component: str) -> str:
    return f"{RELEASE}-static-server-{component}"


def diagnostic_commands(namespace: str) -> list[list[str]]:
    """What to print when `helm test` fails: the pods, their description with the events, the logs
    of every container and the events of the namespace."""
    base = ["kubectl", "--namespace", namespace]
    return [
        [*base, "get", "pods", "--output", "wide"],
        [*base, "describe", "pods"],
        [*base, "logs", "--selector", "app.kubernetes.io/instance=" + RELEASE,
         "--all-containers", "--prefix", "--ignore-errors", "--tail", "100"],
        [*base, "get", "events", "--sort-by", ".lastTimestamp"],
    ]  # fmt: skip


def diagnose() -> None:
    """Prints the state of the cluster. A command that fails is skipped."""
    for command in diagnostic_commands(NAMESPACE):
        print("== diagnosis:", " ".join(command), flush=True)
        print(run(command, check=False), flush=True)


def missing(expectations: Sequence[Expectation], answers: dict[Expectation, str]) -> list[str]:
    """The expectations that an answer does not meet."""
    return [
        f"{e.component} {e.path}: the answer does not hold {e.contains!r}"
        for e in expectations
        if e.contains not in answers.get(e, "")
    ]


def run(command: Sequence[str], check: bool = True, env: dict[str, str] | None = None) -> str:
    print("+", " ".join(command), flush=True)
    result = subprocess.run(  # noqa: S603
        list(command),
        cwd=ROOT,
        check=False,
        text=True,
        capture_output=True,
        env={**os.environ, **(env or {})},
    )
    if check and result.returncode != 0:
        raise RuntimeError(f"{command[0]} failed: {result.stdout}{result.stderr}")
    return result.stdout


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


@contextlib.contextmanager
def port_forward(component: str) -> Iterator[int]:
    port = free_port()
    process = subprocess.Popen(  # noqa: S603
        [
            "kubectl",
            "--namespace",
            NAMESPACE,
            "port-forward",
            f"service/{service_name(component)}",
            f"{port}:3000",
        ],
        stdout=subprocess.DEVNULL,
    )
    try:
        deadline = time.monotonic() + 30
        while time.monotonic() < deadline:
            with (
                contextlib.suppress(OSError),
                socket.create_connection(("127.0.0.1", port), timeout=1),
            ):
                break
            time.sleep(0.3)
        yield port
    finally:
        process.terminate()
        process.wait(timeout=10)


def get(port: int, path: str) -> str:
    """The body of an answer. A failing answer names the path."""
    deadline = time.monotonic() + 30
    while True:
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{port}{path}", timeout=5) as response:  # noqa: S310
                return response.read().decode("utf-8", "replace")
        except urllib.error.URLError, OSError:
            if time.monotonic() > deadline:
                raise
            time.sleep(0.5)


def check_layout(name: str) -> list[str]:
    values, expectations = LAYOUTS[name]
    run(install_command(values))
    try:
        run(["helm", "test", RELEASE, "--namespace", NAMESPACE, "--timeout", "120s", "--logs"])
    except RuntimeError:
        diagnose()
        raise
    answers: dict[Expectation, str] = {}
    for component in ("landing", "docs"):
        with port_forward(component) as port:
            for expectation in expectations:
                if expectation.component == component:
                    answers[expectation] = get(port, expectation.path)
    run(["helm", "uninstall", RELEASE, "--namespace", NAMESPACE, "--wait"])
    return [f"{name}: {finding}" for finding in missing(expectations, answers)]


WRONG_PORT = 3999


def break_service_command(component: str) -> list[str]:
    """Points the Service of a component at a port where nothing listens."""
    ports = [{"name": "http", "port": 3000, "protocol": "TCP", "targetPort": WRONG_PORT}]
    patch = json.dumps({"spec": {"ports": ports}}, separators=(",", ":"))
    return [
        "kubectl", "--namespace", NAMESPACE, "patch", "service", service_name(component),
        "--type", "merge", "--patch", patch,
    ]  # fmt: skip


def check_negative() -> list[str]:
    """The test must fail when a Service points nowhere, or it proves nothing."""
    values, _ = LAYOUTS["one-host"]
    run(install_command(values))
    run(break_service_command("landing"))
    findings: list[str] = []
    try:
        run(["helm", "test", RELEASE, "--namespace", NAMESPACE, "--timeout", "180s", "--logs"])
        findings.append(
            "negative: helm test passed although the Service of the landing page points nowhere"
        )
    except RuntimeError as error:
        print(f"negative: helm test failed as it must:\n{error}")
    run(["helm", "uninstall", RELEASE, "--namespace", NAMESPACE, "--wait"])
    return findings


def main(argv: Sequence[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--engine", default="podman")
    args = parser.parse_args(argv)
    env = {"KIND_EXPERIMENTAL_PROVIDER": args.engine} if args.engine == "podman" else {}
    for command in build_commands(args.engine):
        run(command)
    run(["kind", "delete", "cluster", "--name", CLUSTER], check=False, env=env)
    findings: list[str] = []
    try:
        run(["kind", "create", "cluster", "--name", CLUSTER, "--wait", "120s"], env=env)
        with tempfile.TemporaryDirectory() as tmp:
            for image in (DOCS, LANDING):
                archive = str(Path(tmp) / (image.split("/")[-1].replace(":", "_") + ".tar"))
                run([args.engine, "save", "-o", archive, image])
                run(["kind", "load", "image-archive", archive, "--name", CLUSTER], env=env)
        for layout in LAYOUTS:
            findings += check_layout(layout)
        findings += check_negative()
    finally:
        run(["kind", "delete", "cluster", "--name", CLUSTER], check=False, env=env)
    for finding in findings:
        print(f"chart install: {finding}", file=sys.stderr)
    print("chart install:", "failed" if findings else "ok")
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
