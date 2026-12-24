# SPDX-License-Identifier: Elastic-2.0
"""Tests of the upgrade notes, on a repository in a temporary directory."""

import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "scripts"))

import clean_environment  # noqa: E402, F401
import upgrade_notes  # noqa: E402

IDENTITY = [
    "-c",
    "user.name=Jane Doe",
    "-c",
    "user.email=jane@example.com",
    "-c",
    "commit.gpgsign=false",
    "-c",
    "tag.gpgsign=false",
    "-c",
    "core.hooksPath=/dev/null",
]

NOTE = """### Runners need an upgrade

**Do:** Upgrade every runner.
**Where:** Runners
**Otherwise:** No run starts.
"""
NOTHING = "### A field is gone\n\n**Do:** Nothing. No client sent it.\n"

BREAKING = (
    "feat!: drop a thing",
    "feat(api)!: drop a thing",
    "feat: drop a thing\n\nBREAKING CHANGE: the thing is gone",
    "feat: drop a thing\n\nBREAKING-CHANGE: the thing is gone",
    "feat: a thing\r\n\r\n```release-me\r\nfeat: one\r\nfix(api)!: two\r\n```\r\n",
)
NOT_BREAKING = (
    "feat: add a thing",
    "feat: say it!",
    "feat: add a thing\n\nThis is no BREAKING CHANGE: nothing moves.",
    "feat: add a thing\n\n```release-me\nfeat: one\n```\n\nfix!: outside the block",
)


class Repository(unittest.TestCase):
    def setUp(self) -> None:
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.git("init", "-b", "main")
        self.commit("docs: start", {"upgrade-notes/README.md": "# Upgrade notes\n"})
        self.git("branch", "base")

    def git(self, *arguments: str) -> None:
        subprocess.run(
            ["git", *IDENTITY, *arguments], cwd=self.root, check=True, capture_output=True
        )

    def commit(self, message: str, files: dict[str, str] | None = None) -> None:
        for name, text in (files or {}).items():
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(text, encoding="utf-8")
        self.git("add", "--all")
        self.git("commit", "--allow-empty", "-m", message)

    def check(self, env: dict[str, str] | None = None, base: str = "base") -> list[str]:
        return upgrade_notes.check(self.root, base, "HEAD", env or {})


class CheckTest(Repository):
    def test_what_counts_as_breaking(self) -> None:
        for message in BREAKING:
            with self.subTest(message):
                self.assertTrue(upgrade_notes.is_breaking(message))
        for message in NOT_BREAKING:
            with self.subTest(message):
                self.assertFalse(upgrade_notes.is_breaking(message))

    def test_a_breaking_commit_needs_a_note(self) -> None:
        for message in BREAKING:
            with self.subTest(message):
                self.git("checkout", "-B", "work", "base")
                self.commit(message)
                problems = self.check()
                self.assertEqual(len(problems), 1)
                self.assertIn("upgrade-notes/<slug>.md", problems[0])
                self.commit("docs: note", {"upgrade-notes/thing.md": NOTE})
                self.assertEqual(self.check(), [])

    def test_the_title_and_body_of_a_pull_request_count_instead_of_its_commits(self) -> None:
        self.commit("feat: a thing")
        for title, body in (("feat!: a thing", ""), ("feat: a thing", "BREAKING CHANGE: gone")):
            with self.subTest(title):
                self.assertEqual(len(self.check({"PR_TITLE": title, "PR_BODY": body})), 1)
        self.commit("feat!: another")
        self.assertEqual(self.check({"PR_TITLE": "feat: a thing", "PR_BODY": ""}), [])

    def test_a_change_that_is_not_breaking_passes(self) -> None:
        self.commit("feat: add a thing")
        self.assertEqual(self.check(), [])

    def test_a_changed_or_renamed_old_note_does_not_count(self) -> None:
        self.commit("docs: old", {"upgrade-notes/old.md": NOTE})
        self.git("branch", "--force", "base")
        self.commit("feat!: drop", {"upgrade-notes/old.md": NOTE + "\n"})
        self.assertEqual(len(self.check()), 1)
        self.git("mv", "upgrade-notes/old.md", "upgrade-notes/new.md")
        self.commit("docs: rename")
        self.assertEqual(len(self.check()), 1)

    def test_a_note_of_the_base_branch_does_not_count(self) -> None:
        self.git("checkout", "-b", "work")
        self.commit("feat!: drop")
        self.git("checkout", "base")
        self.commit("docs: theirs", {"upgrade-notes/theirs.md": NOTE})
        self.git("checkout", "work")
        self.assertEqual(len(self.check()), 1)

    def test_a_malformed_note_fails(self) -> None:
        for name, text in (
            ("a.md", "Runners need an upgrade\n"),
            ("b.md", "### A\n\n**Do:** Upgrade.\n**Where:** Runners\n"),
            ("c.md", "### A\n\n**Do:** Nothing. \n"),
            ("d.md", NOTHING + "**Where:** Runners\n"),
            ("e.md", NOTE.replace("Runners\n**O", "\n**O")),
            ("f.txt", NOTE),
            ("sub/g.md", NOTE),
        ):
            with self.subTest(name):
                self.git("checkout", "-B", "work", "base")
                self.commit("docs: note", {f"upgrade-notes/{name}": text})
                problems = self.check()
                self.assertEqual(len(problems), 1)
                self.assertTrue(problems[0].startswith(f"upgrade-notes/{name}: "))

    def test_in_a_merge_queue_the_note_of_one_commit_does_not_cover_another(self) -> None:
        queue = {"GITHUB_EVENT_NAME": "merge_group"}
        self.commit("feat!: one", {"upgrade-notes/one.md": NOTE})
        self.assertEqual(self.check(queue), [])
        self.commit("feat!: two")
        problems = self.check(queue)
        self.assertEqual(len(problems), 1)
        self.assertIn("the commit ", problems[0])
        self.assertEqual(self.check(), [], "one note covers the commits of a branch")

    def test_an_unknown_base_is_a_finding(self) -> None:
        self.assertIn("cannot read the range", self.check(base="nowhere")[0])


