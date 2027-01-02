# SPDX-License-Identifier: Elastic-2.0
"""Tests of the chart install check, with every command replaced."""

import io
import os
import re
import sys
import tempfile
import unittest
from collections.abc import Sequence
from contextlib import redirect_stderr
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import chart_install  # noqa: E402

FIXTURE = (ROOT / "charts" / "windkraft" / "ci" / "postgres-fixture.yaml").read_text()
TEST_IMAGE = chart_install.test_image_of(
    (ROOT / "charts" / "windkraft" / "values.yaml").read_text()
)


class OperatorDocsTest(unittest.TestCase):
    def test_helm_pod_access(self) -> None:
        for language, advice in [("", "no extra"), ("de", "keine zusätzlichen")]:
            with self.subTest(language=language):
                page = ROOT / "docs" / language / "05.operations/4.troubleshooting.md"
                row = next(
                    line
                    for line in page.read_text(encoding="utf-8").splitlines()
                    if line.startswith("| `helm test`")
                )
                for term in (
                    advice,
                    "networkPolicyIngressFrom",
                    "HTTP",
                    "API",
                    "App" if language else "app",
                    "Service",
                    "Pod",
                    "Logs" if language else "logs",
                ):
                    self.assertIn(term, row)

    def test_local_landing_port(self) -> None:
        compose = (ROOT / "compose.yaml").read_text(encoding="utf-8")
        landing = re.split(r"\n  \w+:", compose.split("\n  landing:\n")[1], maxsplit=1)[0]
        mapping = re.search(r'"(127\.0\.0\.1):\$\{(\w+):-(\d+)\}:(\d+)"', landing)
        assert mapping is not None, "missing landing port mapping"
        host, variable, port, container = mapping.groups()
        with self.subTest(source="header"):
            header = compose.split("services:")[0]
            self.assertIn(f"landing {port}", header)
            self.assertIn(f"{variable}, container port {container}", header)
            self.assertIn(host, header)
        dev = (ROOT / "Taskfile.yaml").read_text(encoding="utf-8").split("\n  dev:landing:")[1]
        self.assertIn(f'{variable} | default "{port}"', dev.split("\n\n")[0])
        for language, label in [("", "landing page"), ("de", "Landing Page")]:
            with self.subTest(language=language):
                page = ROOT / "docs" / language / "04.reference/1.server-configuration.md"
                heading = "Lokale Ports" if language else "Local ports"
                summary = (
                    page.read_text(encoding="utf-8").split(f"## {heading}\n")[1].split("\n## ")[0]
                )
                self.assertIn(f"{label} `{host}:{port}`", summary)
                self.assertIn(f"`{variable}`", summary)
                self.assertIn("Container" if language else "container", summary)
                self.assertIn(f"`{container}`", summary.split(variable)[-1])


class Recorder:
    """Records commands. A capture answers with what the step looks for."""

    def __init__(self, failing: str | None = None, phase: str = "Succeeded") -> None:
        self.commands: list[list[str]] = []
        self.written: dict[str, str] = {}
        self.pauses: list[float] = []
        self.failing = failing
        self.phase = phase

    def __call__(self, command: Sequence[str]) -> int:
        self.commands.append(list(command))
        if self.failing and self.failing in command:
            return 1
        return 0

    def capture(self, command: Sequence[str]) -> tuple[int, str]:
        self.commands.append(list(command))
        if "--raw" in command:
            # An answer that holds the text every address is checked for.
            return 0, " ".join(text for _, _, text in chart_install.ADDRESSES)
        if "cat" in command:
            return 0, "server: https://127.0.0.1:6443"
        if "policy-probe" in command:
            return 0, "no response\nblocked\n"
        return 0, self.phase

    def write(self, path: str, text: str) -> None:
        self.written[path] = text

    def go(self, engine: str = "docker") -> int:
        return chart_install.run_install(
            engine, "c1", "/tmp/x", 40000, self, self.capture, self.write, self.pauses.append
        )

    def flat(self) -> list[str]:
        return [" ".join(c) for c in self.commands]


class EngineTest(unittest.TestCase):
    def test_the_engine_is_the_first_word(self) -> None:
        self.assertEqual(chart_install.engine_of("podman compose"), "podman")
        self.assertEqual(chart_install.engine_of("docker compose"), "docker")


class SaveCommandTest(unittest.TestCase):
    def test_docker_saves_one_platform(self) -> None:
        self.assertEqual(
            chart_install.save_command("docker", "img", "a.tar", "x86_64"),
            ["docker", "save", "--output", "a.tar", "--platform", "linux/amd64", "img"],
        )
        self.assertIn("linux/arm64", chart_install.save_command("docker", "i", "a", "aarch64"))

    def test_podman_has_no_platform_flag(self) -> None:
        self.assertEqual(
            chart_install.save_command("podman", "img", "a.tar", "arm64"),
            ["podman", "save", "--output", "a.tar", "img"],
        )


