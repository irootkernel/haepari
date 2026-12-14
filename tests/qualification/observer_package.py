"""Explicit observer qualification on a packaged foreground controller; never run by the common gate.

Imported by ``compat_package.py``. Every controller here is a foreground
``daemon run --backend local`` started with ``env -i``-style environments on a
short owner-private root under ``/private/tmp``. Nothing installs a service,
calls ``launchctl`` or touches a VM.

``run(...)`` covers the observer flows (explicit and ambient refs, first-writer
replay, opt-in reads, ``changes wait``, same-UID hello, the client-header audit
and its marker isolation), the profile routes compared with the archive's
``observer/`` files and the observer.md pins, the native package smoke that the
installed-service flow used to cover, and the daemon-environment isolation case.
``capture(...)`` saves the exact Describe and operations bodies from a dedicated
controller at the fixed root ``/private/tmp/t051-k5`` (K5-2).
"""

from datetime import datetime
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import shutil
import socket
import stat
import struct
import subprocess
import tarfile
import tempfile
import time

SOURCE_ROOT = Path(__file__).resolve().parents[2]
CAPTURE_ROOT = Path("/private/tmp/t051-k5")
PROTOCOL_HEADERS = {"X-Haepari-Protocol": "managed-execution/v1", "X-Haepari-Protocol-Min": "1",
                    "X-Haepari-Protocol-Max": "1"}
CAPABILITIES = ["managed-execution/v1", "durable-observation/v1", "advisory-lock/v1", "managed-recovery/v1",
                "artifact-delivery/v1", "evidence-retention/v1", "job-evidence-recovery/v1",
                "persistent-guest-identity/v1", "attribution/v1", "observer-reads/v1",
                "controller-observation/v1", "observer-profile/v1"]
SCRUBBED = ("AQUARIUM_CONTEXT", "HAEPARI_LOCK_GRANT", "HAEPARI_PARENT_CONTEXT")
EXPLICIT = "aq:t051:job:explicit"
RECORD: list[dict] = []
AMBIENT = "aq:t051:job:ambient"


def sha(data: bytes) -> str:
    return "sha256:" + hashlib.sha256(data).hexdigest()


def tree_digest(root: Path, names: list[str]) -> str:
    """Independent haepari-tree-sha256/v1 over the selected files."""
    digest = hashlib.sha256(b"haepari-tree-sha256/v1\0")
    for name in sorted(names, key=lambda value: value.encode("utf-8")):
        data = (root / name).read_bytes()
        encoded = name.encode("utf-8")
        executable = bool((root / name).stat().st_mode & 0o111)
        digest.update(struct.pack(">Q", len(encoded)) + encoded + bytes([executable]))
        digest.update(struct.pack(">Q", len(data)) + hashlib.sha256(data).digest())
    return digest.hexdigest()


def observer_pins(source_root: Path = SOURCE_ROOT) -> dict[str, str]:
    text = (source_root / "docs/contracts/observer.md").read_text()
    found = dict(re.findall(r"^\| `([a-z.-]+\.json)` \| `(sha256:[0-9a-f]{64})` \|$", text, re.M))
    assert set(found) == {"haepari-observer.schema.json", "operations.json"}, found
    return found


def private_dir(prefix: str) -> Path:
    path = Path(tempfile.mkdtemp(prefix=prefix, dir="/private/tmp"))
    assert os.path.realpath(path) == str(path) and stat.S_IMODE(path.lstat().st_mode) == 0o700
    return path


def extract(archive: Path, destination: Path) -> Path:
    """Verify the sidecar, extract outside the checkout and run the packaged tree verifier."""
    sidecar = archive.with_name(archive.name + ".sha256")
    expected = sidecar.read_text().split()[0]
    assert hashlib.sha256(archive.read_bytes()).hexdigest() == expected, "archive digest mismatch"
    destination.mkdir(mode=0o700)
    with tarfile.open(archive) as handle:
        names = sorted({member.name.split("/")[0] for member in handle.getmembers()})
        assert len(names) == 1, names
        handle.extractall(destination, filter="data")
    package = destination / names[0]
    verified = subprocess.run(["/usr/bin/python3", "-I", str(package / "verify_tree.py"), str(package)],
                              capture_output=True, text=True, timeout=120, check=False)
    assert verified.returncode == 0, (verified.stdout, verified.stderr)
    assert not str(package).startswith(str(SOURCE_ROOT) + "/")
    return package


