"""Run with python3 -B -m unittest test/test_tag_session.py."""

from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import uuid

SCRIPTS = Path(__file__).resolve().parents[1] / "scripts"
TASK = "factory/project/42"


class TestTaskRegistration(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.root = Path(scratch.name)
        self.file = self.root / "tasks.json"
        self.links = self.root / "links.json"
        self.env = dict(os.environ, PATH=str(self.root), HOME=str(self.root),
                        APPDATA=str(self.root), XDG_CONFIG_HOME=str(self.root),
                        AI_SESSIONS_TASKS_FILE=str(self.file), AI_SESSIONS_LINKS_FILE=str(self.links))
        self.session = "codex:" + str(uuid.uuid4())

    def invoke(self, *args, script="tag_session.py", code=0):
        result = subprocess.run([sys.executable, "-I", str(SCRIPTS / script), *args],
                                env=self.env, cwd=self.root, text=True, capture_output=True, timeout=15)
        self.assertEqual(result.returncode, code, result.stderr)

    def test_parallel_roles_are_recorded_once_including_a_linked_session(self):
        child = str(uuid.uuid4())
        self.invoke("--parent", self.session.split(":")[1], "--register", child, script="claude_child.py")
        original = self.links.read_bytes()
        sessions = [self.session, "claude:" + child, *["codex:" + str(uuid.uuid4()) for _ in range(4)]]
        roles = ["Planner", "Author", "Reviewer", "Tester", "Reviewer", "Tester"]
        title = "Review changes 🧪"
        rows = [dict(session=s, task=TASK, role=r, title=title) for s, r in zip(sessions, roles)]

        def tag(row):
            self.invoke("--session", row["session"], "--task", TASK, "--role", row["role"], "--title", title)

        with ThreadPoolExecutor(max_workers=6) as pool:
            list(pool.map(tag, rows + rows[:3]))
        result = json.loads(self.file.read_bytes())
        self.assertEqual(result["version"], 1)
        self.assertCountEqual(result["tasks"], rows)
        self.assertEqual(self.links.read_bytes(), original)

    def test_conflict_keeps_original_and_next_writer_can_continue(self):
        args = ["--session", self.session, "--task", TASK]
        self.invoke(*args)
        original = self.file.read_bytes()
        self.invoke(*args, "--role", "New role", code=2)
        self.invoke("--session", self.session, "--task", TASK + "/other", code=2)
        self.assertEqual(self.file.read_bytes(), original)
        self.invoke("--session", "claude:" + str(uuid.uuid4()), "--task", TASK)
        self.assertEqual(len(json.loads(self.file.read_bytes())["tasks"]), 2)

    def test_reject_invalid_fields_and_malformed_file(self):
        for session, task, extra in [
            ("other:" + str(uuid.uuid4()), TASK, []),
            ("claude:bad", TASK, []),
            (self.session, " leading", []),
            (self.session, "x" * 201, []),
            (self.session, TASK, ["--title", ""]),
            (self.session, TASK, ["--role", "x\ny"]),
            (self.session, TASK, ["--role", "x" * 81]),
        ]:
            self.invoke("--session", session, "--task", task, *extra, code=2)
        self.assertFalse(self.file.exists())
        corrupt = b'{"version":1,"tasks":[{"task":"missing-session"}]}'
        self.file.write_bytes(corrupt)
        self.invoke("--session", self.session, "--task", TASK, code=2)
        self.assertEqual(self.file.read_bytes(), corrupt)

    def test_default_path_and_unicode_limits(self):
        del self.env["AI_SESSIONS_TASKS_FILE"]
        self.invoke("--session", self.session, "--task", "a" * 200, "--role", "🧪" * 80)
        config = self.root / "Library/Application Support" if sys.platform == "darwin" else self.root
        saved = config / "ai-sessions-dashboard" / "session-tasks.json"
        self.assertEqual(json.loads(saved.read_bytes())["tasks"], [
            {"session": self.session, "task": "a" * 200, "role": "🧪" * 80}])
        self.assertFalse(self.links.exists())
