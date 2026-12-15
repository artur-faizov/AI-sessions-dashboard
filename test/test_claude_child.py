"""Run with python3 -B -m unittest test/test_claude_child.py. No live CLI or dashboard."""

from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import uuid

SCRIPT = Path(__file__).resolve().parents[1] / "scripts" / "claude_child.py"


def new_id():
    return str(uuid.uuid4())


class TestClaudeChild(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.root = Path(scratch.name)
        self.file = self.root / "session-links.json"
        self.parent = new_id()
        # No real claude command is reachable by these processes.
        self.env = dict(os.environ, PATH=str(self.root), HOME=str(self.root),
                        XDG_CONFIG_HOME=str(self.root), APPDATA=str(self.root),
                        CODEX_THREAD_ID=self.parent, AI_SESSIONS_LINKS_FILE=str(self.file))

    def invoke(self, *args, code=0, stdin=""):
        result = subprocess.run([sys.executable, "-I", str(SCRIPT), *args], env=self.env,
                                cwd=self.root, input=stdin, capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, code, result.stderr)
        return result

    def test_default_path_is_in_the_user_config_directory(self):
        del self.env["AI_SESSIONS_LINKS_FILE"]
        child = new_id()
        self.invoke("--register", child)
        config = self.root / "Library/Application Support" if sys.platform == "darwin" else self.root
        saved = config / "ai-sessions-dashboard" / "session-links.json"
        self.assertEqual(json.loads(saved.read_bytes())["links"], [
            {"parent": "codex:" + self.parent, "child": "claude:" + child}])

    def test_concurrent_registrations_and_retries(self):
        parent = new_id()
        children = [new_id() for _ in range(12)]

        def register(child):
            self.invoke("--parent", parent, "--register", child)

        with ThreadPoolExecutor(max_workers=6) as pool:
            list(pool.map(register, children + children[:3]))
        doc = json.loads(self.file.read_bytes())
        self.assertEqual(doc["version"], 1)
        self.assertCountEqual(doc["links"], [
            {"parent": "codex:" + parent, "child": "claude:" + child} for child in children])
        original = self.file.read_bytes()
        self.invoke("--register", children[0], code=2)
        self.assertEqual(self.file.read_bytes(), original)
        if os.name == "posix":
            self.assertEqual(self.file.stat().st_mode & 0o077, 0)

    def test_refuse_corrupt_or_unsupported_file(self):
        for original in (b"oops", b'{"version":2,"links":[]}', b'{"version":true,"links":[]}',
                         b'{"version":1,"links":[{}]}', b'{"version":1,"links":[],"links":[]}',
                         b" " * (4 * 1024 * 1024) + b'{"version":1,"links":[]}'):
            self.file.write_bytes(original)
            self.invoke("--register", new_id(), code=2)
            self.assertEqual(self.file.read_bytes(), original)

    def test_invalid_ids_paths_and_modes_cannot_register(self):
        for args in (["--register", "wrong"], ["--parent", "A" + new_id()[1:], "--register", new_id()],
                     ["--register", new_id(), "--", "-p"], ["--", "update"], ["--", "-p", "-c"],
                     ["--", "-p", "--resume", new_id()], ["--", "-p", "--no-session-persistence"],
                     ["--", "-p", "--session-id=" + new_id()], ["--", "-p", "--model", "--resume"]):
            with self.subTest(args=args):
                self.invoke(*args, code=2)
        self.assertFalse(self.file.exists())
        del self.env["CODEX_THREAD_ID"]
        self.invoke("--register", new_id(), code=2)
        self.env["CODEX_THREAD_ID"] = self.parent
        for invalid in ("", "relative.json"):
            self.env["AI_SESSIONS_LINKS_FILE"] = invalid
            self.invoke("--register", new_id(), code=2)

    @unittest.skipUnless(os.name == "posix", "requires POSIX symlink and shebang")
    def test_direct_launch_preserves_arguments_and_streams(self):
        (self.root / "python3").symlink_to(sys.executable)
        fake = self.root / "claude"
        fake.write_text("""#!/usr/bin/env python3
import json, os, sys
with open(os.environ["AI_SESSIONS_LINKS_FILE"]) as f:
    link = json.load(f)["links"][0]
print(json.dumps([sys.argv[1:], sys.stdin.read(), link]))
sys.exit(17)
""")
        fake.chmod(0o700)
        args = ["-p", "--tools", "", "--strict-mcp-config", "--permission-prompts", "none",
                "--restricted", "--model", "opus", "--verbose", "--output-format", "stream-json",
                "--include-partial-messages", "--", "literal $prompt and spaces"]
        result = self.invoke("--", *args, code=17, stdin="a private instruction")
        argv, input_text, link = json.loads(result.stdout)
        child = argv[1]
        self.assertEqual(uuid.UUID(child).version, 4)
        self.assertEqual(argv, ["--session-id", child, *args])
        self.assertEqual(input_text, "a private instruction")
        self.assertEqual(link, {"parent": "codex:" + self.parent, "child": "claude:" + child})
        self.assertEqual(result.stderr.strip(), link["child"])
        self.assertEqual(json.loads(self.file.read_bytes()), {"version": 1, "links": [link]})

    @unittest.skipUnless(os.name == "posix", "requires symbolic links")
    def test_does_not_follow_symlink(self):
        target = self.root / "other"
        self.file.symlink_to(target)
        self.invoke("--register", new_id(), code=2)
        self.assertTrue(self.file.is_symlink())
        self.assertFalse(target.exists())