class Controller:
    """One foreground controller on its own private root, stopped only by its own pid."""

    def __init__(self, binary: Path, root: Path, home: Path, extra_env: dict | None = None, log: Path | None = None):
        self.binary, self.root, self.home = binary, root, home
        self.env = {"PATH": "/usr/bin:/bin", "HOME": str(home), "LANG": "C", "HAEPARI_HOME": str(root)}
        assert len(os.fsencode(root / "control.sock")) <= 103
        daemon_env = dict(self.env, **(extra_env or {}))
        self.log = log or (home / "daemon.log")
        with self.log.open("ab") as stream:
            self.process = subprocess.Popen([str(binary), "daemon", "run", "--backend", "local", "--root", str(root)],
                                            env=daemon_env, stdin=subprocess.DEVNULL, stdout=stream,
                                            stderr=subprocess.STDOUT)
        self.argv = [str(binary), "daemon", "run", "--backend", "local", "--root", str(root)]
        deadline = time.monotonic() + 15
        while time.monotonic() < deadline:
            if self.process.poll() is not None:
                raise AssertionError(f"controller exited during startup: {self.log.read_text()[-2048:]}")
            probe = self.cli("inspect", "readiness-probe", "--json")
            if '"NOT_FOUND"' in probe.stdout or '"STORAGE_UNAVAILABLE"' in probe.stdout:
                return
            time.sleep(0.05)
        self.stop()
        raise AssertionError(f"controller readiness timed out: {self.log.read_text()[-2048:]}")

    def cli(self, *args, binary: Path | None = None, extra: dict | None = None, timeout: int = 60):
        argv = [str(binary or self.binary), *args]
        started = time.monotonic()
        result = subprocess.run(argv, env=dict(self.env, **(extra or {})),
                                capture_output=True, text=True, timeout=timeout, check=False)
        if args[:2] != ("inspect", "readiness-probe"):
            RECORD.append({"argv": argv, "root": str(self.root), "extra_env": sorted(extra or {}),
                           "returncode": result.returncode, "seconds": round(time.monotonic() - started, 3),
                           "stderr": result.stderr[:512]})
        return result

    def ok(self, *args, expected: int = 0, **kwargs) -> dict:
        result = self.cli(*args, **kwargs)
        assert result.returncode == expected, (args, result.returncode, result.stdout[:2048], result.stderr[:2048])
        return json.loads(result.stdout)

    def raw(self, path: str, headers: dict | None = None, method: str = "GET", body: bytes | None = None):
        connection = _UnixConnection(str(self.root / "control.sock"))
        try:
            connection.request(method, path, body=body, headers=dict(PROTOCOL_HEADERS, **(headers or {})))
            response = connection.getresponse()
            return response.status, response.getheader("Content-Type", ""), response.read()
        finally:
            connection.close()

    def stop(self) -> int:
        if self.process.poll() is None:
            self.process.terminate()
            try:
                self.process.wait(timeout=30)
            except subprocess.TimeoutExpired:
                self.process.kill()
                self.process.wait(timeout=10)
        assert not (self.root / "control.sock").exists(), "controller socket remains after stop"
        return self.process.returncode


class _UnixConnection(http.client.HTTPConnection):
    def __init__(self, path: str):
        super().__init__("localhost", timeout=30)
        self.unix_path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(30)
        self.sock.connect(self.unix_path)


