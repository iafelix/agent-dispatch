import unittest
from unittest.mock import patch

from release_notes import Commit, next_version, previous_tag, read_commits, release_notes


class ReleaseNotesTests(unittest.TestCase):
    def test_initial_feature_release(self):
        commits = [Commit("1234567890", "feat(web): add approvals", "")]
        self.assertEqual(next_version(None, commits), "v0.1.0")
        self.assertIn("## Features", release_notes("v0.1.0", None, commits))

    def test_patch_release_from_bugfix(self):
        commits = [Commit("1234567890", "fix(api): reject stale token", "")]
        self.assertEqual(next_version("v1.2.3", commits), "v1.2.4")

    def test_minor_release_takes_precedence_over_patch(self):
        commits = [
            Commit("1234567890", "fix(api): reject stale token", ""),
            Commit("abcdef0123", "feat(web): show approvals", ""),
        ]
        self.assertEqual(next_version("v1.2.3", commits), "v1.3.0")

    def test_breaking_release_and_important_trailer(self):
        commits = [
            Commit("1234567890", "feat(api)!: change task response", "Important: API consumers must update.\nBREAKING CHANGE: response renamed"),
        ]
        self.assertEqual(next_version("v1.2.3", commits), "v2.0.0")
        notes = release_notes("v2.0.0", "v1.2.3", commits)
        self.assertIn("## Important\n\n- API consumers must update.", notes)
        self.assertIn("**BREAKING:**", notes)

    def test_release_as_overrides_calculated_version(self):
        commits = [Commit("1234567890", "chore(release): prepare beta", "Release-As: v3.4.5")]
        self.assertEqual(next_version("v1.2.3", commits), "v3.4.5")
        self.assertEqual(release_notes("v3.4.5", "v1.2.3", commits), "# v3.4.5\n")

    def test_release_as_conflicts_are_rejected(self):
        commits = [
            Commit("1234567890", "feat: add one", "Release-As: v1.2.0"),
            Commit("abcdef0123", "feat: add two", "Release-As: v1.3.0"),
        ]
        with self.assertRaisesRegex(ValueError, "conflicting"):
            next_version("v1.0.0", commits)

    def test_no_release_or_unrecognized_commits_are_rejected(self):
        with self.assertRaisesRegex(ValueError, "no conventional commits"):
            next_version(None, [Commit("1234567890", "misc update", "")])
        with self.assertRaisesRegex(ValueError, "no releasable"):
            next_version("v1.0.0", [Commit("1234567890", "docs: fix typo", "")])

    def test_wrong_tag_is_rejected(self):
        with self.assertRaisesRegex(ValueError, "does not match"):
            release_notes("v1.2.3", "v1.2.0", [Commit("1234567890", "fix: repair bug", "")])

    def test_other_commit_types_are_listed(self):
        commits = [Commit("1234567890", "chore(ci): update scanner", "")]
        notes = release_notes("v1.0.1", "v1.0.0", [Commit("abcdef0123", "fix: a bug", ""), *commits])
        self.assertIn("## Other changes", notes)
        self.assertIn("update scanner", notes)

    def test_invalid_semver_is_rejected(self):
        with self.assertRaisesRegex(ValueError, "invalid semantic version"):
            next_version("v1.0", [Commit("1234567890", "fix: repair bug", "")])

    @patch("release_notes.subprocess.run")
    def test_reads_nul_delimited_commit_records(self, run):
        run.return_value.stdout = "abc123\0feat: add feature\0Important: note\n\0def456\0fix: repair bug\0body\0\n"
        self.assertEqual(
            read_commits("v1.0.0", "v0.9.0"),
            [Commit("abc123", "feat: add feature", "Important: note"), Commit("def456", "fix: repair bug", "body")],
        )
        self.assertEqual(run.call_args.args[0][-1], "v0.9.0..v1.0.0")

    @patch("release_notes.subprocess.run")
    def test_rejects_malformed_git_commit_records(self, run):
        run.return_value.stdout = "abc123\0feat: missing body"
        with self.assertRaisesRegex(ValueError, "malformed"):
            read_commits("v1.0.0", None)

    @patch("release_notes.subprocess.run")
    def test_previous_tag_is_optional(self, run):
        run.return_value.returncode = 128
        self.assertIsNone(previous_tag("v0.1.0"))
        run.return_value.returncode = 0
        run.return_value.stdout = "v0.1.0\n"
        self.assertEqual(previous_tag("v0.2.0"), "v0.1.0")


if __name__ == "__main__":
    unittest.main()
