# SPDX-License-Identifier: Elastic-2.0
"""Installs the chart into a throwaway k3s cluster with the images built from the branch.

The cluster is k3s in one container. It is k3s and not kind on purpose: k3s enforces NetworkPolicy
with kube-router, the controller of production, and a new pod waits about two seconds before
kube-router lets it through a policy. The default network of kind (kindnet) enforces no policy at
all, so a start-up that fails in that gap passes on kind and fails in production.

The check loads the images that `task image` built and the image of `helm test` that the chart
values name, so the cluster pulls neither. A pull on the host is tried again a few times.

It starts a PostgreSQL pod from a fixture in the
namespace `windkraft-database` behind a NetworkPolicy that allows only the namespace `windkraft`,
proves that the policy blocks a pod of another namespace, creates the two Secrets the chart reads,
and installs the chart with the NetworkPolicy, the persistence and the Ingress on. The install
runs with `--wait`, `--wait-for-jobs` and `--rollback-on-failure` (the new name of `--atomic` in
Helm 4), so the migration Job must pass. The chart has no push keys, so no VAPID keys are needed.
The check then runs `helm test`, loads the address of every component and upgrades three times, with
a changed log level, with an emptyDir in place of the claim and with the container hardening
switched off (`ci/hardening-off.yaml`). Each upgrade runs the migration hook again, and `helm test`
runs after each. A test that did not run, or did not pass, fails the check. The cluster is deleted
at the end, also after a failure. A failure prints the pods, the events and the logs of the
migration Job, the API and the database.

Usage:
    python scripts/chart_install.py "<compose command>"

The container engine is the first word of the Compose command.
"""

from __future__ import annotations

import os
import platform
import re
import shlex
import socket
import subprocess
import sys
import tempfile
import time
from collections.abc import Callable, Sequence
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHART = ROOT / "charts" / "windkraft"
NAMESPACE = "windkraft"
DATABASE_NAMESPACE = "windkraft-database"
RELEASE = "windkraft"
# The cluster image, by tag and digest. The tag is the Kubernetes version of `kubectl` in mise.toml.
K3S_IMAGE = (
    "rancher/k3s:v1.37.4-k3s1@sha256:"
    "df13d70f3ae9f8b4fc60516ef6c78d6f7da7367e41016611ed9a7f2e9b804f9a"
)
# Compose builds these. The engines name them differently (Podman adds localhost/), so the
# check tags each one as localhost/<name>:local and loads that name into the cluster.
BUILT_IMAGES = (
    "windkraft-api:local",
    "windkraft-app:local",
    "windkraft-docs:local",
    "windkraft-landing:local",
)
POSTGRES_IMAGE = "windkraft-ci-postgres:local"
CURL_IMAGE = "windkraft-ci-curl:local"
IMAGES = tuple(f"localhost/{name}" for name in (*BUILT_IMAGES, POSTGRES_IMAGE, CURL_IMAGE))
# A pull from a registry can fail for a moment, so it is tried again this often.
PULL_RETRIES = 3

Runner = Callable[[Sequence[str]], int]
Capture = Callable[[Sequence[str]], tuple[int, str]]
Writer = Callable[[str, str], None]


@dataclass(frozen=True)
class Step:
    """One command. With expect the output of the command must equal it, with contains it must
    hold it, and with lacks it must not hold that. With retries a failing command runs again after
    a pause. With write_to the output goes to that file, after the text of replace (old, new) is
    swapped. With show the output of a captured command is printed."""

    label: str
    command: list[str]
    expect: str | None = None
    contains: str | None = None
    retries: int = 0
    write_to: str | None = None
    replace: tuple[str, str] | None = None
    lacks: str | None = None
    show: bool = False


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


def qualified_repository(repository: str) -> str:
    # Podman can refuse a short name without a terminal, so the registry is always named.
    first, slash, _ = repository.partition("/")
    if not (slash and ("." in first or ":" in first or first == "localhost")):
        repository = f"docker.io/{repository}"
    return repository