def localized_job(package: Path, work: Path, name: str, resource: str, *, mode: str = "auto",
                  argv: list[str] | None = None, run_seconds: int = 20, suite: str | None = None,
                  marker: str = "ready") -> Path:
    """Localize a packaged example Job to a fresh bundle under work."""
    example = json.loads((package / "examples" / f"job-local-{mode}.json").read_text())
    bundle = work / ("bundle-" + name)
    (bundle / "source").mkdir(parents=True)
    (bundle / "source/input.txt").write_text(marker + "\n")
    selected = ["source/input.txt"]
    if mode == "manual":
        (bundle / "source/scenarios.md").write_text("# install-check\n\nObserve the declared output.\n")
        selected.append("source/scenarios.md")
    example["resource_id"] = resource
    example["input"] = {"root": str(bundle), "selected_files": selected, "inventory_digest": tree_digest(bundle, selected)}
    if suite is not None:
        example["suite"] = suite
    if argv is not None:
        example["workload"]["argv"] = argv
    if mode == "auto":
        example["deadlines"]["run_seconds"] = run_seconds
    path = work / f"{name}.json"
    path.write_text(json.dumps(example))
    return path


def register_local(controller: Controller, package: Path, work: Path, resource: str = "pkg-local") -> None:
    document = json.loads((package / "examples/resource-local.json").read_text())
    document["id"] = resource
    path = work / f"resource-{resource}.json"
    path.write_text(json.dumps(document))
    controller.ok("resource", "register", "--file", str(path), "--json")


def register_lock(controller: Controller, package: Path, work: Path, lock: str = "pkg-review") -> None:
    document = json.loads((package / "examples/resource-lock.json").read_text())
    document["id"] = lock
    path = work / f"resource-{lock}.json"
    path.write_text(json.dumps(document))
    controller.ok("resource", "register", "--file", str(path), "--json")


def marker(controller: Controller) -> dict:
    return controller.ok("changes", "wait", "--after", "none", "--json")["data"]


def check_profile(controller: Controller, package: Path, binary_version: str) -> dict:
    """Profile routes over raw AF_UNIX against the archive copies and the observer.md pins."""
    pins = observer_pins()
    archived = {name: (package / "observer" / name).read_bytes() for name in pins}
    status, _, operations = controller.raw("/aquarium/v1/operations")
    assert status == 200 and operations == archived["operations.json"]
    assert sha(operations) == pins["operations.json"]
    status, _, body = controller.raw("/aquarium/v1/describe")
    assert status == 200
    describe = json.loads(body)
    contract = sha(archived["haepari-observer.schema.json"])
    assert contract == pins["haepari-observer.schema.json"]
    assert describe == {
        "schema": "aquarium.describe/v1", "tool": "haepari", "tool_version": binary_version,
        "instance_id": "local-" + hashlib.sha256(os.fsencode(controller.root)).hexdigest()[:16],
        "peer_check": "uid", "protocol_version": 1, "manifest": "/aquarium/v1/operations",
        "api": [{"base": "/v1", "contract": "json-schema-2020-12", "digest": contract, "envelope": "haepari.envelope/v1"}],
        "events": [{"mode": "wait", "scope": "tool", "operation": "changes.wait"},
                   {"mode": "ndjson", "scope": "resource", "path": "/v1/jobs/{id}/events"}],
        "required_headers": ["X-Haepari-Protocol-Min", "X-Haepari-Protocol-Max", "X-Haepari-Protocol"],
        "capabilities": CAPABILITIES, "content_origins": [],
    }, describe
    status, _, hello = controller.raw("/v1/hello")
    assert status == 200 and json.loads(hello)["data"]["installation_id"] == describe["instance_id"]
    return {"operations_sha256": sha(operations), "contract_digest": contract, "instance_id": describe["instance_id"],
            "peer_check": describe["peer_check"], "tool_version": describe["tool_version"]}


def check_audit(controller: Controller) -> dict:
    audit = controller.root / "client-audit.jsonl"
    before = marker(controller)
    status, _, _ = controller.raw("/aquarium/v1/describe", {"Aquarium-Client": "t051-package"})
    assert status == 200
    info = audit.lstat()
    assert stat.S_ISREG(info.st_mode) and stat.S_IMODE(info.st_mode) == 0o600 and info.st_nlink == 1
    line = json.loads(audit.read_text().splitlines()[-1])
    assert line["schema"] == "haepari.client-audit/v1" and line["operation"] == "describe" and line["status"] == 200
    assert marker(controller) == before, "an audited read advanced the change marker"
    return {"mode": "0600", "operation": line["operation"], "marker_unchanged": True}


