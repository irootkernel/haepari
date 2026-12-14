"""Observer features through the compiled CLI and the raw control socket (TASK-047..050 in one controller)."""

import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import socket
import stat
import subprocess

from test_local_cli import BINARY, DIGEST, _controller, _response, _run, _tree_digest


ROOT = Path(__file__).resolve().parents[2]
PROFILE = ROOT / "internal/controller/observerprofile"
HEADERS = {"X-Haepari-Protocol": "managed-execution/v1", "X-Haepari-Protocol-Min": "1", "X-Haepari-Protocol-Max": "1"}
EXPLICIT = "aq:test:job:explicit"
AMBIENT = "aq:test:job:ambient"


class UnixConnection(http.client.HTTPConnection):
    def __init__(self, path):
        super().__init__("localhost", timeout=30)
        self.unix_path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(30)
        self.sock.connect(self.unix_path)


def raw_get(env, path, extra=None):
    """One GET over the control socket with the three protocol headers and Host: localhost."""
    connection = UnixConnection(str(Path(env["HAEPARI_HOME"]) / "control.sock"))
    try:
        connection.request("GET", path, headers=dict(HEADERS, **(extra or {})))
        response = connection.getresponse()
        return response.status, response.read()
    finally:
        connection.close()


def pins():
    text = (ROOT / "docs/contracts/observer.md").read_text()
    found = dict(re.findall(r"^\| `([a-z.-]+\.json)` \| `(sha256:[0-9a-f]{64})` \|$", text, re.M))
    assert set(found) == {"haepari-observer.schema.json", "operations.json"}
    return found


def marker(env):
    return _response(_run(BINARY, env, "changes", "wait", "--after", "none", "--json"))["data"]


def blocked_job(parent, env, name, release):
    source = parent / ("input-" + name)
    selected = source / "source" / "input.txt"
    selected.parent.mkdir(parents=True)
    selected.write_bytes(b"observer input\n")
    job = {
        "schema": "haepari.job/v2", "execution_mode": "managed", "resource_id": "observer-local",
        "mode": "auto", "suite": "observer-" + name,
        "input": {"root": str(source), "inventory_digest": _tree_digest("source/input.txt", selected.read_bytes()),
                  "selected_files": ["source/input.txt"]},
        "environment": {"profile_id": "local", "profile_digest": DIGEST},
        "workload": {
            "argv": ["/bin/sh", "-c", 'while [ ! -f "$RELEASE_PATH" ]; do /bin/sleep 0.05; done; mkdir -p ../results; cat input.txt > ../results/out.txt'],
            "cwd": "source", "environment": {"RELEASE_PATH": str(release)}, "required_outputs": ["results/out.txt"],
        },
        "deadlines": {"queue_seconds": 60, "prepare_seconds": 10, "run_seconds": 60, "collect_seconds": 5, "cleanup_seconds": 5},
        "effects": {"mode": "offline", "authorization_reference": "observer-e2e"},
        "provenance": {"candidate_digest": DIGEST, "tests_digest": DIGEST, "target_profile_digest": DIGEST, "evidence_class": "development"},
    }
    path = parent / (name + "-job.json")
    path.write_text(json.dumps(job))
    return path