class TestImageTest(unittest.TestCase):
    def test_reads_the_image_of_the_block(self) -> None:
        cases = {
            "with a digest": (
                '  repository: org/tool\n  tag: "1.2"\n  digest: "sha256:ab"\n',
                "docker.io/org/tool:1.2@sha256:ab",
            ),
            "with an empty digest": (
                '  repository: org/tool\n  tag: "1.2"\n  digest: ""\n',
                "docker.io/org/tool:1.2",
            ),
            "without an organization": (
                "  repository: tool\n  tag: a\n",
                "docker.io/tool:a",
            ),
            "with a registry": (
                "  repository: ghcr.io/org/tool\n  tag: '1.2'\n",
                "ghcr.io/org/tool:1.2",
            ),
            "with a port": ("  repository: host:5000/tool\n  tag: a\n", "host:5000/tool:a"),
            "with localhost": ("  repository: localhost/tool\n  tag: a\n", "localhost/tool:a"),
            "with comments": (
                "  # tag: no\n  repository: org/tool\n\n# note\n  # -- Tag.\n  tag: a\n",
                "docker.io/org/tool:a",
            ),
        }
        for name, (block, image) in cases.items():
            with self.subTest(name):
                values = f"testImage:\n{block}other:\n  repository: wrong/image\n  tag: wrong\n"
                self.assertEqual(chart_install.test_image_of(values), image)

    def test_a_missing_repository_or_tag_is_an_error(self) -> None:
        for values in (
            "testImage:\n  repository: org/tool\nother:\n  tag: wrong\n",
            'testImage:\n  tag: "1.2"\n',
            "other:\n  repository: org/tool\n  tag: a\n",
        ):
            with self.subTest(values), self.assertRaisesRegex(ValueError, "repository and a tag"):
                chart_install.test_image_of(values)


class ClusterTest(unittest.TestCase):
    def test_k3s_is_pinned_by_tag_and_digest(self) -> None:
        self.assertRegex(
            chart_install.K3S_IMAGE, r"^rancher/k3s:v[\d.]+-k3s\d@sha256:[0-9a-f]{64}$"
        )

    def test_the_cluster_keeps_the_network_policy_controller(self) -> None:
        command = " ".join(chart_install.cluster_command("docker", "c1", 40000))
        self.assertIn("--privileged", command)
        self.assertIn("127.0.0.1:40000:6443", command)
        self.assertNotIn("disable-network-policy", command)
        self.assertNotIn("flannel-backend=none", command)

    def test_the_database_sits_in_its_own_namespace_behind_a_policy(self) -> None:
        self.assertIn("kind: NetworkPolicy", FIXTURE)
        self.assertIn("kubernetes.io/metadata.name: windkraft", FIXTURE)
        self.assertIn("port: 5432", FIXTURE)
        self.assertNotIn("namespace:", FIXTURE)


class InstallArgumentsTest(unittest.TestCase):
    def test_points_the_chart_at_the_local_images_and_never_pulls(self) -> None:
        joined = " ".join(chart_install.install_arguments())
        self.assertIn("api.imageRepository=localhost/windkraft-api", joined)
        self.assertIn("app.imageRepository=localhost/windkraft-app", joined)
        self.assertIn("docs.enabled=true", joined)
        self.assertIn("docs.imageRepository=localhost/windkraft-docs", joined)
        self.assertIn("landing.enabled=true", joined)
        self.assertIn("landing.imageRepository=localhost/windkraft-landing", joined)
        self.assertEqual(joined.count("imagePullPolicy=Never"), 4)

    def test_points_helm_test_at_the_loaded_image(self) -> None:
        arguments = chart_install.install_arguments()
        for value in (
            "testImage.repository=localhost/windkraft-ci-curl",
            "testImage.tag=local",
            "testImage.digest=",
        ):
            self.assertIn(value, arguments)

    def test_switches_on_what_production_has(self) -> None:
        joined = " ".join(chart_install.install_arguments())
        for part in ("networkPolicyEnabled=true", "ingressEnabled=true", "persistenceEnabled=true"):
            self.assertIn(part, joined)


