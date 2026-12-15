#!/usr/bin/env python3
"""Record an explicit task assignment for a Codex or Claude Code session."""

import argparse
from pathlib import Path
import sys
import unicodedata

# Also find the sibling helper when the worker runs Python in isolated mode.
if __name__ == "__main__":
    sys.dont_write_bytecode = True
    sys.path.insert(0, str(Path(__file__).resolve().parent))

from claude_child import append_once, config_path, raw_id

LIMITS = {"task": 200, "title": 200, "role": 80}


def validate_task(row):
    if (not isinstance(row, dict) or not {"session", "task"} <= row.keys()
            or row.keys() - {"session"} - LIMITS.keys()):
        raise ValueError("invalid session task")
    session = row["session"]
    if not isinstance(session, str) or not session.startswith(("codex:", "claude:")):
        raise ValueError("expected codex:<uuid> or claude:<uuid>")
    raw_id(session.split(":", 1)[1])
    for field, limit in LIMITS.items():
        if field in row:
            text = row[field]
            if (not isinstance(text, str) or not 1 <= len(text) <= limit or text.strip() != text
                    or any(unicodedata.category(c) in ("Cc", "Cs") for c in text)):
                raise ValueError(f"invalid {field}, expected 1 to {limit} characters without "
                                 "control characters or surrounding whitespace")


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--session", required=True, help="codex:<uuid> or claude:<uuid>")
    parser.add_argument("--task", required=True, help="stable task ID shared by all attempts")
    parser.add_argument("--title", help="display title for the task")
    parser.add_argument("--role", help="this session's role in the task")
    row = {key: value for key, value in vars(parser.parse_args()).items() if value is not None}
    try:
        path = config_path("AI_SESSIONS_TASKS_FILE", "session-tasks.json")
        append_once(path, "tasks", "session", row, validate_task)
    except (OSError, ValueError, RecursionError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