def test_observer_profile_audit_and_marker_isolation():
    with _controller() as (parent, env, _, _):
        assert "AQUARIUM_CONTEXT" not in env
        version = _response(_run(BINARY, env, "version", "--json"))["data"]
        capabilities = _response(_run(BINARY, env, "capabilities", "--json"))["data"]["capabilities"]
        assert len(capabilities) == 12 and capabilities[-1] == "observer-profile/v1"
        pinned = pins()

        status, body = raw_get(env, "/aquarium/v1/operations")
        assert status == 200
        assert body == (PROFILE / "operations.json").read_bytes()
        assert "sha256:" + hashlib.sha256(body).hexdigest() == pinned["operations.json"]

        status, body = raw_get(env, "/aquarium/v1/describe")
        assert status == 200
        describe = json.loads(body)
        schema_digest = "sha256:" + hashlib.sha256((PROFILE / "haepari-observer.schema.json").read_bytes()).hexdigest()
        assert schema_digest == pinned["haepari-observer.schema.json"]
        root = os.fsencode(env["HAEPARI_HOME"])
        assert describe == {
            "schema": "aquarium.describe/v1", "tool": "haepari", "tool_version": version["version"],
            "instance_id": "local-" + hashlib.sha256(root).hexdigest()[:16], "peer_check": "uid",
            "protocol_version": 1, "manifest": "/aquarium/v1/operations",
            "api": [{"base": "/v1", "contract": "json-schema-2020-12", "digest": schema_digest, "envelope": "haepari.envelope/v1"}],
            "events": [{"mode": "wait", "scope": "tool", "operation": "changes.wait"},
                       {"mode": "ndjson", "scope": "resource", "path": "/v1/jobs/{id}/events"}],
            "required_headers": ["X-Haepari-Protocol-Min", "X-Haepari-Protocol-Max", "X-Haepari-Protocol"],
            "capabilities": capabilities, "content_origins": [],
        }

        status, body = raw_get(env, "/v1/hello")
        assert status == 200
        hello = json.loads(body)["data"]
        assert hello["installation_id"] == describe["instance_id"]

        audit = Path(env["HAEPARI_HOME"]) / "client-audit.jsonl"
        assert not audit.exists()
        before = marker(env)
        status, _ = raw_get(env, "/aquarium/v1/describe", {"Aquarium-Client": "observer-e2e"})
        assert status == 200
        info = audit.lstat()
        assert stat.S_ISREG(info.st_mode) and stat.S_IMODE(info.st_mode) == 0o600
        line = json.loads(audit.read_text().splitlines()[-1])
        assert line["schema"] == "haepari.client-audit/v1" and line["operation"] == "describe" and line["status"] == 200
        assert "Aquarium-Client" in line
        assert marker(env) == before


def test_attribution_replay_reads_locks_and_change_marker():
    with _controller() as (parent, env, owned, _):
        resource = parent / "resource.json"
        resource.write_text(json.dumps({
            "schema": "haepari.resource/v1", "id": "observer-local", "kind": "local", "execution_mode": "managed",
            "capacity": 1, "revision": 1, "adapter": {"qualification_reference": "observer-e2e"},
            "cleanup": {"policy_reference": "owned-workspace"}}))
        _response(_run(BINARY, env, "resource", "register", "--file", str(resource), "--json"))

        start = marker(env)
        token = f"{start['epoch']}:{start['generation']}"
        unchanged = _run(BINARY, env, "changes", "wait", "--after", token, "--timeout", "1s", "--json")
        assert unchanged.returncode == 0 and json.loads(unchanged.stdout)["data"] == start
        waiter = subprocess.Popen([str(BINARY), "changes", "wait", "--after", token, "--timeout", "30s", "--json"],
                                  env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)

        release = parent / "release"
        try:
            check_attribution_flows(parent, env, owned, release, waiter, start)
        finally:
            release.write_bytes(b"")
            if waiter.poll() is None:
                waiter.kill()
                waiter.wait()


