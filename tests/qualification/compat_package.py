"""Explicit package compatibility qualification (TASK-051); never run by the common gate.

Extracts the v0.1.2 archive and, for the legs that need it, the v0.1.1
predecessor archive outside the checkout, verifies both, and runs only
foreground ``daemon run --backend local --root <root>`` controllers on short
owner-private roots under ``/private/tmp`` with minimal ``env -i``-style
environments. Nothing installs a service, calls ``launchctl`` or touches a VM.

Legs (``--legs``, default all):

- ``m1``: v0.1.1 CLI against a v0.1.2 controller;
- ``m2``: v0.1.2 CLI against a v0.1.1 controller, including raw-socket refusals;
- ``m3``: v0.1.2 with v0.1.2, then ``observer_package.run`` on the same controller;
- ``r4``: the v0.1.1 closed lock decoders (key sets generated from cc50d76);
- ``migration``: a v0.1.1 home upgraded to schema 14, then the v0.1.1 refusal;
- ``wrapper``: the reference project carrier matrix W1-W5 (needs ``--project-source``);
- ``fault``: the pinned real fault mode (K5-4);
- ``capture``: the K5-2 Describe and operations capture at ``/private/tmp/t051-k5``.

``--legs capture,fault`` is the short rerun on a later archive. ``--generate-keysets
<locks.go>`` prints the closed key sets that ``V011_LOCK_KEYSETS`` embeds.
"""

import argparse
import ctypes
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import time

HERE = Path(__file__).resolve().parent
_SPEC = importlib.util.spec_from_file_location("observer_package", HERE / "observer_package.py")
OP = importlib.util.module_from_spec(_SPEC)
_SPEC.loader.exec_module(OP)

LEGS = ("m1", "m2", "m3", "r4", "migration", "wrapper", "fault", "capture")
PREDECESSOR_LEGS = {"m1", "m2", "migration", "wrapper"}
UNSUPPORTED = "UNSUPPORTED: The selected controller did not advertise "
REF = "aq:t051:job:compat"
# Generated once by generate_keysets() from `git show cc50d76:internal/managed/locks.go`.
V011_LOCK_KEYSETS = {
    "LockList": {"installation_id": None, "more": None, "next_cursor": None, "now": None, "requests": "[]LockRequest"},
    "LockReceipt": {"force": None, "grant_id": None, "operation": None, "reason": None, "recorded_at": None,
                    "request_id": None, "state": None},
    "LockReply": {"current": "LockRequest", "receipt": "LockReceipt"},
    "LockRequest": {"ended_at": None, "forced": None, "generation": None, "grant_id": None, "granted_at": None,
                    "holder": None, "installation_id": None, "liveness_deadline": None, "liveness_seconds": None,
                    "lock_id": None, "max_hold_deadline": None, "max_hold_seconds": None, "queue_deadline": None,
                    "queued_at": None, "reason": None, "request_id": None, "request_key": None, "sequence": None,
                    "slot": None, "state": None},
}
# Rows that carry Job, admission, lock and retention identity; a startup must leave them byte-identical.
IDENTITY_TABLES = ("managed_admissions", "managed_jobs", "managed_job_inputs", "managed_parent_context",
                   "managed_job_bounds", "managed_mutations", "managed_runs", "managed_lock_requests",
                   "managed_lock_slots", "managed_manual_sessions", "managed_purges")
SCHEMA14_OBJECTS = {("table", "managed_context_refs"), ("index", "sqlite_autoindex_managed_context_refs_1"),
                    ("index", "managed_jobs_unfinished"), ("index", "managed_lock_requests_active")}


def generate_keysets(source: str, roots=("LockList", "LockRequest", "LockReply")) -> dict:
    """Closed key sets from Go JSON tags, recursing over struct types declared in the same file."""
    structs = {}
    for name, body in re.findall(r"^type (\w+) struct \{\n(.*?)^\}", source, re.M | re.S):
        fields = {}
        for line in body.splitlines():
            match = re.match(r'\s+\w+\s+([\w.*\[\]]+)\s+`json:"([^",]+)[^"]*"`', line)
            if match:
                fields[match.group(2)] = match.group(1).lstrip("*")
        structs[name] = fields
    out, pending = {}, list(roots)
    while pending:
        name = pending.pop()
        if name in out:
            continue
        fields = {}
        for key, kind in structs[name].items():
            element = kind[2:] if kind.startswith("[]") else kind
            nested = element if element in structs else None
            fields[key] = None if nested is None else ("[]" if kind.startswith("[]") else "") + nested
            if nested:
                pending.append(nested)
        out[name] = fields
    return dict(sorted(out.items()))


def strict_issues(value, kind: str, keysets: dict = V011_LOCK_KEYSETS, path: str = "$") -> list[str]:
    """What a closed (DisallowUnknownFields) decoder of the v0.1.1 type would reject."""
    if kind.startswith("[]"):
        return [issue for index, item in enumerate(value or [])
                for issue in strict_issues(item, kind[2:], keysets, f"{path}[{index}]")]
    issues = [f"{path}.{key}" for key in value if key not in keysets[kind]]
    for key, nested in keysets[kind].items():
        if nested is not None and value.get(key) is not None:
            issues += strict_issues(value[key], nested, keysets, f"{path}.{key}")
    return issues


