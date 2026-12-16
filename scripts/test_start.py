import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
FAKE_TOOL = r"""#!/bin/sh
set -eu
tool=${0##*/}
printf '%s\0' "$tool" "$PWD" "$#" "$@" >> "$COMMAND_LOG"
case "$tool $*" in
  "${FAIL_COMMAND:-never}"*) exit 23 ;;
esac
if [ "$tool" = dispatch ] && [ -n "${DISPATCH_HOLD:-}" ]; then
  sleep 30
fi
if [ "$tool" = git ]; then
  case "$1" in
    status) printf '%s' "${GIT_DIRTY:-}" ;;
    tag) printf '%s' "${GIT_TAGS:-}" ;;
    rev-parse) printf '%s\n' abcdef123456 ;;
  esac
fi
if [ "$tool" = go ] && [ "$1" = build ]; then
  while [ "$#" -gt 0 ]; do
    if [ "$1" = -o ]; then
      shift
      cp "$0" "$1"
      chmod 755 "$1"
      break
    fi
    shift
  done
fi
"""


class StartTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve() / "checkout with spaces"
        self.root.mkdir()
        (self.root / "web").mkdir()
        (self.root / "scripts").mkdir()
        shutil.copyfile(ROOT / "start.sh", self.root / "start.sh")
        self.tools = Path(self.temp.name) / "tools"
        self.tools.mkdir()
        for tool in ("git", "go", "npm", "golangci-lint", "shellcheck", "python3"):
            path = self.tools / tool
            path.write_text(FAKE_TOOL)
            path.chmod(0o755)
        self.log = Path(self.temp.name) / "commands.log"
        self.env = {
            **os.environ,
            "PATH": f"{self.tools}:/usr/bin:/bin",
            "COMMAND_LOG": str(self.log),
            "SKIP_TESTS": "0",
            "GIT_TAGS": "",
            "GIT_DIRTY": "",
        }

    def run_start(self, *args, **env):
        return subprocess.run(
            ["/bin/bash", str(self.root / "start.sh"), "--foreground", *args],
            cwd=self.temp.name,
            env={**self.env, **env},
            text=True,
            capture_output=True,
            check=False,
        )

    def commands(self):
        fields = self.log.read_text().split("\0")[:-1]
        commands = []
        index = 0
        while index < len(fields):
            tool, cwd, count = fields[index:index + 3]
            end = index + 3 + int(count)
            commands.append([tool, fields[index + 3:end], cwd])
            index = end
        return commands

    def test_checks_builds_and_executes_from_checkout_with_arguments(self):
        result = self.run_start("--addr", "127.0.0.1:7898", "--db", "data/my tasks.db")
        self.assertEqual(result.returncode, 0, result.stderr)
        commands = self.commands()
        calls = [(tool, args) for tool, args, _ in commands]
        self.assertIn(("npm", ["ci"]), calls)
        self.assertIn(("npm", ["run", "lint"]), calls)
        self.assertIn(("npm", ["run", "typecheck"]), calls)
        self.assertIn(("npm", ["test"]), calls)
        self.assertIn(("go", ["test", "-race", "./..."]), calls)
        self.assertIn(("go", ["vet", "./..."]), calls)
        self.assertIn(("golangci-lint", ["run", "./..."]), calls)
        self.assertIn(("shellcheck", ["start.sh", "stop.sh"]), calls)
        build = next(i for i, (tool, args) in enumerate(calls) if tool == "go" and args[0] == "build")
        self.assertLess(calls.index(("npm", ["run", "build"])), build)
        self.assertIn("-X main.version=v0.0.0+source.abcdef123456", calls[build][1])
        self.assertEqual(
            commands[-1],
            ["dispatch", ["serve", "--addr", "127.0.0.1:7898", "--db", "data/my tasks.db"], str(self.root)],
        )
        self.assertEqual(list(self.root.glob(".dispatch.*")), [])

    def test_failed_checks_or_build_preserve_existing_binary_and_never_serve(self):
        for failure in ("npm ci", "npm run lint", "npm run typecheck", "npm test", "go test", "go vet", "golangci-lint run", "shellcheck start.sh", "python3 -m unittest", "npm run build", "go build"):
            with self.subTest(failure=failure):
                binary = self.root / "dispatch"
                binary.write_text("previous binary")
                self.log.write_text("")
                result = self.run_start(FAIL_COMMAND=failure)
                self.assertEqual(result.returncode, 23, result.stderr)
                self.assertEqual(binary.read_text(), "previous binary")
                self.assertNotIn("dispatch", [tool for tool, _, _ in self.commands()])
                self.assertEqual(list(self.root.glob(".dispatch.*")), [])

    def test_source_version_uses_newest_reachable_stable_tag(self):
        result = self.run_start(GIT_TAGS="v3.0.0-rc.1\nv2.10.0\nv2.9.0\n")
        self.assertEqual(result.returncode, 0, result.stderr)
        commands = self.commands()
        self.assertIn(["git", ["tag", "--merged", "HEAD", "--sort=-version:refname"], str(self.root)], commands)
        build = next(args for tool, args, _ in commands if tool == "go" and args[0] == "build")
        self.assertIn("-X main.version=v2.10.0+source.abcdef123456", build)

    def test_dirty_checkout_disables_updates(self):
        result = self.run_start(GIT_DIRTY=" M cmd/dispatch/main.go\n?? local.go\n")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("self-update disabled", result.stdout)
        build = next(args for tool, args, _ in self.commands() if tool == "go" and args[0] == "build")
        self.assertIn("-X main.version=dev", build)

    def test_skip_tests_still_builds_ui_and_forwards_update_opt_out(self):
        result = self.run_start("--no-self-update", SKIP_TESTS="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = [(tool, args) for tool, args, _ in self.commands()]
        self.assertIn(("npm", ["run", "build"]), calls)
        self.assertNotIn(("go", ["test", "-race", "./..."]), calls)
        self.assertNotIn(("npm", ["test"]), calls)
        self.assertNotIn(("golangci-lint", ["run", "./..."]), calls)
        self.assertEqual(calls[-1], ("dispatch", ["serve", "--no-self-update"]))

    def run_background(self, *args):
        return subprocess.run(
            ["/bin/bash", str(self.root / "start.sh"), *args],
            cwd=self.temp.name,
            env={**self.env, "SKIP_TESTS": "1", "DISPATCH_HOLD": "1"},
            text=True,
            capture_output=True,
            check=False,
            timeout=30,
        )

    def test_default_runs_in_background_with_pidfile_and_log(self):
        result = self.run_background("--addr", "127.0.0.1:7898")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("./stop.sh", result.stdout)
        pid = (self.root / "data" / "dispatch.pid").read_text().strip()
        self.assertTrue(pid.isdigit())
        self.addCleanup(os.kill, int(pid), 15)
        again = self.run_background()
        self.assertNotEqual(again.returncode, 0)
        self.assertIn("already running", again.stderr)
        self.assertTrue((self.root / "data" / "dispatch.log").exists())
        self.assertEqual(self.commands()[-1][1], ["serve", "--addr", "127.0.0.1:7898"])

    def test_conflicting_flags_are_rejected(self):
        result = self.run_background("--foreground", "--logs")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("cannot be combined", result.stderr)

    def test_stop_without_server_is_a_noop_and_clears_stale_pidfile(self):
        shutil.copyfile(ROOT / "stop.sh", self.root / "stop.sh")
        (self.root / "data").mkdir()
        pidfile = self.root / "data" / "dispatch.pid"
        pidfile.write_text("999999\n")
        result = subprocess.run(["/bin/bash", str(self.root / "stop.sh")], capture_output=True, text=True, check=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("not running", result.stdout)
        self.assertFalse(pidfile.exists())

    def test_missing_tool_has_actionable_error(self):
        (self.tools / "golangci-lint").unlink()
        result = self.run_start()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("golangci-lint", result.stderr)
        self.assertIn("SKIP_TESTS=1", result.stderr)
        self.assertFalse((self.root / "dispatch").exists())


if __name__ == "__main__":
    unittest.main()
