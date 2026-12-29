# SPDX-License-Identifier: Elastic-2.0
"""Installs the chart of the runner into a throwaway k3s cluster with the image of this tree.

The cluster is the one of `chart_install.py`: k3s in one container, which enforces NetworkPolicy.
The namespace of the runner enforces the Pod Security level `restricted`. The check creates the two
Secrets with made up values and installs the chart with Codex and Antigravity on, so the pod
downloads the real agent programs from their vendors.

Inside the pod it then sees that every program starts and a commit is signed, that the cluster API
and a pod of another namespace do not answer while https://github.com does, that there is no token
of a service account, that neither the root file system nor the agent programs can be written, and
that no login is on the volume. A control pod without a policy reaches both blocked addresses, so a
block is the work of the policy. Then it deletes the pod: the new one still has a file of the home
and downloads nothing. Last it upgrades the release with Claude Code off: the program is gone from
the volume and `windkraft-runner check` finds Codex and no Claude Code.

The connection to a server needs https and is not part of this check.

Usage:
    python scripts/runner_chart_install.py "<compose command>"

The container engine is the first word of the Compose command.
"""

from __future__ import annotations

import os
import platform
import sys
import tempfile
import time
from collections.abc import Callable
from pathlib import Path

from chart_install import (
    PULL_RETRIES,
    ROOT,
    Capture,
    Runner,
    Step,
    Writer,
    cluster_command,
    engine_of,
    free_port,
    postgres_image,
    run_steps,
    save_command,
    shell_capture,
    shell_runner,
    write_text,
)

CHART = ROOT / "charts" / "windkraft-runner"
NAMESPACE = "windkraft-runner"
OTHER_NAMESPACE = "windkraft-other"
RELEASE = "windkraft-runner"
DEPLOYMENT = f"deployment/{RELEASE}"
# What Compose builds and the name the cluster loads it under.
RUNNER_IMAGE = "localhost/windkraft-runner:local"
# The pod the runner must not reach listens with PostgreSQL, the image the server check uses too.
OTHER_IMAGE = "localhost/windkraft-ci-postgres:local"
GH_TOKEN = "ci-only-gh-token"
# The addresses a runner must not reach, by name and port.
BLOCKED = (("kubernetes.default.svc", 443), (f"other.{OTHER_NAMESPACE}.svc", 5432))


def cluster_name(pid: int) -> str:
    return f"windkraft-runner-chart-{pid}"


def probe(host: str, port: int) -> str:
    """A shell line that says whether an address opens. A name that does not resolve is neither."""
    return (
        f"if ! getent hosts {host} >/dev/null; then echo '{host} does not resolve'; "
        f"elif timeout 8 bash -c 'exec 3<>/dev/tcp/{host}/{port}' 2>/dev/null; "
        f"then echo '{host} open'; else echo '{host} blocked'; fi"
    )


def install_arguments() -> list[str]:
    values = {
        "imageRepository": "localhost/windkraft-runner",
        "imageTag": "local",
        "imagePullPolicy": "Never",
        "serverUrl": "https://windkraft.example.invalid",
        "tokenSecretName": "runner-token",
        "loginSecretName": "runner-login",
        "codexEnabled": "true",
        "antigravityEnabled": "true",
        "persistenceSize": "5Gi",
    }
    arguments: list[str] = []
    for key, value in values.items():
        arguments += ["--set", f"{key}={value}"]
    return arguments


def upgrade_steps(work: str) -> list[Step]:
    """The upgrade with Claude Code off, and what the pod then holds and offers."""
    kubeconfig = str(Path(work) / "kubeconfig")
    mine = ["kubectl", "--kubeconfig", kubeconfig, "--namespace", NAMESPACE]
    inside = [*mine, "exec", DEPLOYMENT, "--container", "runner", "--", "bash", "-c"]
    upgrade = [
        "helm",
        "upgrade",
        RELEASE,
        str(CHART),
        "--kubeconfig",
        kubeconfig,
        "--namespace",
        NAMESPACE,
        "--wait",
        "--timeout",
        "10m",
        *install_arguments(),
        "--set",
        "claudeEnabled=false",
    ]
    return [
        Step("upgrade with Claude Code off", upgrade),
        Step("wait for the upgraded pod", [*mine, "rollout", "status", DEPLOYMENT, "--timeout=5m"]),
        # The old pod can answer for a moment.
        Step(
            "see that Claude Code is gone",
            [*inside, "test ! -e /opt/windkraft-runner/agents/bin/claude && echo gone"],
            expect="gone",
            retries=30,
            show=True,
        ),
        # The command fails on the made up GitHub token, so its output counts, not its exit code.
        Step(
            "see which agent types the runner has",
            [*inside, "windkraft-runner check 2>&1 || true"],
            contains="found agent type codex",
            lacks="claude",
            show=True,
        ),
    ]