@patch.dict(os.environ, clear=True)
class RunInstallTest(unittest.TestCase):
    def test_postgres_follows_compose(self) -> None:
        digest = "a" * 64
        target = "localhost/windkraft-ci-postgres:local"
        with tempfile.TemporaryDirectory() as work, patch("chart_install.ROOT", Path(work)):
            for engine in ("docker", "podman"):
                for image in (
                    f"postgres:18@sha256:{digest}",
                    f"postgres:18@sha256:{'b' * 64}",
                    f"postgres:19@sha256:{digest}",
                    f"registry.example:5000/db/postgres:19@sha256:{digest}",
                ):
                    source = f"docker.io/{image}" if "/" not in image else image
                    Path(work, "compose.yaml").write_text(
                        f'services:\n  postgres:\n    image: "{image}" # pinned\n', encoding="utf-8"
                    )
                    run = Recorder()
                    self.assertEqual(run.go(engine), 0)
                    self.assertEqual(run.commands[0], [engine, "pull", source])
                    self.assertIn([engine, "tag", source, target], run.commands)
                    self.assertTrue(
                        any(
                            c.endswith("images import /tmp/windkraft-ci-postgres.tar")
                            for c in run.flat()
                        )
                    )

    def test_invalid_postgres_runs_no_commands(self) -> None:
        pin = "postgres:18@sha256:" + "a" * 64
        with tempfile.TemporaryDirectory() as work, patch("chart_install.ROOT", Path(work)):
            for content in (
                None,
                f"services:\n  other:\n    image: {pin}",
                f"services:\n  postgres:\n    # image: {pin}\n"
                f"    build:\n      image: {pin}\n  other:\n    image: {pin}",
                "services:\n  postgres:\n    image: postgres:18",
                f"services:\n  postgres:\n    image: {pin}x",
                f"services:\n  postgres:\n    image: {pin}#bad",
                f"services:\n  postgres:\n    image: {pin[:-1]}",
                f"services:\n  postgres:\n    image: r.local:5000/{pin.replace(':18', '')}",
                f"services:\n  postgres:\n    image: {pin.removeprefix('postgres')}",
            ):
                if content is not None:
                    Path(work, "compose.yaml").write_text(content, encoding="utf-8")
                run = Recorder()
                with redirect_stderr(io.StringIO()) as error:
                    self.assertEqual(run.go(), 1)
                self.assertIn("compose.yaml", error.getvalue())
                if content and content.startswith("services:\n  postgres:\n    image:"):
                    self.assertIn("compose.yaml:3:", error.getvalue())
                self.assertIn("services.postgres.image", error.getvalue())
                self.assertEqual(run.commands, [])

    def test_runs_every_step_and_removes_the_cluster(self) -> None:
        run = Recorder()
        self.assertEqual(run.go(), 0)
        self.assertEqual(sum(c.startswith("helm test") for c in run.flat()), 4)
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])

    def test_the_kubeconfig_points_at_the_published_port(self) -> None:
        run = Recorder()
        run.go()
        self.assertEqual(run.written["/tmp/x/kubeconfig"], "server: https://127.0.0.1:40000")

    def test_imports_the_images_before_the_install(self) -> None:
        run = Recorder()
        run.go()
        flat = run.flat()
        imports = [i for i, c in enumerate(flat) if " images import " in c]
        install = next(i for i, c in enumerate(flat) if c.startswith("helm install"))
        self.assertEqual(len(imports), 6)
        self.assertTrue(all(i < install for i in imports))

    def test_loads_the_image_of_helm_test_before_the_install(self) -> None:
        run = Recorder()
        run.go()
        flat = run.flat()
        pull = flat.index(f"docker pull {TEST_IMAGE}")
        tag = flat.index(f"docker tag {TEST_IMAGE} localhost/windkraft-ci-curl:local")
        imported = next(
            i for i, c in enumerate(flat) if c.endswith("images import /tmp/windkraft-ci-curl.tar")
        )
        install = next(i for i, c in enumerate(flat) if c.startswith("helm install"))
        self.assertTrue(pull < tag < imported < install)

    def test_the_policy_probe_runs_the_postgresql_image(self) -> None:
        run = Recorder()
        run.go()
        probe = next(c for c in run.commands if "policy-probe" in c)
        self.assertEqual(probe[probe.index("--image") + 1], "localhost/windkraft-ci-postgres:local")

    def test_a_pull_that_fails_once_is_tried_again(self) -> None:
        class Limited(Recorder):
            def __call__(self, command: Sequence[str]) -> int:
                first = not self.commands
                code = super().__call__(command)
                return 1 if first else code

        run = Limited()
        self.assertEqual(run.go(), 0)
        self.assertEqual(run.pauses, [2])
        self.assertIn("pull", run.commands[0])
        self.assertEqual(run.commands[0], run.commands[1])

    def test_a_pull_that_always_fails_ends_before_the_cluster_starts(self) -> None:
        run = Recorder(failing=TEST_IMAGE)
        self.assertEqual(run.go(), 1)
        self.assertEqual(run.flat().count(f"docker pull {TEST_IMAGE}"), 4)
        self.assertEqual(run.pauses, [2, 2, 2])
        self.assertFalse(any(c.startswith("docker run") for c in run.flat()))

    def test_installs_with_the_flags_that_make_the_hook_count(self) -> None:
        run = Recorder()
        run.go()
        install = next(c for c in run.flat() if c.startswith("helm install"))
        for flag in ("--wait", "--wait-for-jobs", "--rollback-on-failure"):
            self.assertIn(flag, install)

    def test_the_policy_is_proven_before_the_install(self) -> None:
        run = Recorder()
        run.go()
        flat = run.flat()
        probe = next(i for i, c in enumerate(flat) if "policy-probe" in c)
        install = next(i for i, c in enumerate(flat) if c.startswith("helm install"))
        self.assertLess(probe, install)

    def test_a_policy_that_blocks_nothing_fails_the_check(self) -> None:
        class Open(Recorder):
            def capture(self, command: Sequence[str]) -> tuple[int, str]:
                if "policy-probe" in command:
                    self.commands.append(list(command))
                    return 0, "accepting connections\n"
                return super().capture(command)

        run = Open()
        self.assertEqual(run.go(), 1)
        self.assertFalse(any(c.startswith("helm install") for c in run.flat()))
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])

    def test_waits_for_the_cluster_with_pauses(self) -> None:
        class Late(Recorder):
            def capture(self, command: Sequence[str]) -> tuple[int, str]:
                if "cat" in command and not self.pauses:
                    self.commands.append(list(command))
                    return 1, ""
                return super().capture(command)

        run = Late()
        self.assertEqual(run.go(), 0)
        self.assertEqual(run.pauses[:1], [2])

    def test_a_failed_install_prints_the_diagnosis_and_removes_the_cluster(self) -> None:
        run = Recorder(failing="install")
        self.assertEqual(run.go(), 1)
        flat = run.flat()
        self.assertFalse(any(c.startswith("helm test") for c in flat))
        for needle in (
            "describe pods",
            "get events",
            "component=migrate",
            "component=api",
            "logs pod/postgres",
            "get pods,jobs,networkpolicies --all-namespaces",
        ):
            self.assertTrue(any(needle in c for c in flat), needle)
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])