def wait_verdict(controller: Controller, job: str, expected_exit: int, timeout: str = "30s") -> dict:
    result = controller.cli("wait", job, "--timeout", timeout, "--json", timeout=60)
    assert result.returncode == expected_exit, (job, result.returncode, result.stdout[:2048], result.stderr[:2048])
    return json.loads(result.stdout)["data"]


def observer_flows(controller: Controller, package: Path, work: Path) -> dict:
    """Refs, replay, opt-in reads and change marker on one controller with pkg-local and pkg-review."""
    out = {}
    start = marker(controller)
    token = f"{start['epoch']}:{start['generation']}"
    unchanged = controller.ok("changes", "wait", "--after", token, "--timeout", "1s", "--json")["data"]
    assert unchanged == start
    waiter = subprocess.Popen([str(controller.binary), "changes", "wait", "--after", token, "--timeout", "30s", "--json"],
                              env=controller.env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
    release = work / "observer-release"
    try:
        held = ["/bin/sh", "-c", f'while [ ! -f "{release}" ]; do /bin/sleep 0.05; done; mkdir -p ../results; cat input.txt > ../results/out.txt']
        first = localized_job(package, work, "observer-first", "pkg-local", argv=held, suite="observer-first")
        ambient = {"AQUARIUM_CONTEXT": json.dumps({"v": 1, "refs": [AMBIENT]})}
        submitted = controller.cli("submit", "--spec", str(first), "--request-key", "t051-observer-first",
                                   "--context-ref", EXPLICIT, "--json", extra=ambient)
        assert submitted.returncode == 0 and submitted.stderr == "", submitted.stderr
        receipt = json.loads(submitted.stdout)["data"]
        job = receipt["job_id"]
        woke, _ = waiter.communicate(timeout=20)
        assert waiter.returncode == 0
        woken = json.loads(woke)["data"]
        assert woken["epoch"] == start["epoch"] and woken["generation"] > start["generation"]
        for args in (["--context-ref", "aq:t051:job:other"], [], ["--context-ref", AMBIENT, "--context-ref", EXPLICIT]):
            replay = controller.ok("submit", "--spec", str(first), "--request-key", "t051-observer-first", *args, "--json")["data"]
            assert replay["job_id"] == job and replay["admission"] == receipt["admission"]
        inspected = controller.ok("inspect", job, "--attribution", "--json")["data"]
        assert inspected["context_refs"] == [EXPLICIT, AMBIENT] and inspected["suite"] == "observer-first"
        second = localized_job(package, work, "observer-second", "pkg-local", argv=held, suite="observer-second")
        plain = controller.ok("submit", "--spec", str(second), "--request-key", "t051-observer-second", "--json")["data"]["job_id"]
        active = {item["receipt"]["job_id"]: item for item in
                  controller.ok("jobs", "list", "--active", "--attribution", "--json")["data"]["jobs"]}
        assert set(active) == {job, plain}
        assert active[job]["context_refs"] == [EXPLICIT, AMBIENT] and "context_refs" not in active[plain]

        granted = controller.ok("lock", "acquire", "pkg-review", "--request-key", "t051-observer-lock-a", "--holder", "t051",
                                "--context-ref", EXPLICIT, "--json")["data"]["current"]
        ambient_lock = controller.cli("lock", "acquire", "pkg-review", "--request-key", "t051-observer-lock-b",
                                      "--holder", "t051", "--json", extra=ambient)
        assert ambient_lock.returncode == 0 and ambient_lock.stderr == ""
        queued = json.loads(ambient_lock.stdout)["data"]["current"]
        plain_lock = controller.ok("lock", "acquire", "pkg-review", "--request-key", "t051-observer-lock-c",
                                   "--holder", "t051", "--json")["data"]["current"]
        replayed = controller.ok("lock", "acquire", "pkg-review", "--request-key", "t051-observer-lock-a",
                                 "--holder", "t051", "--json")["data"]["current"]
        assert replayed["request_id"] == granted["request_id"]
        rows = {row["request_id"]: row for row in controller.ok(
            "locks", "list", "--lock", "pkg-review", "--active", "--attribution", "--json")["data"]["requests"]}
        assert rows[granted["request_id"]]["context_refs"] == [EXPLICIT]
        assert rows[queued["request_id"]]["context_refs"] == [AMBIENT]
        assert "context_refs" not in rows[plain_lock["request_id"]]
        for request in (queued, plain_lock):
            controller.ok("lock", "cancel", request["request_id"], "--json")
        controller.ok("lock", "release", granted["grant_id"], "--json")
    finally:
        release.write_bytes(b"")
        if waiter.poll() is None:
            waiter.kill()
            waiter.wait()
    for identifier in (job, plain):
        assert wait_verdict(controller, identifier, 0)["final_verdict"] == "PASS"
    out["refs"] = {"job": job, "recorded": [EXPLICIT, AMBIENT], "replays": "different, missing and reordered returned the original admission"}
    out["opt_in_reads"] = "jobs list --active --attribution and locks list --active --attribution on mixed pages"
    out["changes_wait"] = {"unchanged_timeout": True, "woken_by_commit": True}
    return out


def native_smoke(controller: Controller, package: Path, work: Path) -> dict:
    """The native flows the installed-service leg covered, on the foreground packaged controller."""
    out = {}
    auto = localized_job(package, work, "smoke-auto", "pkg-local")
    job = controller.ok("submit", "--spec", str(auto), "--request-key", "t051-smoke-auto", "--json")["data"]["job_id"]
    assert wait_verdict(controller, job, 0)["final_verdict"] == "PASS"
    replay = controller.ok("submit", "--spec", str(auto), "--request-key", "t051-smoke-auto", "--json")["data"]
    assert replay["job_id"] == job
    changed = localized_job(package, work, "smoke-changed", "pkg-local", marker="changed")
    conflict = controller.cli("submit", "--spec", str(changed), "--request-key", "t051-smoke-auto", "--json")
    assert conflict.returncode == 2 and json.loads(conflict.stdout)["error"]["code"] == "CONFLICT"
    out["submit_wait_replay_conflict"] = {"job": job, "verdict": "PASS", "replay": "same job", "changed_payload": "CONFLICT"}

    slow = localized_job(package, work, "smoke-slow", "pkg-local",
                         argv=["/bin/sh", "-c", "mkdir -p ../results; /bin/sleep 2; cat input.txt > ../results/out.txt"])
    slow_job = controller.ok("submit", "--spec", str(slow), "--request-key", "t051-smoke-slow", "--json")["data"]["job_id"]
    timed_out = controller.cli("wait", slow_job, "--timeout", "300ms", "--json")
    assert timed_out.returncode == 5 and json.loads(timed_out.stdout)["error"]["code"] == "WAIT_TIMEOUT"
    assert wait_verdict(controller, slow_job, 0)["final_verdict"] == "PASS"
    out["wait_timeout_reconnect"] = {"job": slow_job, "first_wait_exit": 5, "reconnect_verdict": "PASS"}

    availability = controller.ok("resource", "inspect", "pkg-local", "--json")["data"]["availability_revision"]
    paused = controller.ok("resource", "pause", "pkg-local", "--expected-revision", str(availability),
                           "--request-key", "t051-smoke-pause", "--json")["data"]
    queued_spec = localized_job(package, work, "smoke-queued", "pkg-local")
    queued = controller.ok("submit", "--spec", str(queued_spec), "--request-key", "t051-smoke-queued", "--json")["data"]
    assert queued["job_state"] == "queued", queued
    cancelled = controller.ok("cancel", queued["job_id"], "--expected-revision", str(queued["job_revision"]),
                              "--request-key", "t051-smoke-cancel", "--json")["data"]
    assert cancelled["receipt"]["lease_generation"] == 0 and cancelled["receipt"]["global_occupancy"] == 0
    controller.ok("resource", "resume", "pkg-local", "--expected-revision", str(paused["availability_revision"]),
                  "--request-key", "t051-smoke-resume", "--json")
    settled = wait_verdict(controller, queued["job_id"], 4)
    assert settled["final_verdict"] == "CANCELLED" and settled["cleanup_outcome"] == "not_needed"
    out["queued_cancel"] = {"job": queued["job_id"], "exit": 4, "cleanup_outcome": "not_needed"}

    manual_job = manual_unobserved(controller, package, work, "smoke-manual", "pkg-local")
    out["manual_unobserved"] = {"job": manual_job, "verdict": "INCOMPLETE", "exit": 3}

    grant = controller.ok("lock", "acquire", "pkg-review", "--request-key", "t051-smoke-lock", "--holder", "t051",
                          "--wait", "--json", timeout=30)["data"]["current"]
    assert grant["state"] == "granted"
    controller.ok("lock", "renew", grant["grant_id"], "--json")
    queued_key = "t051-smoke-lock-queued"
    waiting = controller.ok("lock", "acquire", "pkg-review", "--request-key", queued_key, "--holder", "t051-queued",
                            "--json")["data"]["current"]
    assert waiting["state"] == "queued"
    timed_lock = controller.cli("lock", "wait", waiting["request_id"], "--timeout", "100ms", "--json")
    assert timed_lock.returncode == 5 and json.loads(timed_lock.stdout)["error"]["code"] == "WAIT_TIMEOUT"
    recovered = controller.ok("lock", "acquire", "pkg-review", "--request-key", queued_key, "--holder", "t051-queued",
                              "--json")["data"]["current"]
    assert recovered["request_id"] == waiting["request_id"] and recovered["state"] == "queued"
    controller.ok("lock", "cancel", waiting["request_id"], "--json")
    ended = controller.cli("lock", "acquire", "pkg-review", "--request-key", queued_key, "--holder", "t051-queued", "--json")
    assert ended.returncode == 4 and json.loads(ended.stdout)["data"]["current"]["state"] == "cancelled"

    reference = {"installation_id": grant["installation_id"], "lock_id": "pkg-review",
                 "grant_id": grant["grant_id"], "generation": grant["generation"]}
    before = parent_grant(controller, grant["request_id"])
    out["borrower"] = {"valid": borrower_validate(controller, reference, "pkg-review"),
                       "foreign_installation": borrower_validate(controller, dict(reference, installation_id="not-this-installation"), "pkg-review"),
                       "wrong_intended_lock": borrower_validate(controller, reference, "pkg-other"),
                       "wrong_reference_lock": borrower_validate(controller, dict(reference, lock_id="pkg-other"), "pkg-review"),
                       "stale_generation": borrower_validate(controller, dict(reference, generation=grant["generation"] + 5), "pkg-review"),
                       "unknown_grant": borrower_validate(controller, dict(reference, grant_id="unknown-grant-id"), "pkg-review")}
    assert out["borrower"] == {"valid": "VALID", "foreign_installation": "CONFLICT", "wrong_intended_lock": "CONFLICT",
                               "wrong_reference_lock": "CONFLICT", "stale_generation": "LOCK_EXPIRED",
                               "unknown_grant": "NOT_FOUND"}, out["borrower"]
    assert parent_grant(controller, grant["request_id"]) == before, "borrower validation changed the parent grant"
    released = controller.ok("lock", "release", grant["grant_id"], "--json")["data"]
    assert released["current"]["state"] == "released"
    out["borrower"]["ended_reference"] = borrower_validate(controller, reference, "pkg-review")
    assert out["borrower"]["ended_reference"] == "LOCK_EXPIRED"
    out["lock_lifecycle"] = ("acquire --wait, renew, queued wait timeout (exit 5), same-key recovery, owner cancel "
                             "(ended replay exit 4), release")
    return out


def manual_unobserved(controller: Controller, package: Path, work: Path, name: str, resource: str,
                      binary: Path | None = None) -> str:
    """Submit the packaged manual example and complete it with an unobserved scenario: INCOMPLETE."""
    spec = localized_job(package, work, name, resource, mode="manual")
    job = controller.ok("submit", "--spec", str(spec), "--request-key", "t051-" + name, "--json",
                        binary=binary)["data"]["job_id"]
    deadline = time.monotonic() + 15
    while True:
        receipt = controller.ok("inspect", job, "--json", binary=binary)["data"]["receipt"]
        if receipt["job_state"] == "awaiting_manual":
            break
        assert receipt["job_state"] != "finished" and time.monotonic() < deadline, receipt
        time.sleep(0.05)
    doctor = controller.ok("doctor", "--resource", resource, "--json", binary=binary)["data"]
    record = {"schema": "haepari.manual-result/v1", "job_id": job, "installation_id": doctor["installation_id"],
              "profile_id": receipt["admission"]["environment_profile_id"],
              "profile_digest": receipt["admission"]["environment_profile_digest"],
              "expected_revision": receipt["job_revision"], "observer": "t051-package-fixture",
              "scenarios": [{"id": "install-check", "status": "unobserved", "evidence_references": []}]}
    record_path = work / f"manual-result-{name}.json"
    record_path.write_text(json.dumps(record))
    controller.ok("manual", "complete", job, "--input", str(record_path),
                  "--expected-revision", str(receipt["job_revision"]), "--json", binary=binary)
    result = controller.cli("wait", job, "--timeout", "30s", "--json", binary=binary)
    assert result.returncode == 3 and json.loads(result.stdout)["data"]["final_verdict"] == "INCOMPLETE", result.stdout
    return job


def parent_grant(controller: Controller, request_id: str) -> dict:
    page = controller.ok("locks", "list", "--lock", "pkg-review", "--json")["data"]
    return next(item for item in page["requests"] if item["request_id"] == request_id)


def _server_time(value: str) -> datetime:
    parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if parsed.tzinfo is None or parsed.year == 1:
        raise ValueError("missing timezone or zero server time")
    return parsed


def borrower_validate(controller: Controller, reference: dict, intended: str) -> str:
    """The documented read-only borrower validation through public locks list paging (as release_package.py)."""
    if reference["lock_id"] != intended:
        return "CONFLICT"
    extra = {"HAEPARI_LOCK_GRANT": json.dumps(reference)}
    cursor, seen, matched = "", set(), None
    while True:
        args = ["locks", "list", "--lock", intended, "--limit", "1", "--json"]
        if cursor:
            args += ["--cursor", cursor]
        page = controller.ok(*args, extra=extra)["data"]
        if page["installation_id"] != reference["installation_id"]:
            return "CONFLICT"
        try:
            now = _server_time(page["now"])
        except (KeyError, ValueError, TypeError, AttributeError):
            return "FAIL_CLOSED"
        more, next_cursor = bool(page.get("more")), page.get("next_cursor")
        if more and (not next_cursor or next_cursor in seen or next_cursor == cursor):
            return "FAIL_CLOSED"
        matched = next((row for row in page["requests"] if row.get("grant_id") == reference["grant_id"]), None)
        if matched is not None or not more:
            break
        seen.add(cursor)
        cursor = next_cursor
    if matched is None:
        return "NOT_FOUND"
    if matched["installation_id"] != reference["installation_id"] or matched["lock_id"] != reference["lock_id"]:
        return "CONFLICT"
    deadlines = (matched.get("liveness_deadline"), matched.get("max_hold_deadline"))
    if not all(deadlines):
        return "LOCK_EXPIRED" if matched["state"] != "granted" else "FAIL_CLOSED"
    try:
        expired = any(now >= _server_time(value) for value in deadlines)
    except (ValueError, TypeError, AttributeError):
        return "FAIL_CLOSED"
    if matched["state"] != "granted" or matched.get("generation") != reference["generation"] or expired:
        return "LOCK_EXPIRED"
    return "VALID"


def daemon_environment_isolation(binary: Path, package: Path, work: Path) -> dict:
    """A controller started with AQUARIUM_CONTEXT exported never passes it to a workload."""
    root = private_dir("t051i.")
    home = work / "isolation-home"
    home.mkdir(mode=0o700)
    controller = Controller(binary, root / "s", home, extra_env={"AQUARIUM_CONTEXT": json.dumps({"v": 1, "refs": [AMBIENT]})})
    try:
        register_local(controller, package, work, "iso-local")
        spec = localized_job(package, work, "isolation", "iso-local", argv=[
            "/bin/sh", "-c", 'test -z "${AQUARIUM_CONTEXT+x}" && mkdir -p ../results && cat input.txt > ../results/out.txt'])
        job = controller.ok("submit", "--spec", str(spec), "--request-key", "t051-isolation", "--json")["data"]["job_id"]
        verdict = wait_verdict(controller, job, 0)["final_verdict"]
    finally:
        controller.stop()
        shutil.rmtree(root)
    return {"job": job, "workload": 'test -z "${AQUARIUM_CONTEXT+x}"', "verdict": verdict}


def run(binary: Path, package: Path, work: Path, controller: Controller | None = None) -> dict:
    """Run every observer and native package check; reuse controller when given (compat M3)."""
    version = json.loads(subprocess.run([str(binary), "version", "--json"], capture_output=True, text=True,
                                        env={"PATH": "/usr/bin:/bin", "HOME": str(work), "LANG": "C"},
                                        timeout=30, check=True).stdout)["data"]["version"]
    own = controller is None
    root = None
    if own:
        root = private_dir("t051o.")
        home = work / "observer-home"
        home.mkdir(mode=0o700)
        controller = Controller(binary, root / "s", home)
    evidence = {}
    try:
        evidence["profile"] = check_profile(controller, package, version)
        evidence["audit"] = check_audit(controller)
        register_local(controller, package, work, "pkg-local")
        register_lock(controller, package, work, "pkg-review")
        evidence["observer_flows"] = observer_flows(controller, package, work)
        evidence["native_smoke"] = native_smoke(controller, package, work)
        assert controller.ok("jobs", "list", "--active", "--json")["data"]["jobs"] == []
    finally:
        if own:
            controller.stop()
            shutil.rmtree(root)
    evidence["daemon_environment"] = daemon_environment_isolation(binary, package, work)
    return evidence


def capture(binary: Path, out: Path, source_identity: dict) -> dict:
    """Save the exact Describe and operations bodies from a dedicated controller at the fixed root."""
    assert not CAPTURE_ROOT.exists() and not CAPTURE_ROOT.is_symlink(), f"{CAPTURE_ROOT} must not exist beforehand"
    CAPTURE_ROOT.mkdir(mode=0o700)
    out.mkdir(mode=0o700)
    home = out.parent / (out.name + "-home")
    home.mkdir(mode=0o700)
    controller = None
    try:
        controller = Controller(binary, CAPTURE_ROOT, home)
        status, _, describe = controller.raw("/aquarium/v1/describe")
        assert status == 200
        status, _, operations = controller.raw("/aquarium/v1/operations")
        assert status == 200
    finally:
        if controller is not None:
            controller.stop()
        shutil.rmtree(CAPTURE_ROOT)
        shutil.rmtree(home)
    (out / "describe.json").write_bytes(describe)
    (out / "operations.json").write_bytes(operations)
    decoded = json.loads(describe)
    meta = {"binary_sha256": sha(binary.read_bytes()), "source": source_identity,
            "root_realpath": str(CAPTURE_ROOT), "instance_id": decoded["instance_id"],
            "derived_instance_id": "local-" + hashlib.sha256(os.fsencode(CAPTURE_ROOT)).hexdigest()[:16],
            "describe_sha256": sha(describe), "operations_sha256": sha(operations),
            "contract_digest": decoded["api"][0]["digest"]}
    assert meta["instance_id"] == meta["derived_instance_id"]
    assert meta["operations_sha256"] == observer_pins()["operations.json"]
    (out / "meta.json").write_text(json.dumps(meta, indent=2, sort_keys=True))
    return meta
