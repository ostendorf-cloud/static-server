# SPDX-License-Identifier: Apache-2.0
"""Installs the chart into a throwaway k3s cluster with the images built from this tree.

It builds the base image, the docs image and the landing image, starts a cluster, imports the
images, and installs the chart once for each layout of its values (every site at its own host,
and one host with paths), both with the NetworkPolicy on. It waits until the pods are ready, runs
`helm test`, and requests the pages of both sites through their Services. The cluster has no
ingress controller, so a request goes to the Service with the path that the host would send. The
pages must carry the public address of the layout. A policy probe proves that the NetworkPolicy
blocks: a pod in another namespace reaches the http port of the site but not its metrics port.
The cluster is deleted at the end, also after a failure.

The cluster is k3s and not kind: k3s enforces a NetworkPolicy with kube-router, as production
does, and the kindnet of kind enforces none. It is one privileged container, so the engine must be
able to run a privileged container. Rootless podman may not: use `--engine docker` then.

Usage:
    python scripts/chart_install.py [--engine podman]
"""

from __future__ import annotations

import argparse
import contextlib
import json
import os
import platform
import re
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
# The tag is the Kubernetes version of `kubectl` in `mise.toml`.
K3S_IMAGE = "rancher/k3s:v1.37.4-k3s1@sha256:df13d70f3ae9f8b4fc60516ef6c78d6f7da7367e41016611ed9a7f2e9b804f9a"  # noqa: E501
NAMESPACE = "static-server"
RELEASE = "site"
BASE = "localhost/static-server:local"
DOCS = "localhost/static-server-docs:local"
LANDING = "localhost/static-server-landing:local"


def is_non_string_scalar(value: str) -> bool:
    """Recognize implicit Helm booleans, nulls and numbers in image names and tags."""
    if value in {"y", "Y", "n", "N"} or any(
        value in (word, word.capitalize(), word.upper())
        for word in ("true", "false", "yes", "no", "on", "off", "null")
    ):
        return True
    if not value[:1].isdigit():
        return False
    number = re.fullmatch(
        r"(?:[0-9]+(?:\.[0-9]*)?(?:[eE]-?[0-9]+)?|0[xX][0-9a-fA-F]+|0[bB][01]+|0[oO][0-7]+)",
        value.replace("_", ""),
    )
    return number is not None


def test_image_of(values: str) -> str:
    """Read the chart's two-space testImage block so the probe reuses the Helm test image."""
    component = r"[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*"
    patterns = {
        "repository": rf"(?:[a-z0-9]+(?:[.-][a-z0-9]+)*:[0-9]+/)?{component}(?:/{component})*",
        "tag": r"[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}",
        "digest": r"sha256:[0-9a-f]{64}",
    }
    fields: dict[str, str] = {}
    start = None
    inside = False
    for number, line in enumerate(values.splitlines(), 1):
        line = re.sub(r"(?:^|\s+)#.*", "", line).rstrip()
        if not line:
            continue
        if not line[0].isspace():
            inside = line == "testImage:"
            if inside:
                if start is not None:
                    raise ValueError(f"line {number}: duplicate testImage")
                start = number
            elif line.startswith("testImage:"):
                raise ValueError(f"line {number}: expected a testImage block")
        elif inside:
            key, _, raw = line.strip().partition(":")
            if key not in patterns or not line.startswith(f"  {key}: "):
                raise ValueError(f"line {number}: invalid testImage field {key!r}")
            if key in fields:
                raise ValueError(f"line {number}: duplicate testImage.{key}")
            value = raw.strip()
            if value.startswith(("'", '"')) and value.endswith(value[0]):
                value = value[1:-1]
            elif is_non_string_scalar(value):
                raise ValueError(f"line {number}: expected a string for testImage.{key}")
            if not re.fullmatch(patterns[key], value):
                raise ValueError(f"line {number}: invalid testImage.{key}")
            fields[key] = value

    if start is None:
        raise ValueError("missing testImage block")
    for key in patterns:
        if key not in fields:
            raise ValueError(f"line {start}: missing testImage.{key}")
    return f"{fields['repository']}:{fields['tag']}@{fields['digest']}"