def setup_steps(engine: str, name: str, work: str, port: int) -> list[Step]:
    """The cluster, the images, the two namespaces and the Secrets."""
    kubeconfig = str(Path(work) / "kubeconfig")
    kubectl = ["kubectl", "--kubeconfig", kubeconfig]
    mine = [*kubectl, "--namespace", NAMESPACE]
    other = [*kubectl, "--namespace", OTHER_NAMESPACE]
    key = str(Path(work) / "signing-key")
    postgres = postgres_image()
    plan = [
        Step("pull the PostgreSQL image", [engine, "pull", postgres], retries=PULL_RETRIES),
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
    images = (("windkraft-runner:local", RUNNER_IMAGE), (postgres, OTHER_IMAGE))
    for source, target in images:
        stem = target.split("/")[-1].split(":")[0]
        archive = str(Path(work) / (stem + ".tar"))
        plan += [
            Step(f"tag {target}", [engine, "tag", source, target]),
            Step(f"save {target}", save_command(engine, target, archive, platform.machine())),
            Step(f"copy {target}", [engine, "cp", archive, f"{name}:/tmp/{stem}.tar"]),
            Step(
                f"import {target}",
                [engine, "exec", name, "ctr", "--namespace", "k8s.io", "images", "import",
                 f"/tmp/{stem}.tar"],
            ),
        ]  # fmt: skip
    plan += [
        Step("create the other namespace", [*kubectl, "create", "namespace", OTHER_NAMESPACE]),
        # Kubernetes refuses a pod while the service account of a new namespace is missing.
        Step(
            "wait for its service account",
            [*other, "get", "serviceaccount", "default"],
            retries=30,
        ),
        Step(
            "start a pod in the other namespace",
            [
                *other,
                "run",
                "other",
                "--image",
                OTHER_IMAGE,
                "--image-pull-policy=Never",
                "--env=POSTGRES_PASSWORD=ci-only-value",
                "--port=5432",
                "--expose",
            ],
        ),  # fmt: skip
        Step(
            "wait for the other pod",
            [*other, "wait", "--for=condition=Ready", "pod/other", "--timeout=180s"],
        ),
        # Without this the block below would prove nothing.
        *(
            Step(
                f"reach {host} from a pod without a policy",
                [
                    *kubectl,
                    "run",
                    f"control-{number}",
                    "--namespace",
                    "default",
                    "--rm",
                    "--stdin",
                    "--restart=Never",
                    "--image",
                    RUNNER_IMAGE,
                    "--image-pull-policy=Never",
                    "--command",
                    "--",
                    "bash",
                    "-c",
                    probe(host, port_),
                ],
                contains=f"{host} open",
                retries=5,
                show=True,
            )
            for number, (host, port_) in enumerate(BLOCKED)
        ),  # fmt: skip
        Step("create the namespace", [*kubectl, "create", "namespace", NAMESPACE]),
        Step(
            "enforce the level restricted",
            [
                *kubectl,
                "label",
                "namespace",
                NAMESPACE,
                "pod-security.kubernetes.io/enforce=restricted",
            ],
        ),  # fmt: skip
        Step("make a signing key", ["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key]),
        Step(
            "create the token Secret",
            [
                *mine,
                "create",
                "secret",
                "generic",
                "runner-token",
                "--from-literal=token=ci-only-token",
            ],
        ),  # fmt: skip
        Step(
            "create the login Secret",
            [
                *mine,
                "create",
                "secret",
                "generic",
                "runner-login",
                "--from-literal=git-name=CI",
                "--from-literal=git-email=ci@example.test",
                f"--from-literal=gh-token={GH_TOKEN}",
                f"--from-file=signing-key={key}",
            ],
        ),  # fmt: skip
    ]
    return plan


def pod_steps(work: str) -> list[Step]:
    """The install and what must hold inside the pod, before and after it is deleted."""
    kubeconfig = str(Path(work) / "kubeconfig")
    mine = ["kubectl", "--kubeconfig", kubeconfig, "--namespace", NAMESPACE]
    inside = [*mine, "exec", DEPLOYMENT, "--container", "runner", "--"]

    def shell(
        label: str,
        script: str,
        expect: str | None = None,
        contains: str | None = None,
        retries: int = 0,
    ) -> Step:
        command = [*inside, "bash", "-c", script]
        return Step(label, command, expect, contains, retries, show=True)

    plan = [
        Step(
            "install the chart",
            [
                "helm",
                "install",
                RELEASE,
                str(CHART),
                "--kubeconfig",
                kubeconfig,
                "--namespace",
                NAMESPACE,
                "--wait",
                "--timeout",
                "10m",
                *install_arguments(),
            ],
        ),  # fmt: skip
        *(
            Step(f"start {program}", [*inside, program, "--version"])
            for program in (
                "claude",
                "codex",
                "agy",
                "gh",
                "mise",
                "uv",
                "git",
                "rg",
                "jq",
                "bzip2",
                "xz",
                "zstd",
            )
        ),
        shell(
            "sign a commit",
            'set -e; cd "$(mktemp -d)"; git init -q; git commit -q --allow-empty -m ci; '
            "git verify-commit HEAD; echo signed",
            contains="signed",
        ),
        *(
            shell(f"see {host} blocked", probe(host, port), expect=f"{host} blocked")
            for host, port in BLOCKED
        ),
        shell("see github.com open", probe("github.com", 443), expect="github.com open"),
        Step(
            "load https://github.com",
            [
                *inside,
                "curl",
                "--silent",
                "--show-error",
                "--fail",
                "--output",
                "/dev/null",
                "--max-time",
                "30",
                "--write-out",
                "%{http_code}",
                "https://github.com",
            ],
            expect="200",
            retries=3,
            show=True,
        ),  # fmt: skip
        shell(
            "see no service account token",
            "test ! -e /var/run/secrets/kubernetes.io/serviceaccount && echo none",
            expect="none",
        ),
        shell(
            "see the file system and the programs read-only",
            "for f in /probe /usr/local/bin/probe /opt/windkraft-runner/agents/probe "
            "/opt/windkraft-runner/agents/bin/probe; do "
            'if touch "$f" 2>/dev/null; then echo "$f is writable"; exit 1; fi; done; '
            "echo read-only",
            expect="read-only",
        ),
        shell(
            "see no login on the volume",
            f"if grep -rqs -e {GH_TOKEN} -e 'PRIVATE KEY-----' \"$HOME\"; "
            "then echo found; else echo none; fi",
            expect="none",
        ),
        shell("write a file into the home", 'echo kept > "$HOME/marker"'),
        Step(
            "delete the pod",
            [*mine, "delete", "pod", "--selector", "app.kubernetes.io/component=runner", "--wait"],
        ),
        Step("wait for the new pod", [*mine, "rollout", "status", DEPLOYMENT, "--timeout=5m"]),
        # The status of the rollout can lag behind the deletion for a moment.
        shell("find the file in the home", 'cat "$HOME/marker"', expect="kept", retries=30),
        Step(
            "see that the new pod downloaded nothing",
            [*mine, "logs", DEPLOYMENT, "--container", "prepare"],
            contains="already installed",
            lacks="downloading",
            show=True,
        ),
    ]
    return plan


def steps(engine: str, name: str, work: str, port: int) -> list[Step]:
    return [*setup_steps(engine, name, work, port), *pod_steps(work), *upgrade_steps(work)]


def diagnose_commands(engine: str, name: str, work: str) -> list[list[str]]:
    kubeconfig = str(Path(work) / "kubeconfig")
    kubectl = ["kubectl", "--kubeconfig", kubeconfig]
    mine = [*kubectl, "--namespace", NAMESPACE]
    return [
        [*kubectl, "get", "pods,networkpolicies,pvc", "--all-namespaces", "--output", "wide"],
        [*mine, "get", "events", "--sort-by", ".lastTimestamp"],
        [*mine, "describe", "pods"],
        [*mine, "logs", DEPLOYMENT, "--container", "prepare", "--tail=50"],
        [*mine, "logs", DEPLOYMENT, "--container", "runner", "--tail=50"],
        [engine, "logs", "--tail", "40", name],
    ]


def run_install(
    engine: str,
    name: str,
    work: str,
    port: int,
    run: Runner,
    capture: Capture,
    write: Writer,
    pause: Callable[[float], None] = time.sleep,
) -> int:
    """Runs the plan and always deletes the cluster. Returns the exit code."""
    try:
        plan = steps(engine, name, work, port)
    except (OSError, ValueError) as exc:
        print(f"runner_chart_install: {exc}", file=sys.stderr)
        return 1
    try:
        diagnosis = diagnose_commands(engine, name, work)
        if not run_steps("runner_chart_install", plan, diagnosis, run, capture, write, pause):
            return 1
        print("runner_chart_install: the runner works in its pod")
        return 0
    finally:
        run([engine, "rm", "--force", "--volumes", name])


def main(argv: list[str]) -> int:
    if len(argv) != 2:
        print("usage: runner_chart_install.py <compose command>", file=sys.stderr)
        return 2
    with tempfile.TemporaryDirectory() as work:
        return run_install(
            engine_of(argv[1]),
            cluster_name(os.getpid()),
            work,
            free_port(),
            shell_runner,
            shell_capture,
            write_text,
        )


if __name__ == "__main__":
    sys.exit(main(sys.argv))
