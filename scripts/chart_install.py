# SPDX-License-Identifier: Elastic-2.0
"""Installs the chart into a throwaway cluster with the images built from the branch.

Creates a kind cluster, loads the three images that `task image` built, starts a
PostgreSQL pod from a fixture, creates the two Secrets the chart reads, installs
the chart, waits until it is ready and runs `helm test`. It then upgrades three times,
with a changed log level, with an emptyDir in place of the claim and with the
container hardening switched off (`ci/hardening-off.yaml`). Each upgrade
runs the migration hook again, and `helm test` runs after each. A test
that did not run, or did not pass, fails the check. The cluster is deleted at the
end, also after a failure.

Usage:
    python scripts/chart_install.py "<compose command>"

The container engine is the first word of the Compose command.
"""

from __future__ import annotations

import os
import platform
import shlex
import subprocess
import sys
import tempfile
from collections.abc import Callable, Sequence
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHART = ROOT / "charts" / "windkraft"
NAMESPACE = "windkraft"
RELEASE = "windkraft"
# Compose builds these. The engines name them differently (Podman adds localhost/), so the
# check tags each one as localhost/<name>:local and loads that name into the cluster.
BUILT_IMAGES = (
    "windkraft-api:local",
    "windkraft-app:local",
    "windkraft-docs:local",
    "windkraft-landing:local",
)
POSTGRES_IMAGE = "windkraft-ci-postgres:local"
IMAGES = tuple(f"localhost/{name}" for name in (*BUILT_IMAGES, POSTGRES_IMAGE))
# The image of the database fixture, as in compose.yaml. The check tags it with the name
# the fixture uses, because pulling inside the cluster is slow and not reliable.
POSTGRES_PINNED = (
    "postgres:18.7-alpine3.25@sha256:"
    "5a7b763f3942d5a6fb42d1d966db8b86de69dfb6ebe7a95670231bc110622a9d"
)

Runner = Callable[[Sequence[str]], int]
Capture = Callable[[Sequence[str]], tuple[int, str]]


@dataclass(frozen=True)
class Step:
    """One command. With expect the output of the command must equal it."""

    label: str
    command: list[str]
    expect: str | None = None
    contains: str | None = None


# The install runs in the layout with one host and paths. The cluster has no ingress controller, so
# the check loads each address through the Service, with the path the host would send. The first
# column is the component, the second the path below the Service, the third text that proves the
# page carries the address of the layout.
ADDRESSES = (
    ("landing", "/", "https://example.test/en-US"),
    ("landing", "/robots.txt", "Sitemap: https://example.test/docs/sitemap_index.xml"),
    ("app", "/app/", 'baseURL:"/app/"'),
    ("app", "/app/config.json", "https://example.test/api"),
    ("docs", "/docs/guides/run-a-runner", "https://example.test/docs/guides/run-a-runner"),
    ("api", "/healthz", "ok"),
)


def engine_of(compose: str) -> str:
    """Returns the container engine, the first word of the Compose command."""
    return shlex.split(compose)[0]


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


def cluster_name(pid: int) -> str:
    return f"windkraft-chart-{pid}"


def install_arguments() -> list[str]:
    """The values that point the chart at the local images and at the test Secrets."""
    values = {
        "api.imageRepository": "localhost/windkraft-api",
        "api.imageTag": "local",
        "api.imagePullPolicy": "Never",
        "app.imageRepository": "localhost/windkraft-app",
        "app.imageTag": "local",
        "app.imagePullPolicy": "Never",
        "docs.enabled": "true",
        "docs.imageRepository": "localhost/windkraft-docs",
        "docs.imageTag": "local",
        "docs.imagePullPolicy": "Never",
        "landing.enabled": "true",
        "landing.imageRepository": "localhost/windkraft-landing",
        "landing.imageTag": "local",
        "landing.imagePullPolicy": "Never",
        # One host with paths. The chart derives every public address from host and path.
        "api.ingressHost": "example.test",
        "api.ingressPath": "/api",
        "app.ingressHost": "example.test",
        "app.ingressPath": "/app",
        "docs.ingressHost": "example.test",
        "docs.ingressPath": "/docs",
        "landing.ingressHost": "example.test",
        "api.allowedLogins": "{octocat}",
        "api.githubClientId": "ci-client",
        "api.githubClientSecretName": "windkraft-github",
        "api.databaseUrlSecretName": "windkraft-database",
    }
    arguments: list[str] = []
    for key, value in values.items():
        arguments += ["--set", f"{key}={value}"]
    return arguments


def setup_steps(engine: str, name: str, archive_dir: str) -> list[Step]:
    """The cluster, the images, PostgreSQL and the Secrets."""
    context = f"kind-{name}"
    kubectl = ["kubectl", "--context", context, "--namespace", NAMESPACE]
    plan = [
        Step("create the cluster", ["kind", "create", "cluster", "--name", name, "--wait", "120s"]),
        Step("pull the PostgreSQL image", [engine, "pull", POSTGRES_PINNED]),
    ]
    sources = (*BUILT_IMAGES, POSTGRES_PINNED)
    for source, target in zip(sources, IMAGES, strict=True):
        plan.append(Step(f"tag {target}", [engine, "tag", source, target]))
    for image in IMAGES:
        archive = str(Path(archive_dir) / (image.split("/")[-1].split(":")[0] + ".tar"))
        plan.append(Step(f"save {image}", save_command(engine, image, archive, platform.machine())))
        plan.append(
            Step(f"load {image}", ["kind", "load", "image-archive", archive, "--name", name])
        )
    database_url = "postgres://windkraft:windkraft@postgres:5432/windkraft?sslmode=disable"
    plan += [
        Step(
            "create the namespace",
            ["kubectl", "--context", context, "create", "namespace", NAMESPACE],
        ),
        Step(
            "start PostgreSQL",
            [*kubectl, "apply", "--filename", str(CHART / "ci" / "postgres-fixture.yaml")],
        ),
        Step(
            "wait for PostgreSQL",
            [*kubectl, "wait", "--for=condition=Ready", "pod/postgres", "--timeout=180s"],
        ),
        Step(
            "create the database Secret",
            [*kubectl, "create", "secret", "generic", "windkraft-database"]
            + [f"--from-literal=url={database_url}"],
        ),
        Step(
            "create the GitHub Secret",
            [*kubectl, "create", "secret", "generic", "windkraft-github"]
            + ["--from-literal=client-secret=ci-only-value"],
        ),
    ]
    return plan