def cluster_name(pid: int) -> str:
    """The name of the cluster container. The process id keeps parallel runs apart."""
    return f"static-server-chart-{pid}"


def kube(kubeconfig: str) -> list[str]:
    """The flag that points helm and kubectl at the cluster, never at the current context."""
    return ["--kubeconfig", kubeconfig]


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
            Expectation("landing", "/en-US/imprint", "Example Operator"),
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


def install_command(kubeconfig: str, values_file: str) -> list[str]:
    """The helm install of one layout, with the local images and no pull."""
    command = [
        "helm", *kube(kubeconfig), "upgrade", "--install", RELEASE, str(CHART),
        "--namespace", NAMESPACE, "--create-namespace", "--wait", "--timeout", "180s",
        "--values", str(CHART / "ci" / values_file),
    ]  # fmt: skip
    # The cluster has no Gateway API CRDs. The HTTPRoutes are checked by the unit tests and by
    # kubeconform with the schemas of the CRDs.
    command += ["--set", "httpRouteEnabled=false"]
    # The policy is on in both layouts. `networkPolicyIngressFrom` stays empty: any source may
    # reach the http port, and the test pods have a rule of their own.
    command += ["--set", "networkPolicyEnabled=true"]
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


def diagnostic_commands(kubeconfig: str, namespace: str) -> list[list[str]]:
    """What to print when `helm test` fails: the pods, their description with the events, the logs
    of every container and the events of the namespace."""
    base = ["kubectl", *kube(kubeconfig), "--namespace", namespace]
    return [
        [*base, "get", "pods", "--output", "wide"],
        [*base, "describe", "pods"],
        [*base, "logs", "--selector", "app.kubernetes.io/instance=" + RELEASE,
         "--all-containers", "--prefix", "--ignore-errors", "--tail", "100"],
        [*base, "get", "events", "--sort-by", ".lastTimestamp"],
    ]  # fmt: skip


def diagnose(kubeconfig: str) -> None:
    """Prints the state of the cluster. A command that fails is skipped."""
    for command in diagnostic_commands(kubeconfig, NAMESPACE):
        print("== diagnosis:", " ".join(command), flush=True)
        print(run(command, check=False), flush=True)


def cluster_command(engine: str, name: str, port: int) -> list[str]:
    """Starts k3s. Traefik, the load balancer and the metrics server are off: the check needs none
    of them. The network policy controller, the storage class and the DNS stay on."""
    return [
        engine, "run", "--detach", "--name", name, "--privileged",
        "--tmpfs", "/run", "--tmpfs", "/var/run",
        "--publish", f"127.0.0.1:{port}:6443",
        K3S_IMAGE, "server",
        "--disable=traefik", "--disable=servicelb", "--disable=metrics-server",
        "--tls-san=127.0.0.1", "--write-kubeconfig-mode=644",
    ]  # fmt: skip


def save_command(engine: str, image: str, archive: str, machine: str) -> list[str]:
    """Saves one image to an archive. Docker saves only the platform of the cluster: an image
    pulled by digest has no content for the other platforms, and the import would fail."""
    command = [engine, "save", "--output", archive]
    if engine == "docker":
        arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(
            machine.lower(), machine
        )
        command += ["--platform", f"linux/{arch}"]
    return [*command, image]


def kubeconfig_text(raw: str, port: int) -> str:
    """The kubeconfig of k3s with the published port in place of 6443."""
    return raw.replace("https://127.0.0.1:6443", f"https://127.0.0.1:{port}")


PROBE_SCRIPT = (
    "for target in "
    f"http=http://{service_name('landing')}.{NAMESPACE}:3000/healthz "
    f"metrics=http://{service_name('landing')}-metrics.{NAMESPACE}:9091/metrics; do "
    'curl --silent --max-time 5 --output /dev/null "${target#*=}" '
    '&& echo "${target%%=*}: open" || echo "${target%%=*}: blocked"; done'
)