def postgres_image() -> str:
    """Read the direct service image in the two-space block layout of compose.yaml."""
    error = "services.postgres.image needs a repository, tag and SHA-256 digest"
    try:
        compose = (ROOT / "compose.yaml").read_text(encoding="utf-8")
    except (OSError, UnicodeError) as exc:
        raise ValueError(f"compose.yaml: {error} ({exc})") from exc

    services = postgres = False
    for number, line in enumerate(compose.splitlines(), start=1):
        content = re.split(r"(?:^|\s)#", line, maxsplit=1)[0].rstrip()
        if not content:
            continue
        if not content.startswith(" "):
            services = content == "services:"
            postgres = False
        elif services and not content.startswith("    "):
            postgres = content == "  postgres:"
        elif postgres and content.startswith("    image:"):
            image = content.split(":", 1)[1].strip()
            if image.startswith(('"', "'")) and image.endswith(image[0]):
                image = image[1:-1]
            match = re.fullmatch(
                r"((?:[\w.-]+(?::[0-9]+)?/)?(?:[\w.-]+/)*[\w.-]+)"
                r"(:[\w][\w.-]{0,127}@sha256:[0-9a-fA-F]{64})",
                image,
                re.ASCII,
            )
            if not match:
                raise ValueError(f"compose.yaml:{number}: {error}")
            return qualified_repository(match[1]) + match[2]
    raise ValueError(f"compose.yaml: {error}")


def test_image_of(values: str) -> str:
    """Returns the image of `helm test` that the block `testImage` of the chart values names."""
    block = re.search(r"^testImage:[ \t]*\n((?:(?:[ \t#].*)?\n)*)", values, re.MULTILINE)
    fields = dict(
        re.findall(
            r"""^[ \t]+(repository|tag|digest):[ \t]*["']?([^"'\s#]*)""",
            block.group(1) if block else "",
            re.MULTILINE,
        )
    )
    repository, tag = fields.get("repository"), fields.get("tag")
    if not repository or not tag:
        raise ValueError("values.yaml: testImage needs a repository and a tag")
    repository = qualified_repository(repository)
    digest = fields.get("digest")
    return f"{repository}:{tag}@{digest}" if digest else f"{repository}:{tag}"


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


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return int(sock.getsockname()[1])


def install_arguments() -> list[str]:
    """The values that point the chart at the local images and at the test Secrets, and switch on
    what production has: the NetworkPolicy, the persistence and the Ingress."""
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
        "testImage.repository": "localhost/windkraft-ci-curl",
        "testImage.tag": "local",
        "testImage.digest": "",
        "networkPolicyEnabled": "true",
        "ingressEnabled": "true",
        "api.persistenceEnabled": "true",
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