class AddressesTest(unittest.TestCase):
    def test_installs_one_host_with_paths(self) -> None:
        joined = " ".join(chart_install.install_arguments())
        for part in ("api.ingressPath=/api", "app.ingressPath=/app", "docs.ingressPath=/docs"):
            self.assertIn(part, joined)
        self.assertNotIn("api.publicUrl", joined)

    def test_loads_every_address_through_its_service(self) -> None:
        run = Recorder()
        run.go()
        loads = [c for c in run.flat() if "get --raw" in c]
        self.assertEqual(len(loads), len(chart_install.ADDRESSES))
        for component in ("landing", "app", "docs", "api"):
            self.assertTrue(any(f"services/windkraft-{component}:http/proxy" in c for c in loads))

    def test_a_page_without_the_address_fails_the_check(self) -> None:
        class Silent(Recorder):
            def capture(self, command: Sequence[str]) -> tuple[int, str]:
                if "--raw" in command:
                    self.commands.append(list(command))
                    return 0, ""
                return super().capture(command)

        run = Silent()
        self.assertEqual(run.go(), 1)
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])


class UpgradeAndTestPodTest(unittest.TestCase):
    def test_upgrades_three_times_with_the_hook_and_tests_after_each(self) -> None:
        run = Recorder()
        run.go()
        upgrades = [c for c in run.flat() if c.startswith("helm upgrade")]
        self.assertEqual(len(upgrades), 3)
        self.assertIn("api.logLevel=debug", upgrades[0])
        self.assertIn("api.persistenceEnabled=false", upgrades[1])
        self.assertIn("ci/hardening-off.yaml", upgrades[2])
        for upgrade in upgrades:
            self.assertIn("--wait-for-jobs", upgrade)

    def test_a_test_that_never_ran_fails_the_check(self) -> None:
        run = Recorder(phase="")
        self.assertEqual(run.go(), 1)
        self.assertEqual(run.commands[-1], ["docker", "rm", "--force", "--volumes", "c1"])
        self.assertFalse(any(c.startswith("helm upgrade") for c in run.flat()))

    def test_a_test_pod_that_failed_fails_the_check(self) -> None:
        self.assertEqual(Recorder(phase="Failed").go(), 1)


class MainTest(unittest.TestCase):
    def test_wrong_usage_returns_two(self) -> None:
        self.assertEqual(chart_install.main(["chart_install.py"]), 2)


if __name__ == "__main__":
    unittest.main()