def policy_probe_command(kubeconfig: str, image: str) -> list[str]:
    """Creates a pod in the namespace `default` that requests the http port and the metrics port
    of the landing page. Only the namespace `monitoring` may reach the metrics port. The answer
    is read from the log of the finished pod: an attached `kubectl run` lost the last line."""
    return [
        "kubectl", *kube(kubeconfig), "run", "policy-probe", "--namespace", "default",
        "--restart=Never", "--image", image,
        "--command", "--", "sh", "-c", PROBE_SCRIPT,
    ]  # fmt: skip


def policy_findings(output: str) -> list[str]:
    """What the probe shows: the control must be open and the metrics port blocked."""
    lines = {line.strip() for line in output.splitlines()}
    if not lines & {"http: open", "http: blocked", "metrics: open", "metrics: blocked"}:
        return [f"policy: the probe printed no result: {output.strip()!r}"]
    findings = []
    if "http: open" not in lines:
        findings.append("policy: the probe cannot reach the site")
    if "metrics: open" in lines:
        findings.append("policy: the NetworkPolicy blocks nothing, the metrics port is open")
    elif "metrics: blocked" not in lines:
        findings.append(f"policy: the probe printed no result for the metrics port: {output!r}")
    return findings


def missing(expectations: Sequence[Expectation], answers: dict[Expectation, str]) -> list[str]:
    """The expectations that an answer does not meet."""
    return [
        f"{e.component} {e.path}: the answer does not hold {e.contains!r}"
        for e in expectations
        if e.contains not in answers.get(e, "")
    ]


def run(command: Sequence[str], check: bool = True) -> str:
    print("+", " ".join(command), flush=True)
    result = subprocess.run(  # noqa: S603
        list(command),
        cwd=ROOT,
        check=False,
        text=True,
        capture_output=True,
    )
    if check and result.returncode != 0:
        raise RuntimeError(f"{command[0]} failed: {result.stdout}{result.stderr}")
    return result.stdout


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