def setup_steps(engine: str, name: str, archive_dir: str, port: int) -> list[Step]:
    """The cluster, the images, PostgreSQL behind its policy and the Secrets."""
    kubeconfig = str(Path(archive_dir) / "kubeconfig")
    kubectl = ["kubectl", "--kubeconfig", kubeconfig]
    database = [*kubectl, "--namespace", DATABASE_NAMESPACE]
    namespaced = [*kubectl, "--namespace", NAMESPACE]
    postgres = postgres_image()
    test_image = test_image_of((CHART / "values.yaml").read_text(encoding="utf-8"))
    plan = [
        Step("pull the PostgreSQL image", [engine, "pull", postgres], retries=PULL_RETRIES),
        Step("pull the image of helm test", [engine, "pull", test_image], retries=PULL_RETRIES),
        Step("start the cluster", cluster_command(engine, name, port)),
        Step(
            "read the kubeconfig",
            [engine, "exec", name, "cat", "/etc/rancher/k3s/k3s.yaml"],
            retries=60,
            write_to=kubeconfig,
            replace=("https://127.0.0.1:6443", f"https://127.0.0.1:{port}"),
        ),
        Step(
            "wait for the node",
            [*kubectl, "wait", "--for=condition=Ready", "node", "--all", "--timeout=10s"],
            retries=30,
        ),
    ]
    sources = (*BUILT_IMAGES, postgres, test_image)
    for source, target in zip(sources, IMAGES, strict=True):
        plan.append(Step(f"tag {target}", [engine, "tag", source, target]))
    for image in IMAGES:
        stem = image.split("/")[-1].split(":")[0]
        archive = str(Path(archive_dir) / (stem + ".tar"))
        plan += [
            Step(f"save {image}", save_command(engine, image, archive, platform.machine())),
            Step(f"copy {image}", [engine, "cp", archive, f"{name}:/tmp/{stem}.tar"]),
            Step(
                f"import {image}",
                [engine, "exec", name, "ctr", "--namespace", "k8s.io", "images", "import",
                 f"/tmp/{stem}.tar"],
            ),
        ]  # fmt: skip
    database_url = f"postgres://windkraft:windkraft@postgres.{DATABASE_NAMESPACE}:5432/windkraft?sslmode=disable"
    plan += [
        Step(
            "create the database namespace", [*kubectl, "create", "namespace", DATABASE_NAMESPACE]
        ),
        Step("create the namespace", [*kubectl, "create", "namespace", NAMESPACE]),
        Step(
            "start PostgreSQL behind its NetworkPolicy",
            [*database, "apply", "--filename", str(CHART / "ci" / "postgres-fixture.yaml")],
        ),
        Step(
            "wait for PostgreSQL",
            [*database, "wait", "--for=condition=Ready", "pod/postgres", "--timeout=180s"],
        ),
        # The policy must hold, or the install proves nothing about it. A pod of another
        # namespace may not reach the database, in a cluster that enforces policies.
        Step(
            "see the policy block a pod of another namespace",
            [
                *kubectl,
                "run",
                "policy-probe",
                "--namespace",
                "default",
                "--rm",
                "--stdin",
                "--restart=Never",
                "--image",
                f"localhost/{POSTGRES_IMAGE}",
                "--image-pull-policy=Never",
                "--command",
                "--",
                "sh",
                "-c",
                f"pg_isready -h postgres.{DATABASE_NAMESPACE} -p 5432 -t 5 || echo blocked",
            ],
            contains="blocked",
        ),  # fmt: skip
        Step(
            "create the database Secret",
            [*namespaced, "create", "secret", "generic", "windkraft-database"]
            + [f"--from-literal=url={database_url}"],
        ),
        Step(
            "create the GitHub Secret",
            [*namespaced, "create", "secret", "generic", "windkraft-github"]
            + ["--from-literal=client-secret=ci-only-value"],
        ),
    ]
    return plan


def address_steps(kubeconfig: str) -> list[Step]:
    """Loads the addresses of the layout through the Services and looks for the settings in them."""
    steps_: list[Step] = []
    for component, path, text in ADDRESSES:
        service = f"{RELEASE}-{component}"
        raw = f"/api/v1/namespaces/{NAMESPACE}/services/{service}:http/proxy{path}"
        steps_.append(
            Step(
                f"load {component} {path}",
                ["kubectl", "--kubeconfig", kubeconfig, "get", "--raw", raw],
                contains=text,
            )
        )
    return steps_


def helm_steps(kubeconfig: str) -> list[Step]:
    """Install, then three upgrades, each followed by the chart tests and a look at their pod."""
    kubectl = ["kubectl", "--kubeconfig", kubeconfig, "--namespace", NAMESPACE]
    base = ["--kubeconfig", kubeconfig, "--namespace", NAMESPACE]
    wait = ["--wait", "--wait-for-jobs", "--rollback-on-failure", "--timeout", "5m"]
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
        # The pre-install hook runs the migration, against a database behind a policy.
        Step(
            "install the chart",
            ["helm", "install", RELEASE, str(CHART), *base, *wait] + install_arguments(),
        ),
        Step("run the chart tests", chart_test),
        Step("see the chart test pod pass", test_pod, "Succeeded"),
        *address_steps(kubeconfig),
        # The pre-upgrade hook runs the migration again, with a new pod behind the same policy.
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


def steps(engine: str, name: str, archive_dir: str, port: int) -> list[Step]:
    kubeconfig = str(Path(archive_dir) / "kubeconfig")
    return [*setup_steps(engine, name, archive_dir, port), *helm_steps(kubeconfig)]


