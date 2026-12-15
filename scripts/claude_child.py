#!/usr/bin/env python3
"""Link a fresh Claude Code print session to a Codex thread, or register an ID pair."""

import argparse
import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import uuid

LIMIT = 4 * 1024 * 1024


def config_path(env, filename):
    override = os.getenv(env)
    if override is not None:
        path = Path(override)
        if not path.is_absolute():
            raise ValueError(f"{env} must be absolute")
        return path
    if sys.platform == "darwin":
        config = Path.home() / "Library" / "Application Support"
    elif os.name == "nt":
        config = Path(os.getenv("APPDATA", ""))
    else:
        config = Path(os.getenv("XDG_CONFIG_HOME") or Path.home() / ".config")
    if not config.is_absolute():
        raise ValueError("expected an absolute user configuration directory")
    return config / "ai-sessions-dashboard" / filename


def links_path():
    return config_path("AI_SESSIONS_LINKS_FILE", "session-links.json")


def raw_id(value):
    if not isinstance(value, str) or str(uuid.UUID(value)) != value:
        raise ValueError("expected a lowercase UUID with dashes")
    return value


def unique_keys(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("duplicate field in session metadata")
    return obj


def regular_file(path):
    try:
        mode = path.lstat().st_mode
    except FileNotFoundError:
        return False
    if not stat.S_ISREG(mode):
        raise ValueError("expected a regular file")
    return True


def read_rows(path, table):
    if not regular_file(path):
        return []
    with path.open("rb") as source:
        data = source.read(LIMIT + 1)
    if len(data) > LIMIT:
        raise ValueError(f"session {table} exceed 4 MiB")
    doc = json.loads(data.decode("utf-8"), object_pairs_hook=unique_keys)
    if (not isinstance(doc, dict) or set(doc) != {"version", table}
            or type(doc["version"]) is not int or doc["version"] != 1
            or not isinstance(doc[table], list)):
        raise ValueError(f"expected a version 1 session {table} file")
    return doc[table]


def append_once(path, table, key, record, validate):
    """Lock a stable sidecar, since replacing the JSON changes its inode."""
    validate(record)
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    sidecar = path.with_name(path.name + ".lock")
    regular_file(sidecar)
    with sidecar.open("a+b") as lock:
        if os.name == "nt":
            import msvcrt
            lock.seek(0)
            msvcrt.locking(lock.fileno(), msvcrt.LK_LOCK, 1)
        else:
            import fcntl
            fcntl.flock(lock, fcntl.LOCK_EX)
        rows = read_rows(path, table)
        for row in rows:
            validate(row)
            if row[key] == record[key] and row != record:
                raise ValueError(f"conflicting session {table} for {record[key]}")
        if record in rows:
            return
        rows.append(record)
        data = json.dumps({"version": 1, table: rows}, separators=(",", ":"), ensure_ascii=False).encode()
        if len(data) > LIMIT:
            raise ValueError(f"session {table} would exceed 4 MiB")
        temp = tempfile.NamedTemporaryFile(dir=path.parent, delete=False)
        try:
            with temp:
                temp.write(data)
                temp.flush()
                os.fsync(temp.fileno())
            os.replace(temp.name, path)
        finally:
            Path(temp.name).unlink(missing_ok=True)


def validate_link(row):
    if not isinstance(row, dict) or set(row) != {"parent", "child"}:
        raise ValueError("invalid session link")
    for field, prefix in (("parent", "codex:"), ("child", "claude:")):
        value = row[field]
        if not isinstance(value, str) or not value.startswith(prefix):
            raise ValueError("wrong provider in session link")
        raw_id(value[len(prefix):])


def register(path, parent, child):
    link = {"parent": "codex:" + parent, "child": "claude:" + child}
    append_once(path, "links", "child", link, validate_link)


# Only fresh, persistent print sessions. Factories that need other options can
# allocate their own UUID and use --register before starting the process.
def check_launch(args):
    if not args or args[0] not in ("-p", "--print"):
        raise ValueError("expected -- -p [options] [prompt]")
    switches = {"--restricted", "--strict-mcp-config", "--verbose", "--include-partial-messages"}
    valued = {"--model", "--tools", "--permission-prompts", "--permission-mode",
              "--input-format", "--output-format", "--max-turns", "--effort", "--add-dir"}
    options = iter(args[1:])
    for option in options:
        if option == "--":
            return
        if option in switches:
            continue
        if option in valued and not next(options, "-").startswith("-"):
            continue
        if not option.startswith("-") and next(options, None) is None:
            return
        raise ValueError("unsupported Claude arguments, use --register for custom launches")


def main(argv):
    parser = argparse.ArgumentParser(
        description=__doc__, allow_abbrev=False,
        usage="%(prog)s [--parent UUID] (--register UUID | -- -p [options] [prompt])",
    )
    parser.add_argument("--parent", default=os.getenv("CODEX_THREAD_ID"), help="Codex thread UUID")
    parser.add_argument("--register", metavar="UUID", help="record this Claude UUID without launching")
    boundary = argv.index("--") if "--" in argv else len(argv)
    args = parser.parse_args(argv[:boundary])
    launch = argv[boundary + 1:]
    if not args.parent:
        parser.error("set CODEX_THREAD_ID or supply --parent UUID")
    try:
        if args.register is None:
            check_launch(launch)
            child = str(uuid.uuid4())
        elif boundary != len(argv):
            parser.error("--register cannot launch a process")
        else:
            child = args.register
        register(links_path(), args.parent, child)
        print("claude:" + child, file=sys.stderr, flush=True)
        if launch:
            command = ["claude", "--session-id", child, *launch]
            if os.name == "nt":
                return subprocess.call(command)
            os.execvp(command[0], command)
    except (OSError, ValueError, RecursionError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