@contextlib.contextmanager
def port_forward(kubeconfig: str, component: str) -> Iterator[int]:
    port = free_port()
    process = subprocess.Popen(  # noqa: S603
        [
            "kubectl",
            *kube(kubeconfig),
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
                body: bytes = response.read()
                return body.decode("utf-8", "replace")
        except urllib.error.URLError, OSError:
            if time.monotonic() > deadline:
                raise
            time.sleep(0.5)


def helm_test(kubeconfig: str, timeout: str) -> None:
    run(
        ["helm", *kube(kubeconfig), "test", RELEASE, "--namespace", NAMESPACE,
         "--timeout", timeout, "--logs"]
    )  # fmt: skip


def helm_uninstall(kubeconfig: str) -> None:
    run(["helm", *kube(kubeconfig), "uninstall", RELEASE, "--namespace", NAMESPACE, "--wait"])


def install(kubeconfig: str, values: str) -> None:
    """Installs one layout. A pod that the policy blocks shows up only in the diagnosis."""
    try:
        run(install_command(kubeconfig, values))
    except RuntimeError:
        diagnose(kubeconfig)
        raise


def check_policy(kubeconfig: str, image: str) -> list[str]:
    """Runs in the layout with metrics and a policy that lets only `monitoring` reach them."""
    pod = ["--namespace", "default", "pod/policy-probe"]
    try:
        run(policy_probe_command(kubeconfig, image))
        run(["kubectl", *kube(kubeconfig), "wait", "--for=jsonpath={.status.phase}=Succeeded",
             "--timeout=120s", *pod])  # fmt: skip
        output = run(["kubectl", *kube(kubeconfig), "logs", *pod])
    except RuntimeError as error:
        return [f"policy: the probe did not finish: {error}"]
    finally:
        run(["kubectl", *kube(kubeconfig), "delete", "--wait=false", *pod], check=False)
    print(output, flush=True)
    return policy_findings(output)


def check_layout(kubeconfig: str, name: str, image: str) -> list[str]:
    values, expectations = LAYOUTS[name]
    install(kubeconfig, values)
    try:
        helm_test(kubeconfig, "120s")
    except RuntimeError:
        diagnose(kubeconfig)
        raise
    findings = check_policy(kubeconfig, image) if name == "one-host" else []
    answers: dict[Expectation, str] = {}
    for component in ("landing", "docs"):
        with port_forward(kubeconfig, component) as port:
            for expectation in expectations:
                if expectation.component == component:
                    answers[expectation] = get(port, expectation.path)
    helm_uninstall(kubeconfig)
    return [f"{name}: {finding}" for finding in [*findings, *missing(expectations, answers)]]


WRONG_PORT = 3999


def break_service_command(kubeconfig: str, component: str) -> list[str]:
    """Points the Service of a component at a port where nothing listens."""
    ports = [{"name": "http", "port": 3000, "protocol": "TCP", "targetPort": WRONG_PORT}]
    patch = json.dumps({"spec": {"ports": ports}}, separators=(",", ":"))
    return [
        "kubectl", *kube(kubeconfig), "--namespace", NAMESPACE, "patch", "service",
        service_name(component), "--type", "merge", "--patch", patch,
    ]  # fmt: skip


def check_negative(kubeconfig: str) -> list[str]:
    """The test must fail when a Service points nowhere, or it proves nothing."""
    values, _ = LAYOUTS["one-host"]
    install(kubeconfig, values)
    run(break_service_command(kubeconfig, "landing"))
    findings: list[str] = []
    try:
        helm_test(kubeconfig, "180s")
        findings.append(
            "negative: helm test passed although the Service of the landing page points nowhere"
        )
    except RuntimeError as error:
        print(f"negative: helm test failed as it must:\n{error}")
    helm_uninstall(kubeconfig)
    return findings


def retry(command: Sequence[str], attempts: int, pause: float) -> str:
    """Runs a command until it succeeds. The last failure is raised."""
    for attempt in range(1, attempts + 1):
        try:
            return run(command)
        except RuntimeError:
            if attempt == attempts:
                raise
            time.sleep(pause)
    raise AssertionError("unreachable")


def start_cluster(engine: str, name: str, tmp: str) -> str:
    """Starts k3s, reads its kubeconfig, waits for the node and imports the two site images.
    Returns the path of the kubeconfig."""
    port = free_port()
    run(cluster_command(engine, name, port))
    # The file appears only after k3s has started.
    raw = retry([engine, "exec", name, "cat", "/etc/rancher/k3s/k3s.yaml"], 60, 1)
    kubeconfig = str(Path(tmp) / "kubeconfig")
    Path(kubeconfig).write_text(kubeconfig_text(raw, port), encoding="utf-8")
    retry(
        ["kubectl", *kube(kubeconfig), "wait", "--for=condition=Ready", "node", "--all",
         "--timeout=10s"],
        30,
        1,
    )  # fmt: skip
    for image in (DOCS, LANDING):
        stem = image.split("/")[-1].replace(":", "_")
        archive = str(Path(tmp) / f"{stem}.tar")
        run(save_command(engine, image, archive, platform.machine()))
        run([engine, "cp", archive, f"{name}:/tmp/{stem}.tar"])
        run([engine, "exec", name, "ctr", "--namespace", "k8s.io", "images", "import",
             f"/tmp/{stem}.tar"])  # fmt: skip
    return kubeconfig


def main(argv: Sequence[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--engine", default="podman")
    args = parser.parse_args(argv)
    path = CHART / "values.yaml"
    try:
        image = test_image_of(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as error:
        print(f"chart install: {path}: {error}", file=sys.stderr)
        return 1

    for command in build_commands(args.engine):
        run(command)
    name = cluster_name(os.getpid())
    findings: list[str] = []
    try:
        with tempfile.TemporaryDirectory() as tmp:
            kubeconfig = start_cluster(args.engine, name, tmp)
            for layout in LAYOUTS:
                findings += check_layout(kubeconfig, layout, image)
            findings += check_negative(kubeconfig)
    finally:
        run([args.engine, "rm", "--force", "--volumes", name], check=False)
    for finding in findings:
        print(f"chart install: {finding}", file=sys.stderr)
    print("chart install:", "failed" if findings else "ok")
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