def libc_realpath(path: str) -> str:
    libc = ctypes.CDLL(None, use_errno=True)
    libc.realpath.restype = ctypes.c_char_p
    buffer = ctypes.create_string_buffer(1024)
    result = libc.realpath(os.fsencode(path), buffer)
    if result is None:
        raise OSError(ctypes.get_errno(), "realpath failed", path)
    return os.fsdecode(result)


def encode(value):
    if isinstance(value, bytes):
        return "b:" + value.hex()
    if isinstance(value, str):
        return "s:" + value.encode("utf-8").hex()
    if isinstance(value, float):
        return "f:" + value.hex()
    return value


def dump(root: Path, scratch: Path) -> dict:
    """Typed, byte-exact dump of a stopped store, read from a private copy so the root is never opened."""
    copy = scratch / f"dump-{time.monotonic_ns()}"
    copy.mkdir(mode=0o700)
    try:
        for suffix in ("", "-wal", "-shm"):
            source = root / ("state.sqlite" + suffix)
            if source.exists():
                shutil.copy2(source, copy / source.name)
        connection = sqlite3.connect(copy / "state.sqlite")
        try:
            schema = sorted(connection.execute("SELECT type, name, tbl_name, sql FROM sqlite_schema").fetchall(),
                            key=lambda row: (row[0], row[1]))
            tables = {}
            for (name,) in connection.execute("SELECT name FROM sqlite_schema WHERE type='table' ORDER BY name"):
                columns = len(connection.execute(f'PRAGMA table_info("{name}")').fetchall())
                order = ", ".join(str(index + 1) for index in range(columns))
                tables[name] = [[encode(value) for value in row]
                                for row in connection.execute(f'SELECT * FROM "{name}" ORDER BY {order}')]
            return {"user_version": connection.execute("PRAGMA user_version").fetchone()[0],
                    "schema": [list(row) for row in schema], "tables": tables}
        finally:
            connection.close()
    finally:
        shutil.rmtree(copy)


def changed_tables(before: dict, after: dict) -> list[str]:
    names = set(before["tables"]) | set(after["tables"])
    return sorted(name for name in names if before["tables"].get(name) != after["tables"].get(name))


def tree_inventory(root: Path, exclude=("manifest.json",)) -> dict:
    found = {}
    for path in sorted(root.rglob("*")):
        relative = str(path.relative_to(root))
        if path.is_file() and not path.is_symlink() and relative not in exclude:
            found[relative] = hashlib.sha256(path.read_bytes()).hexdigest()
    return found


class Run:
    """Shared state: extracted packages, a private top directory and the controllers to stop."""

    def __init__(self, args, top: Path):
        self.args, self.top = args, top
        self.package = OP.extract(args.archive, top / "new")
        self.new = self.package / "haepari"
        self.old_package = self.old = None
        if args.predecessor_archive is not None:
            self.old_package = OP.extract(args.predecessor_archive, top / "old")
            self.old = self.old_package / "haepari"
        self.controllers: list = []

    def place(self, name: str) -> tuple[Path, Path, Path]:
        base = self.top / name
        base.mkdir(mode=0o700)
        home = base / "home"
        home.mkdir(mode=0o700)
        work = base / "work"
        work.mkdir(mode=0o700)
        return base / "s", home, work

    def start(self, binary: Path, root: Path, home: Path, **kwargs):
        controller = OP.Controller(binary, root, home, **kwargs)
        self.controllers.append(controller)
        return controller

    def stop(self, controller) -> int:
        code = controller.stop()
        self.controllers.remove(controller)
        assert code == 0, f"controller exited {code}"
        return code


def count_jobs(controller, binary=None) -> int:
    listed = controller.ok("jobs", "list", "--limit", "100", "--json", binary=binary)["data"]
    assert not listed.get("more")
    return len(listed["jobs"])


def lock_keys(controller, lock: str, binary=None) -> set:
    page = controller.ok("locks", "list", "--lock", lock, "--limit", "100", "--json", binary=binary)["data"]
    return {row["request_key"] for row in page["requests"]}


def context_rows(root: Path, scratch: Path) -> list:
    return dump(root, scratch)["tables"].get("managed_context_refs")