def check_attribution_flows(parent, env, owned, release, waiter, start):
    first = blocked_job(parent, env, "first", release)
    ambient_env = dict(env, AQUARIUM_CONTEXT=json.dumps({"v": 1, "refs": [AMBIENT]}))
    submitted = _run(BINARY, ambient_env, "submit", "--spec", str(first), "--request-key", "observer-first",
                     "--context-ref", EXPLICIT, "--json")
    assert submitted.stderr == ""
    receipt = _response(submitted)
    job_id = receipt["data"]["job_id"]
    owned.append(job_id)
    woke, _ = waiter.communicate(timeout=20)
    assert waiter.returncode == 0
    woken = json.loads(woke)["data"]
    assert woken["epoch"] == start["epoch"] and woken["generation"] > start["generation"]

    for args, replay_env in ([["--context-ref", "aq:test:job:other"], env], [[], env],
                             [["--context-ref", AMBIENT, "--context-ref", EXPLICIT], env]):
        replay = _response(_run(BINARY, replay_env, "submit", "--spec", str(first), "--request-key", "observer-first",
                                *args, "--json"))
        assert replay["data"]["job_id"] == job_id and replay["data"]["admission"] == receipt["data"]["admission"]
    inspected = _response(_run(BINARY, env, "inspect", job_id, "--attribution", "--json"))["data"]
    assert inspected["context_refs"] == [EXPLICIT, AMBIENT] and inspected["suite"] == "observer-first"

    second = blocked_job(parent, env, "second", release)
    second_id = _response(_run(BINARY, env, "submit", "--spec", str(second), "--request-key", "observer-second", "--json"))["data"]["job_id"]
    owned.append(second_id)
    plain = _response(_run(BINARY, env, "inspect", second_id, "--attribution", "--json"))["data"]
    assert "context_refs" not in plain and plain["suite"] == "observer-second"
    active = _response(_run(BINARY, env, "jobs", "list", "--active", "--attribution", "--json"))["data"]["jobs"]
    by_id = {item["receipt"]["job_id"]: item for item in active}
    assert set(by_id) == {job_id, second_id}
    assert by_id[job_id]["context_refs"] == [EXPLICIT, AMBIENT] and "context_refs" not in by_id[second_id]
    legacy = _response(_run(BINARY, env, "jobs", "list", "--json"))["data"]["jobs"]
    assert all("context_refs" not in item and "suite" not in item for item in legacy)

    lock = parent / "lock.json"
    lock.write_text(json.dumps({"schema": "haepari.resource/v1", "kind": "lock", "id": "observer-lock",
                                "capacity": 1, "liveness_seconds": 120, "max_hold_seconds": 600}))
    _response(_run(BINARY, env, "resource", "register", "--file", str(lock), "--json"))
    granted = _response(_run(BINARY, env, "lock", "acquire", "observer-lock", "--request-key", "lock-explicit",
                             "--holder", "e2e", "--context-ref", EXPLICIT, "--json"))["data"]["current"]
    ambient_lock = _run(BINARY, ambient_env, "lock", "acquire", "observer-lock", "--request-key", "lock-ambient",
                        "--holder", "e2e", "--json")
    assert ambient_lock.stderr == ""
    queued_ambient = _response(ambient_lock)["data"]["current"]
    queued_plain = _response(_run(BINARY, env, "lock", "acquire", "observer-lock", "--request-key", "lock-plain",
                                  "--holder", "e2e", "--json"))["data"]["current"]
    assert granted["state"] == "granted" and queued_ambient["state"] == queued_plain["state"] == "queued"
    replay = _response(_run(BINARY, env, "lock", "acquire", "observer-lock", "--request-key", "lock-explicit",
                            "--holder", "e2e", "--json"))["data"]["current"]
    assert replay["request_id"] == granted["request_id"]
    page = _response(_run(BINARY, env, "locks", "list", "--lock", "observer-lock", "--active", "--attribution", "--json"))["data"]
    rows = {row["request_id"]: row for row in page["requests"]}
    assert rows[granted["request_id"]]["context_refs"] == [EXPLICIT]
    assert rows[queued_ambient["request_id"]]["context_refs"] == [AMBIENT]
    assert "context_refs" not in rows[queued_plain["request_id"]]
    plain_page = _response(_run(BINARY, env, "locks", "list", "--lock", "observer-lock", "--json"))["data"]
    assert all("context_refs" not in row for row in plain_page["requests"])
    for request in (queued_ambient, queued_plain):
        _response(_run(BINARY, env, "lock", "cancel", request["request_id"], "--json"))
    _response(_run(BINARY, env, "lock", "release", granted["grant_id"], "--json"))
    assert _response(_run(BINARY, env, "locks", "list", "--lock", "observer-lock", "--active", "--json"))["data"]["requests"] == []

    release.write_bytes(b"")
    for job in (job_id, second_id):
        assert _response(_run(BINARY, env, "wait", job, "--timeout", "30s", "--json", timeout=40))["data"]["final_verdict"] == "PASS"
    assert _response(_run(BINARY, env, "jobs", "list", "--active", "--json"))["data"]["jobs"] == []
    settled = marker(env)
    assert settled["epoch"] == start["epoch"] and settled["generation"] > woken["generation"]