def diagnose_commands(engine: str, name: str, archive_dir: str) -> list[list[str]]:
    """What a person needs after a failure: the pods and Jobs, the events, the description of the
    pods, and the logs of the migration Job, the API and the database."""
    kubectl = ["kubectl", "--kubeconfig", str(Path(archive_dir) / "kubeconfig")]
    mine = [*kubectl, "--namespace", NAMESPACE]
    database = [*kubectl, "--namespace", DATABASE_NAMESPACE]
    return [
        [*kubectl, "get", "pods,jobs,networkpolicies", "--all-namespaces", "--output", "wide"],
        [*mine, "get", "events", "--sort-by", ".lastTimestamp"],
        [*database, "get", "events", "--sort-by", ".lastTimestamp"],
        [*mine, "logs", "--selector", "app.kubernetes.io/component=migrate", "--prefix",
         "--all-containers", "--ignore-errors", "--tail=50"],
        [*mine, "logs", "--selector", "app.kubernetes.io/component=api", "--prefix",
         "--all-containers", "--ignore-errors", "--tail=50"],
        [*database, "logs", "pod/postgres", "--tail=30"],
        [*mine, "describe", "pods"],
        ["helm", "history", RELEASE, "--kubeconfig", str(Path(archive_dir) / "kubeconfig"),
         "--namespace", NAMESPACE],
        [engine, "logs", "--tail", "40", name],
    ]  # fmt: skip


def run_steps(
    check: str,
    plan: Sequence[Step],
    diagnosis: Sequence[list[str]],
    run: Runner,
    capture: Capture,
    write: Writer,
    pause: Callable[[float], None] = time.sleep,
) -> bool:
    """Runs a plan until a step fails, and then the commands of the diagnosis."""
    for step in plan:
        attempts = step.retries + 1
        ok = False
        for attempt in range(attempts):
            if attempt:
                pause(2)
            last = attempt == attempts - 1
            if step.write_to is not None:
                code, output = capture(step.command)
                ok = code == 0 and output != ""
                if ok:
                    text = output
                    if step.replace is not None:
                        text = text.replace(*step.replace)
                    write(step.write_to, text)
            elif step.contains is None and step.expect is None and step.lacks is None:
                ok = run(step.command) == 0
            else:
                code, output = capture(step.command)
                if step.show:
                    print(f"{step.label}: {output.strip()}", flush=True)
                ok = code == 0
                if step.contains is not None and step.contains not in output:
                    ok = False
                    if last:
                        print(f"{check}: {step.contains!r} is not in the answer", file=sys.stderr)
                if step.lacks is not None and step.lacks in output:
                    ok = False
                    if last:
                        print(f"{check}: {step.lacks!r} is in the answer", file=sys.stderr)
                if step.expect is not None and output.strip() != step.expect:
                    ok = False
                    if last:
                        print(
                            f"{check}: expected {step.expect!r}, got {output.strip()!r}",
                            file=sys.stderr,
                        )
            if ok:
                break
        if not ok:
            print(f"{check}: failed to {step.label}", file=sys.stderr)
            for diagnose in diagnosis:
                print("== diagnosis:", " ".join(diagnose), flush=True)
                run(diagnose)
            return False
    return True


def run_install(
    engine: str,
    name: str,
    archive_dir: str,
    port: int,
    run: Runner,
    capture: Capture,
    write: Writer,
    pause: Callable[[float], None] = time.sleep,
) -> int:
    """Runs the plan and always deletes the cluster. Returns the exit code."""
    try:
        plan = steps(engine, name, archive_dir, port)
    except (OSError, ValueError) as exc:
        print(f"chart_install: {exc}", file=sys.stderr)
        return 1
    try:
        diagnosis = diagnose_commands(engine, name, archive_dir)
        if not run_steps("chart_install", plan, diagnosis, run, capture, write, pause):
            return 1
        print("chart_install: the chart installed, upgraded three times and its tests passed")
        return 0
    finally:
        run([engine, "rm", "--force", "--volumes", name])


def shell_runner(command: Sequence[str]) -> int:
    print("+", " ".join(command), flush=True)
    return subprocess.run(list(command), check=False).returncode  # noqa: S603


def shell_capture(command: Sequence[str]) -> tuple[int, str]:
    result = subprocess.run(list(command), check=False, capture_output=True, text=True)  # noqa: S603
    return result.returncode, result.stdout


def write_text(path: str, text: str) -> None:
    Path(path).write_text(text, encoding="utf-8")


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: chart_install.py <compose command>", file=sys.stderr)
        return 2
    engine = engine_of(argv[1])

    with tempfile.TemporaryDirectory() as archive_dir:
        return run_install(
            engine,
            cluster_name(os.getpid()),
            archive_dir,
            free_port(),
            shell_runner,
            shell_capture,
            write_text,
        )


if __name__ == "__main__":
    sys.exit(main(sys.argv))