def leg_m1(run: Run) -> dict:
    """v0.1.1 CLI -> v0.1.2 controller."""
    root, home, work = run.place("m1")
    controller = run.start(run.new, root, home)
    old, out = run.old, {}
    OP.register_local(controller, run.package, work, "pkg-local")
    OP.register_lock(controller, run.package, work, "pkg-review")
    ambient = {"AQUARIUM_CONTEXT": json.dumps({"v": 1, "refs": [REF]})}

    spec = OP.localized_job(run.old_package, work, "m1-submit", "pkg-local")
    submitted = controller.cli("submit", "--spec", str(spec), "--request-key", "m1-submit", "--json", binary=old, extra=ambient)
    assert submitted.returncode == 0 and submitted.stderr == "", (submitted.returncode, submitted.stderr)
    job = json.loads(submitted.stdout)["data"]["job_id"]
    assert OP.wait_verdict(controller, job, 0)["final_verdict"] == "PASS"
    ran = controller.cli("run", "--spec", str(OP.localized_job(run.old_package, work, "m1-run", "pkg-local")),
                         "--request-key", "m1-run", binary=old, extra=ambient)
    assert ran.returncode == 0 and ran.stderr == "", (ran.returncode, ran.stderr)
    acquired = controller.cli("lock", "acquire", "pkg-review", "--request-key", "m1-lock", "--holder", "t051",
                              "--json", binary=old, extra=ambient)
    assert acquired.returncode == 0 and acquired.stderr == ""
    grant = json.loads(acquired.stdout)["data"]["current"]
    inspected = controller.ok("inspect", job, "--attribution", "--json")["data"]
    assert "context_refs" not in inspected
    rows = controller.ok("locks", "list", "--lock", "pkg-review", "--attribution", "--json")["data"]["requests"]
    assert all("context_refs" not in row for row in rows)
    controller.ok("lock", "release", grant["grant_id"], "--json", binary=old)
    out["no_refs_and_ambient"] = "submit, run (text) and lock acquire exit 0 with empty stderr; nothing recorded"

    attributed = OP.localized_job(run.package, work, "m1-attributed", "pkg-local")
    ref_job = controller.ok("submit", "--spec", str(attributed), "--request-key", "m1-attributed",
                            "--context-ref", REF, "--json")["data"]["job_id"]
    ref_lock = controller.ok("lock", "acquire", "pkg-review", "--request-key", "m1-attributed-lock", "--holder", "t051",
                             "--context-ref", REF, "--json")["data"]["current"]
    observed = {}
    for name, args in (("inspect", ["inspect", ref_job, "--json"]),
                       ("wait", ["wait", ref_job, "--timeout", "30s", "--json"]),
                       ("jobs_list", ["jobs", "list", "--json"]),
                       ("events_follow", ["events", ref_job, "--follow", "--json"]),
                       ("locks_list", ["locks", "list", "--lock", "pkg-review", "--json"])):
        result = controller.cli(*args, binary=old)
        assert result.returncode == 0 and result.stderr == "", (name, result.returncode, result.stderr)
        observed[name] = 0
    out["old_reads_of_attributed_records"] = observed
    controller.ok("lock", "release", ref_lock["grant_id"], "--json")

    before = count_jobs(controller)
    refused = controller.cli("submit", "--spec", str(spec), "--request-key", "m1-flag", "--context-ref", REF,
                             "--json", binary=old)
    assert refused.returncode == 2 and refused.stdout == ""
    assert count_jobs(controller) == before
    later = controller.ok("submit", "--spec", str(spec), "--request-key", "m1-flag", "--json", binary=old)["data"]
    assert count_jobs(controller) == before + 1
    OP.wait_verdict(controller, later["job_id"], 0)
    out["old_context_ref_flag"] = {"exit": 2, "stdout": "", "later_same_key": "new admission"}
    run.stop(controller)
    recorded = context_rows(root, work)
    owners = sorted((bytes.fromhex(row[0][2:]).decode(), bytes.fromhex(row[1][2:]).decode()) for row in recorded)
    assert owners == sorted([("job", ref_job), ("lock", ref_lock["request_id"])]), owners
    out["context_ref_rows"] = owners
    return out