class RenderTest(Repository):
    def release(self, tag: str, files: dict[str, str]) -> None:
        self.commit(f"chore: {tag}", files)
        self.git("tag", tag)

    def test_only_the_notes_since_the_previous_stable_tag(self) -> None:
        self.release("v1.0.0", {"upgrade-notes/old.md": NOTE.replace("Runners", "Old")})
        self.commit("feat: b", {"upgrade-notes/b.md": NOTE.replace("Runners", "B")})
        self.git("tag", "v1.1.0-rc.1")
        self.release(
            "v1.1.0",
            {
                "upgrade-notes/a.md": NOTE.replace("Runners", "A"),
                "upgrade-notes/nothing.md": NOTHING,
            },
        )
        section = upgrade_notes.render(self.root, "v1.1.0")
        self.assertTrue(
            section.startswith("<!-- after-the-upgrade -->\n\n## After the upgrade\n\n")
        )
        self.assertLess(section.index("### A "), section.index("### B "))
        self.assertNotIn("Old", section)
        self.assertNotIn("Nothing", section)

    def test_head_previews_the_next_release(self) -> None:
        self.release("v1.0.0", {"upgrade-notes/old.md": NOTE})
        self.assertEqual(upgrade_notes.render(self.root, "HEAD"), "")
        self.commit("feat: new", {"upgrade-notes/new.md": NOTE.replace("Runners", "New")})
        section = upgrade_notes.render(self.root, "HEAD")
        self.assertIn("### New", section)
        self.assertEqual(section.count("### "), 1)

    def test_nothing_is_printed_when_no_note_is_left(self) -> None:
        self.release("v1.0.0", {})
        self.release("v1.1.0", {"upgrade-notes/nothing.md": NOTHING})
        self.assertEqual(upgrade_notes.render(self.root, "v1.1.0"), "")

    def test_the_first_release_takes_every_note(self) -> None:
        self.release("v1.0.0", {"upgrade-notes/a.md": NOTE})
        self.assertIn("### Runners", upgrade_notes.render(self.root, "v1.0.0"))

    def test_an_unknown_tag_is_an_error(self) -> None:
        with self.assertRaises(subprocess.CalledProcessError):
            upgrade_notes.render(self.root, "v9.9.9")


if __name__ == "__main__":
    unittest.main()
