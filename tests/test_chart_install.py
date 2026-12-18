# SPDX-License-Identifier: Elastic-2.0
"""Tests of the chart install check, with every command replaced."""

import sys
import unittest
from collections.abc import Sequence
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import chart_install  # noqa: E402


class Recorder:
    """Records commands. A capture answers with the phase of the test pod."""

    def __init__(self, failing: str | None = None, phase: str = "Succeeded") -> None:
        self.commands: list[list[str]] = []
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
        return 0, self.phase

    def verbs(self) -> list[str]:
        return [" ".join(c[:3]) for c in self.commands]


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


class RunInstallTest(unittest.TestCase):
    def test_runs_every_step_and_deletes_the_cluster(self) -> None:
        run = Recorder()
        self.assertEqual(chart_install.run_install("docker", "c1", "/tmp/x", run, run.capture), 0)
        verbs = run.verbs()
        self.assertEqual(verbs[0], "kind create cluster")
        self.assertIn("helm install windkraft", " ".join(run.verbs()))
        self.assertEqual(sum(v.startswith("helm test") for v in verbs), 4)
        self.assertEqual(run.commands[-1], ["kind", "delete", "cluster", "--name", "c1"])

    def test_loads_the_images_before_the_install(self) -> None:
        run = Recorder()
        chart_install.run_install("docker", "c1", "/tmp/x", run, run.capture)
        flat = [" ".join(c) for c in run.commands]
        loads = [i for i, c in enumerate(flat) if "kind load image-archive" in c]
        install = next(i for i, c in enumerate(flat) if c.startswith("helm install"))
        self.assertEqual(len(loads), 5)
        self.assertTrue(all(i < install for i in loads))

    def test_a_failed_step_prints_diagnostics_and_still_deletes_the_cluster(self) -> None:
        run = Recorder(failing="install")
        self.assertEqual(chart_install.run_install("docker", "c1", "/tmp/x", run, run.capture), 1)
        flat = [" ".join(c) for c in run.commands]
        self.assertFalse(any(c.startswith("helm test") for c in flat))
        self.assertTrue(any("describe pods" in c for c in flat))
        self.assertEqual(run.commands[-1], ["kind", "delete", "cluster", "--name", "c1"])


class AddressesTest(unittest.TestCase):
    def test_installs_one_host_with_paths(self) -> None:
        joined = " ".join(chart_install.install_arguments())
        for part in ("api.ingressPath=/api", "app.ingressPath=/app", "docs.ingressPath=/docs"):
            self.assertIn(part, joined)
        self.assertNotIn("api.publicUrl", joined)

    def test_loads_every_address_through_its_service(self) -> None:
        run = Recorder()
        chart_install.run_install("docker", "c1", "/tmp/x", run, run.capture)
        flat = [" ".join(c) for c in run.commands]
        loads = [c for c in flat if "get --raw" in c]
        self.assertEqual(len(loads), len(chart_install.ADDRESSES))
        for component in ("landing", "app", "docs", "api"):
            self.assertTrue(any(f"services/windkraft-{component}:http/proxy" in c for c in loads))

    def test_a_page_without_the_address_fails_the_check(self) -> None:
        class Silent(Recorder):
            def capture(self, command: Sequence[str]) -> tuple[int, str]:
                self.commands.append(list(command))
                return 0, "" if "--raw" in command else self.phase

        run = Silent()
        self.assertEqual(chart_install.run_install("docker", "c1", "/tmp/x", run, run.capture), 1)
        self.assertEqual(run.commands[-1], ["kind", "delete", "cluster", "--name", "c1"])


class UpgradeAndTestPodTest(unittest.TestCase):
    def test_upgrades_three_times_with_the_hook_and_tests_after_each(self) -> None:
        run = Recorder()
        chart_install.run_install("docker", "c1", "/tmp/x", run, run.capture)
        flat = [" ".join(c) for c in run.commands]
        upgrades = [c for c in flat if c.startswith("helm upgrade")]
        self.assertEqual(len(upgrades), 3)
        self.assertIn("api.logLevel=debug", upgrades[0])
        self.assertIn("api.persistenceEnabled=false", upgrades[1])
        self.assertIn("ci/hardening-off.yaml", upgrades[2])
        self.assertIn("--wait", upgrades[0])

    def test_a_test_that_never_ran_fails_the_check(self) -> None:
        run = Recorder(phase="")
        self.assertEqual(chart_install.run_install("docker", "c1", "/tmp/x", run, run.capture), 1)
        self.assertEqual(run.commands[-1], ["kind", "delete", "cluster", "--name", "c1"])
        flat = [" ".join(c) for c in run.commands]
        self.assertFalse(any(c.startswith("helm upgrade") for c in flat))

    def test_a_test_pod_that_failed_fails_the_check(self) -> None:
        run = Recorder(phase="Failed")
        self.assertEqual(chart_install.run_install("docker", "c1", "/tmp/x", run, run.capture), 1)


class MainTest(unittest.TestCase):
    def test_wrong_usage_returns_two(self) -> None:
        self.assertEqual(chart_install.main(["chart_install.py"]), 2)


if __name__ == "__main__":
    unittest.main()