def leg_m2(run: Run) -> dict:
    """v0.1.2 CLI -> v0.1.1 controller."""
    root, home, work = run.place("m2")
    controller = run.start(run.old, root, home)
    new, out = run.new, {}
    OP.register_local(controller, run.old_package, work, "pkg-local")
    OP.register_lock(controller, run.old_package, work, "pkg-review")
    ambient = {"AQUARIUM_CONTEXT": json.dumps({"v": 1, "refs": [REF]})}
    spec = OP.localized_job(run.package, work, "m2-plain", "pkg-local")
    job = controller.ok("submit", "--spec", str(spec), "--request-key", "m2-plain", "--json", binary=new)["data"]["job_id"]
    OP.wait_verdict(controller, job, 0)
    ran = controller.cli("run", "--spec", str(OP.localized_job(run.package, work, "m2-run", "pkg-local")),
                         "--request-key", "m2-run", binary=new)
    assert ran.returncode == 0 and ran.stderr == "", (ran.returncode, ran.stderr)
    grant = controller.ok("lock", "acquire", "pkg-review", "--request-key", "m2-lock", "--holder", "t051", "--json",
                          binary=new)["data"]["current"]
    controller.ok("lock", "release", grant["grant_id"], "--json", binary=new)
    out["no_refs"] = "submit, run (text) and lock acquire exit 0"

    refusal = UNSUPPORTED + "attribution/v1.\n"
    flagged = {}
    for name, args in (("submit", ["submit", "--spec", str(spec), "--request-key", "m2-flag", "--context-ref", REF, "--json"]),
                       ("run", ["run", "--spec", str(spec), "--request-key", "m2-flag-run", "--context-ref", REF]),
                       ("lock_acquire", ["lock", "acquire", "pkg-review", "--request-key", "m2-flag-lock", "--holder", "t051",
                                         "--context-ref", REF, "--json"])):
        before = (count_jobs(controller), lock_keys(controller, "pkg-review"))
        result = controller.cli(*args, binary=new)
        assert (result.returncode, result.stdout, result.stderr) == (2, "", refusal), (name, result)
        assert (count_jobs(controller), lock_keys(controller, "pkg-review")) == before
        flagged[name] = {"exit": 2, "stdout": "", "stderr": refusal.strip()}
    before = count_jobs(controller)
    later = controller.ok("submit", "--spec", str(spec), "--request-key", "m2-flag", "--json", binary=new)["data"]
    assert count_jobs(controller) == before + 1 and later["job_id"] != job
    OP.wait_verdict(controller, later["job_id"], 0)
    flagged["later_same_key"] = "new admission"
    out["context_ref_flag"] = flagged

    ambient_lines = {}
    for name, args in (("submit", ["submit", "--spec", str(OP.localized_job(run.package, work, "m2-ambient", "pkg-local")),
                                   "--request-key", "m2-ambient", "--json"]),
                       ("run", ["run", "--spec", str(OP.localized_job(run.package, work, "m2-ambient-run", "pkg-local")),
                                "--request-key", "m2-ambient-run"]),
                       ("lock_acquire", ["lock", "acquire", "pkg-review", "--request-key", "m2-ambient-lock",
                                         "--holder", "t051", "--json"])):
        result = controller.cli(*args, binary=new, extra=ambient)
        assert result.returncode == 0 and len(result.stderr.splitlines()) == 1, (name, result.returncode, result.stderr)
        ambient_lines[name] = result.stderr.strip()
        if name == "submit":
            OP.wait_verdict(controller, json.loads(result.stdout)["data"]["job_id"], 0)
        if name == "lock_acquire":
            controller.ok("lock", "release", json.loads(result.stdout)["data"]["current"]["grant_id"], "--json", binary=new)
    out["ambient_only"] = ambient_lines

    opt_in = {}
    for name, args in (("inspect_attribution", ["inspect", job, "--attribution", "--json"]),
                       ("jobs_active", ["jobs", "list", "--active", "--json"]),
                       ("locks_active", ["locks", "list", "--active", "--json"]),
                       ("changes_wait", ["changes", "wait", "--after", "none", "--json"])):
        result = controller.cli(*args, binary=new)
        assert result.returncode == 2 and result.stdout == "" and result.stderr.startswith(UNSUPPORTED), (name, result)
        opt_in[name] = result.stderr.strip()
    out["opt_in_refusals"] = opt_in

    raw = {}
    status, _, body = controller.raw("/v1/jobs?attribution=1")
    assert status == 400 and json.loads(body)["error"]["code"] == "INVALID_REQUEST"
    raw["jobs?attribution=1"] = [status, "INVALID_REQUEST"]
    status, _, body = controller.raw("/v1/locks?active=1")
    assert status == 400
    raw["locks?active=1"] = [status, json.loads(body)["error"]["code"]]
    status, _, body = controller.raw(f"/v1/jobs/{job}?attribution=1")
    data = json.loads(body)["data"]
    assert status == 200 and "context_refs" not in data and "suite" not in data, (status, sorted(data))
    raw["jobs/{id}?attribution=1"] = [status, "legacy shape"]
    for path in ("/v1/changes/wait?after=none", "/aquarium/v1/describe"):
        status, content_type, body = controller.raw(path)
        assert status == 404 and content_type.startswith("text/plain") and not body.startswith(b"{"), (path, status, body)
        raw[path] = [status, content_type, body.decode().strip()]
    out["raw_socket"] = raw
    run.stop(controller)
    assert "managed_context_refs" not in dump(root, work)["tables"]
    return out


def leg_m3(run: Run) -> dict:
    """v0.1.2 with v0.1.2: observer_package.run on one foreground controller."""
    root, home, work = run.place("m3")
    controller = run.start(run.new, root, home)
    evidence = OP.run(run.new, run.package, work, controller=controller)
    run.stop(controller)
    return evidence


def leg_r4(run: Run) -> dict:
    """The v0.1.1 closed lock decoders against v0.1.2 lock replies and pages."""
    root, home, work = run.place("r4")
    controller = run.start(run.new, root, home)
    OP.register_lock(controller, run.package, work, "review")
    replies = {}

    def reply(name, *args, expected=0):
        data = controller.ok(*args, "--json", expected=expected)["data"]
        assert not strict_issues(data, "LockReply"), (name, strict_issues(data, "LockReply"))
        replies[name] = "strict"
        return data["current"]

    granted = reply("acquire", "lock", "acquire", "review", "--request-key", "r4-a", "--holder", "t051", "--context-ref", REF)
    plain = reply("acquire_plain", "lock", "acquire", "review", "--request-key", "r4-b", "--holder", "t051")
    queued = reply("acquire_queued", "lock", "acquire", "review", "--request-key", "r4-c", "--holder", "t051",
                   "--context-ref", REF)
    reply("wait", "lock", "wait", granted["request_id"], "--timeout", "1s")
    reply("renew", "lock", "renew", granted["grant_id"])
    page = controller.ok("locks", "list", "--lock", "review", "--json")["data"]
    assert not strict_issues(page, "LockList") and len(page["requests"]) == 3
    attributed = controller.ok("locks", "list", "--lock", "review", "--attribution", "--json")["data"]
    negative = strict_issues(attributed, "LockList")
    with_refs = sorted(row["request_key"] for row in attributed["requests"] if "context_refs" in row)
    assert negative and all(issue.endswith(".context_refs") for issue in negative) and with_refs == ["r4-a", "r4-c"]
    reply("cancel", "lock", "cancel", queued["request_id"])
    reply("release", "lock", "release", granted["grant_id"])
    claimed = reply("wait_claim", "lock", "wait", plain["request_id"], "--timeout", "5s")
    assert claimed["state"] == "granted"
    reply("release_plain", "lock", "release", claimed["grant_id"])
    run.stop(controller)
    return {"replies": replies, "mixed_page": "strict", "attribution_page_negative": negative,
            "open_decoding_refs_on": with_refs, "keysets": "V011_LOCK_KEYSETS (generated from cc50d76)"}