def address_steps(context: str) -> list[Step]:
    """Loads the addresses of the layout through the Services and looks for the settings in them."""
    steps_: list[Step] = []
    for component, path, text in ADDRESSES:
        service = f"{RELEASE}-{component}"
        raw = f"/api/v1/namespaces/{NAMESPACE}/services/{service}:http/proxy{path}"
        steps_.append(
            Step(
                f"load {component} {path}",
                ["kubectl", "--context", context, "get", "--raw", raw],
                contains=text,
            )
        )
    return steps_


def helm_steps(context: str) -> list[Step]:
    """Install, then two upgrades, each followed by the chart tests and a look at their pod."""
    kubectl = ["kubectl", "--context", context, "--namespace", NAMESPACE]
    base = ["--kube-context", context, "--namespace", NAMESPACE]
    wait = ["--wait", "--timeout", "5m"]
    chart_test = ["helm", "test", RELEASE, *base, "--timeout", "3m", "--logs"]
    # The pod of the test hook stays after a pass, so a test that never ran is noticed.
    test_pod = [
        *kubectl,
        "get",
        "pods",
        "--selector",
        "app.kubernetes.io/component=test",
        "--output",
        "jsonpath={.items[*].status.phase}",
    ]
    upgrade = ["helm", "upgrade", RELEASE, str(CHART), *base, *wait, "--reuse-values"]
    return [
        Step(
            "install the chart",
            ["helm", "install", RELEASE, str(CHART), *base, *wait] + install_arguments(),
        ),
        Step("run the chart tests", chart_test),
        Step("see the chart test pod pass", test_pod, "Succeeded"),
        *address_steps(context),
        # The pre-upgrade hook runs the migration again.
        Step("upgrade with a changed log level", [*upgrade, "--set", "api.logLevel=debug"]),
        Step("run the chart tests after the upgrade", chart_test),
        Step("see the chart test pod pass after the upgrade", test_pod, "Succeeded"),
        Step("upgrade to an emptyDir", [*upgrade, "--set", "api.persistenceEnabled=false"]),
        Step("run the chart tests with an emptyDir", chart_test),
        Step("see the chart test pod pass with an emptyDir", test_pod, "Succeeded"),
        Step(
            "upgrade with the hardening switched off",
            [*upgrade, "--values", str(CHART / "ci" / "hardening-off.yaml")],
        ),
        Step("run the chart tests with the hardening off", chart_test),
        Step("see the chart test pod pass with the hardening off", test_pod, "Succeeded"),
    ]


def steps(engine: str, name: str, archive_dir: str) -> list[Step]:
    return [*setup_steps(engine, name, archive_dir), *helm_steps(f"kind-{name}")]


def diagnose_commands(name: str) -> list[list[str]]:
    context = f"kind-{name}"
    kubectl = ["kubectl", "--context", context, "--namespace", NAMESPACE]
    return [
        [*kubectl, "get", "pods,jobs,events"],
        [*kubectl, "logs", "--selector", "app.kubernetes.io/component=migrate", "--tail=50"],
        [*kubectl, "logs", "--selector", "app.kubernetes.io/component=api", "--tail=50"],
        [*kubectl, "describe", "pods"],
    ]


def run_install(engine: str, name: str, archive_dir: str, run: Runner, capture: Capture) -> int:
    """Runs the plan and always deletes the cluster. Returns the exit code."""
    try:
        for step in steps(engine, name, archive_dir):
            if step.contains is not None:
                code, output = capture(step.command)
                ok = code == 0 and step.contains in output
                if not ok:
                    print(f"chart_install: {step.contains!r} is not in the answer", file=sys.stderr)
            elif step.expect is None:
                ok = run(step.command) == 0
            else:
                code, output = capture(step.command)
                ok = code == 0 and output.strip() == step.expect
                if not ok:
                    print(
                        f"chart_install: expected {step.expect!r}, got {output.strip()!r}",
                        file=sys.stderr,
                    )
            if not ok:
                print(f"chart_install: failed to {step.label}", file=sys.stderr)
                for diagnose in diagnose_commands(name):
                    run(diagnose)
                return 1
        print("chart_install: the chart installed, upgraded three times and its tests passed")
        return 0
    finally:
        run(["kind", "delete", "cluster", "--name", name])


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: chart_install.py <compose command>", file=sys.stderr)
        return 2
    engine = engine_of(argv[1])
    if engine == "podman":
        os.environ.setdefault("KIND_EXPERIMENTAL_PROVIDER", "podman")

    def run(command: Sequence[str]) -> int:
        return subprocess.run(list(command), check=False).returncode  # noqa: S603

    def capture(command: Sequence[str]) -> tuple[int, str]:
        result = subprocess.run(  # noqa: S603
            list(command), check=False, capture_output=True, text=True
        )
        return result.returncode, result.stdout

    with tempfile.TemporaryDirectory() as archive_dir:
        return run_install(engine, cluster_name(os.getpid()), archive_dir, run, capture)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