def outputs(controller, binary, jobs: list[str], export_base: Path) -> dict:
    """Unopted read outputs: inspect, events, logs and export inventories (manifest.json excluded)."""
    export_base.mkdir(mode=0o700)
    found = {}
    for job in jobs:
        row = {}
        for name, args in (("inspect", ["inspect", job, "--json"]), ("events", ["events", job, "--json"]),
                           ("logs", ["logs", job, "--json"])):
            result = controller.cli(*args, binary=binary)
            row[name] = [result.returncode, result.stdout]
        destination = export_base / job
        result = controller.cli("export", job, "--to", str(destination), "--json", binary=binary)
        row["export"] = [result.returncode, tree_inventory(destination) if result.returncode == 0 else result.stdout]
        found[job] = row
    listed = controller.cli("jobs", "list", "--limit", "100", "--json", binary=binary)
    found["jobs_list"] = [listed.returncode, listed.stdout]
    return found


def leg_migration(run: Run) -> dict:
    """A v0.1.1 home: populate, snapshot, control start, upgrade to 14, then the v0.1.1 refusal."""
    root, home, work = run.place("mig")
    old, new, out = run.old, run.new, {}
    controller = run.start(old, root, home)
    OP.register_local(controller, run.old_package, work, "pkg-local")
    OP.register_lock(controller, run.old_package, work, "pkg-review")
    pass_spec = OP.localized_job(run.old_package, work, "mig-pass", "pkg-local")
    passed = controller.ok("submit", "--spec", str(pass_spec), "--request-key", "mig-pass", "--json")["data"]["job_id"]
    assert OP.wait_verdict(controller, passed, 0)["final_verdict"] == "PASS"
    fail_spec = OP.localized_job(run.old_package, work, "mig-fail", "pkg-local", argv=[
        "/bin/sh", "-c", "mkdir -p ../results; printf failure > ../results/out.txt; exit 7"])
    failed = controller.ok("submit", "--spec", str(fail_spec), "--request-key", "mig-fail", "--json")["data"]["job_id"]
    assert OP.wait_verdict(controller, failed, 1)["final_verdict"] == "FAIL"
    manual = OP.manual_unobserved(controller, run.old_package, work, "mig-manual", "pkg-local")
    purge_spec = OP.localized_job(run.old_package, work, "mig-purge", "pkg-local")
    purged = controller.ok("submit", "--spec", str(purge_spec), "--request-key", "mig-purge", "--json")["data"]["job_id"]
    OP.wait_verdict(controller, purged, 0)
    revision = controller.ok("inspect", purged, "--json")["data"]["receipt"]["job_revision"]
    controller.ok("purge", purged, "--expected-revision", str(revision), "--json")
    held = controller.ok("lock", "acquire", "pkg-review", "--request-key", "mig-lock-a", "--holder", "t051", "--json")["data"]["current"]
    waiting = controller.ok("lock", "acquire", "pkg-review", "--request-key", "mig-lock-b", "--holder", "t051", "--json")["data"]["current"]
    controller.ok("lock", "cancel", waiting["request_id"], "--json")
    controller.ok("lock", "release", held["grant_id"], "--json")
    replay_job = controller.ok("submit", "--spec", str(pass_spec), "--request-key", "mig-pass", "--json")["data"]
    replay_lock = controller.cli("lock", "acquire", "pkg-review", "--request-key", "mig-lock-a", "--holder", "t051", "--json")
    assert replay_lock.returncode == 4
    replay_lock = json.loads(replay_lock.stdout)["data"]
    run.stop(controller)
    jobs = [passed, failed, manual, purged]
    s0 = dump(root, work)
    assert "managed_context_refs" not in s0["tables"] and s0["user_version"] == 13
    out["populated"] = {"pass": passed, "fail": failed, "manual_incomplete": manual, "purged": purged,
                        "locks": {"released": held["request_id"], "cancelled": waiting["request_id"]},
                        "user_version": 13}

    # Control: a plain v0.1.1 restart on the same root classifies the normal startup delta. It runs in place
    # because installation identity is bound to the root path and log identities to the files.
    controller = run.start(old, root, home)
    control_outputs = outputs(controller, old, jobs, work / "export-old")
    run.stop(controller)
    control = dump(root, work)
    control_delta = changed_tables(s0, control)
    for table in IDENTITY_TABLES:
        assert control["tables"][table] == s0["tables"][table], f"v0.1.1 startup changed {table}"
    out["control_delta"] = control_delta

    controller = run.start(new, root, home)
    upgraded_outputs = outputs(controller, new, jobs, work / "export-new")
    differences = sorted(f"{job}.{name}" for job in control_outputs if job != "jobs_list"
                         for name in control_outputs[job] if control_outputs[job][name] != upgraded_outputs[job][name])
    if control_outputs["jobs_list"] != upgraded_outputs["jobs_list"]:
        differences.append("jobs_list")
    assert not differences, differences
    suites = {}
    for job in jobs:
        data = controller.ok("inspect", job, "--attribution", "--json")["data"]
        assert "context_refs" not in data and data.get("suite"), (job, data)
        suites[job] = data["suite"]
    lock_rows = controller.ok("locks", "list", "--lock", "pkg-review", "--attribution", "--json")["data"]["requests"]
    assert all("context_refs" not in row for row in lock_rows)
    replayed_job = controller.ok("submit", "--spec", str(pass_spec), "--request-key", "mig-pass",
                                 "--context-ref", REF, "--json")["data"]
    assert replayed_job == replay_job, (replayed_job, replay_job)
    replayed_lock = controller.cli("lock", "acquire", "pkg-review", "--request-key", "mig-lock-a", "--holder", "t051",
                                   "--context-ref", REF, "--json")
    assert replayed_lock.returncode == 4 and json.loads(replayed_lock.stdout)["data"] == replay_lock
    run.stop(controller)
    s1 = dump(root, work)
    assert s1["user_version"] == 14
    assert [14, "s:" + b"context-refs-v14".hex()] in s1["tables"]["schema_migrations"]
    assert s1["tables"]["managed_context_refs"] == []
    added = {(row[0], row[1]) for row in s1["schema"]} - {(row[0], row[1]) for row in control["schema"]}
    removed = {(row[0], row[1]) for row in control["schema"]} - {(row[0], row[1]) for row in s1["schema"]}
    assert added == SCHEMA14_OBJECTS and not removed, (added, removed)
    for table in IDENTITY_TABLES:
        assert s1["tables"][table] == s0["tables"][table], f"upgrade changed {table}"
    assert all(row in s1["tables"]["managed_events"] for row in s0["tables"]["managed_events"])
    assert all(row in s1["tables"]["schema_migrations"] for row in s0["tables"]["schema_migrations"])
    upgrade_delta = changed_tables(control, s1)
    unexplained = sorted(set(upgrade_delta) - set(control_delta) - {"schema_migrations", "managed_context_refs"})
    assert not unexplained, unexplained
    out["upgrade"] = {"user_version": 14, "migration_row": "context-refs-v14", "schema_objects_added": sorted(map(list, added)),
                      "managed_context_refs_rows": 0, "identity_tables_byte_identical": list(IDENTITY_TABLES),
                      "pre_existing_events_kept": len(s0["tables"]["managed_events"]),
                      "unopted_outputs_identical": sorted(control_outputs), "attribution_suites": suites,
                      "replays_with_refs": "original envelopes; no refs row", "delta_after_control": upgrade_delta}

    d0 = s1
    refused = subprocess.Popen([str(old), "daemon", "run", "--backend", "local", "--root", str(root)],
                               env={"PATH": "/usr/bin:/bin", "HOME": str(home), "LANG": "C", "HAEPARI_HOME": str(root)},
                               stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    try:
        output, _ = refused.communicate(timeout=30)
    except subprocess.TimeoutExpired:
        refused.kill()
        refused.communicate()
        raise AssertionError("v0.1.1 did not refuse the schema-14 store")
    assert refused.returncode != 0 and not (root / "control.sock").exists(), (refused.returncode, output)
    d1 = dump(root, work)
    assert d1 == d0, "the v0.1.1 refusal changed the store"
    out["refusal"] = {"exit": refused.returncode, "output": output.strip()[-400:], "dump_unchanged": True}
    return out


SHIM = """#!/bin/sh
log="{log}/$$"
/bin/mkdir "$log" || exit 70
printf '%s\\n' "$@" > "$log/argv"
if [ "${{AQUARIUM_CONTEXT+x}}" = x ]; then printf '%s' "$AQUARIUM_CONTEXT" > "$log/context"; fi
"{real}" "$@" 2> "$log/stderr"
status=$?
/bin/cat "$log/stderr" >&2
exit $status
"""


def shim(work: Path, name: str, real: Path) -> tuple[Path, Path]:
    log = work / f"shim-{name}"
    log.mkdir(mode=0o700)
    path = work / f"haepari-shim-{name}"
    path.write_text(SHIM.format(log=log, real=real))
    path.chmod(0o700)
    return path, log


def shim_calls(log: Path) -> dict:
    calls = {}
    for entry in log.iterdir():
        argv = (entry / "argv").read_text().splitlines()
        context = (entry / "context").read_bytes() if (entry / "context").exists() else None
        calls.setdefault(argv[0], []).append({"argv": argv, "context": context,
                                              "stderr": (entry / "stderr").read_text()})
    return calls


def host_run(controller, project: Path, shim_path: Path, run_dir: Path, path_value: str, inherited: str | None):
    env = {"PATH": path_value, "HOME": str(controller.home), "LANG": "C", "HAEPARI_HOME": str(controller.root)}
    if inherited is not None:
        env["AQUARIUM_CONTEXT"] = inherited
    result = subprocess.run([sys.executable, str(project / "host.py"), "--haepari", str(shim_path),
                             "--resource", "project-local", "--run-dir", str(run_dir)],
                            env=env, capture_output=True, text=True, timeout=120, check=False)
    assert result.returncode == 0, (result.returncode, result.stdout[-2048:], result.stderr[-2048:])
    record = json.loads((run_dir / "run.json").read_text())
    return result, [item["job_id"] for item in record["jobs"]]


def leg_wrapper(run: Run) -> dict:
    """V79: the reference project's carrier across CLI and controller versions."""
    assert run.args.project_source is not None, "--project-source is required by the wrapper leg"
    base = run.top / "wrap"
    base.mkdir(mode=0o700)
    project = base / "Proj"
    shutil.copytree(run.args.project_source, project, symlinks=True)
    git = subprocess.run(["/usr/bin/git", "init", "--template=", "-q", str(project)], capture_output=True, text=True,
                         env={"PATH": "/usr/bin:/bin", "HOME": str(base), "LANG": "C"}, timeout=30, check=False)
    assert git.returncode == 0, git.stderr
    expected = "aq:git:repo:" + hashlib.sha256(os.fsencode(libc_realpath(str(project / ".git")))).hexdigest()
    inherited = json.dumps({"v": 1, "refs": ["aq:t051:job:inherited"]}, separators=(",", ":"))
    out = {"expected_ref": expected}

    def resource(controller, work):
        document = {"schema": "haepari.resource/v1", "id": "project-local", "kind": "local", "execution_mode": "managed",
                    "capacity": 1, "revision": 1, "adapter": {"qualification_reference": "t051-project"},
                    "cleanup": {"policy_reference": "owned-workspace"}}
        path = work / "project-resource.json"
        path.write_text(json.dumps(document))
        controller.ok("resource", "register", "--file", str(path), "--json")

    root, home, work = run.place("wold")
    old_controller = run.start(run.old, root, home)
    resource(old_controller, work)
    for case, binary, lines in (("W1", run.old, 0), ("W2", run.new, 1)):
        shim_path, log = shim(work, case, binary)
        result, jobs = host_run(old_controller, project, shim_path, work / f"run-{case}", "/usr/bin:/bin", None)
        submit = shim_calls(log)["submit"]
        assert len(submit) == 1 and submit[0]["context"] == json.dumps({"v": 1, "refs": [expected]}, separators=(",", ":")).encode()
        assert len(submit[0]["stderr"].splitlines()) == lines, (case, submit[0]["stderr"])
        assert all(call["stderr"] == "" for name, calls in shim_calls(log).items() if name != "submit" for call in calls)
        out[case] = {"aggregate": "PASS", "jobs": jobs, "exported_carrier": submit[0]["context"].decode(),
                     "cli_stderr_lines": lines, "recorded": "none (v0.1.1 store)"}
    run.stop(old_controller)
    assert "managed_context_refs" not in dump(root, work)["tables"]

    root, home, work = run.place("wnew")
    controller = run.start(run.new, root, home)
    resource(controller, work)

    def attributed(jobs):
        return [controller.ok("inspect", job, "--attribution", "--json")["data"].get("context_refs") for job in jobs]

    shim_path, log = shim(work, "W3", run.new)
    _, jobs = host_run(controller, project, shim_path, work / "run-W3", "/usr/bin:/bin", None)
    assert attributed(jobs) == [[expected]] and all(call["stderr"] == "" for calls in shim_calls(log).values() for call in calls)
    out["W3"] = {"aggregate": "PASS", "jobs": jobs, "context_refs": [expected], "cli_stderr_lines": 0}

    w4 = {}
    for label, value in (("unset", None), ("set", inherited)):
        shim_path, log = shim(work, f"W4-{label}", run.new)
        _, jobs = host_run(controller, project, shim_path, work / f"run-W4-{label}", "/bin", value)
        submit = shim_calls(log)["submit"]
        assert len(submit) == 1 and submit[0]["context"] == (None if value is None else value.encode()), submit
        w4[label] = {"aggregate": "PASS", "jobs": jobs, "submit_context": None if value is None else value}
    out["W4"] = w4

    w5 = {}
    variant = Path(str(project.parent) + "/proj")
    assert variant.exists(), "the scratch volume is not case-insensitive"
    linked = Path("/tmp") / project.relative_to("/private/tmp")
    assert linked.exists() and str(linked).startswith("/tmp/")
    for label, path in (("symlinked_parent", linked), ("case_variant", variant)):
        shim_path, log = shim(work, f"W5-{label}", run.new)
        _, jobs = host_run(controller, path, shim_path, work / f"run-W5-{label}", "/usr/bin:/bin", None)
        assert attributed(jobs) == [[expected]], (label, attributed(jobs))
        w5[label] = {"invoked_as": str(path / "host.py"), "context_refs": [expected]}
    out["W5"] = w5
    run.stop(controller)
    return out


def leg_fault(run: Run) -> dict:
    """K5-4: an unreadable stored result after restart."""
    root, home, work = run.place("fault")
    controller = run.start(run.new, root, home)
    OP.register_local(controller, run.package, work, "pkg-local")
    spec = OP.localized_job(run.package, work, "fault-job", "pkg-local")
    job = controller.ok("submit", "--spec", str(spec), "--request-key", "fault-job", "--json")["data"]["job_id"]
    OP.wait_verdict(controller, job, 0)
    run.stop(controller)
    update = subprocess.run(["/usr/bin/sqlite3", str(root / "state.sqlite"),
                             f"UPDATE managed_jobs SET result_json=CAST('{{' AS BLOB) WHERE id='{job}'"],
                            capture_output=True, text=True, timeout=30, check=False)
    assert update.returncode == 0, update.stderr
    controller = run.start(run.new, root, home)
    out = {"job": job}
    for path in ("/v1/jobs", f"/v1/jobs/{job}"):
        status, _, body = controller.raw(path)
        error = json.loads(body)["error"]
        assert (status, error["code"], error["retry"]) == (503, "STORAGE_UNAVAILABLE", "reconcile"), (path, status, body)
        out[path.replace(job, "{id}")] = [status, error["code"], error["retry"]]
    for path in ("/v1/changes/wait?after=none", "/aquarium/v1/describe"):
        status, _, _ = controller.raw(path)
        assert status == 200, (path, status)
        out[path] = status
    status, _, body = controller.raw(f"/v1/jobs/{job}/events")
    out["events_recorded_not_asserted"] = [status, body[:300].decode(errors="replace")]
    cli = controller.cli("inspect", job, "--json")
    out["cli_inspect_exit"] = cli.returncode
    run.stop(controller)
    return out


def main() -> None:
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--generate-keysets", type=Path, help="print the closed key sets of a locks.go and exit")
    parser.add_argument("--archive", type=Path)
    parser.add_argument("--predecessor-archive", type=Path)
    parser.add_argument("--project-source", type=Path, help="exported candidate examples/project-test (wrapper leg)")
    parser.add_argument("--evidence-root", type=Path)
    parser.add_argument("--source-identity", default="", help="recorded in the K5-2 capture meta.json")
    parser.add_argument("--legs", default=",".join(LEGS))
    args = parser.parse_args()
    if args.generate_keysets is not None:
        print(json.dumps(generate_keysets(args.generate_keysets.read_text()), indent=1, sort_keys=True))
        return
    if args.archive is None or args.evidence_root is None:
        parser.error("--archive and --evidence-root are required")
    legs = [leg for leg in args.legs.split(",") if leg]
    unknown = sorted(set(legs) - set(LEGS))
    if unknown:
        parser.error(f"unknown legs: {unknown}")
    if PREDECESSOR_LEGS & set(legs) and args.predecessor_archive is None:
        parser.error("--predecessor-archive is required by m1, m2, migration and wrapper")
    args.evidence_root.mkdir(mode=0o700)
    evidence_root = args.evidence_root.resolve()
    drivers = {name: hashlib.sha256((HERE / name).read_bytes()).hexdigest()
               for name in ("compat_package.py", "observer_package.py")}
    (evidence_root / "drivers.json").write_text(json.dumps({"drivers": drivers, "argv": sys.argv, "legs": legs,
                                                            "python": sys.executable}, indent=2))
    top = OP.private_dir("t051c.")
    print(json.dumps({"scratch": str(top), "legs": legs}), file=sys.stderr, flush=True)
    evidence, completed, run = {"legs": {}}, False, None
    try:
        run = Run(args, top)
        evidence["package"] = {"archive": str(args.archive), "binary_sha256": OP.sha(run.new.read_bytes())}
        if run.old is not None:
            evidence["predecessor"] = {"archive": str(args.predecessor_archive), "binary_sha256": OP.sha(run.old.read_bytes())}
        for leg in legs:
            started = time.monotonic()
            if leg == "capture":
                identity = {"identity": args.source_identity, "archive_sha256": OP.sha(args.archive.read_bytes())}
                result = OP.capture(run.new, evidence_root / "k5-2", identity)
            else:
                result = globals()["leg_" + leg](run)
            evidence["legs"][leg] = {"result": result, "seconds": round(time.monotonic() - started, 1)}
            print(json.dumps({"leg": leg, "ok": True, "seconds": evidence["legs"][leg]["seconds"]}), file=sys.stderr, flush=True)
        completed = True
    finally:
        for controller in list(run.controllers if run else []):
            controller.stop()
        (evidence_root / "commands.jsonl").write_text("".join(json.dumps(item) + "\n" for item in OP.RECORD))
        evidence["completed"] = completed
        (evidence_root / "evidence.json").write_text(json.dumps(evidence, indent=2, default=str))
        if completed:
            shutil.rmtree(top)
        else:
            print(json.dumps({"preserved_scratch": str(top)}), file=sys.stderr, flush=True)
    print(json.dumps({"ok": True, "evidence": str(evidence_root / "evidence.json")}))


if __name__ == "__main__":
    main()
