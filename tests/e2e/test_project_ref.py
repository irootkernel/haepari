"""The reference caller's project ref and AQUARIUM_CONTEXT carrier (observer.md "Project refs")."""

import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

import pytest

from test_local_cli import BINARY, _preflight


SOURCE = Path(__file__).resolve().parents[2] / "examples/project-test"
SCRUBBED = ("AQUARIUM_CONTEXT", "HAEPARI_LOCK_GRANT", "HAEPARI_PARENT_CONTEXT")

# Gul docs/aquarium-interfaces/README.md section 7.3 at 062c52b, step 3.
VECTORS = [
    (b"/Users/example/src/project/.git",
     "aq:git:repo:def1d916fe498a7319bc673ab7ab69b8e31e6404cdaa56222bd5ea613a920ac4"),
    (b"/Users/example/src/project",
     "aq:git:worktree:af0505fdc612ecfe26f0a012a3955d641b8851a8f20eec2173e04537937331b1"),
]

FAKE_CLI = '''import json, os, sys
value = os.environb.get(b"AQUARIUM_CONTEXT")
with open(os.environ["T051_FAKE_LOG"], "a") as log:
    log.write(json.dumps({"argv": sys.argv[1:], "context": None if value is None else value.hex()}) + "\\n")
data = {
    "doctor": {"schema": "haepari.doctor/v1", "ready": True, "installation_id": "fixture", "gaps": []},
    "submit": {"job_id": "fixture-job"},
    "wait": {"final_verdict": "PASS"},
}[sys.argv[1]]
sys.stdout.write(json.dumps({"schema": "haepari.envelope/v1", "operation": sys.argv[1], "ok": True, "data": data}))
'''


def scrubbed(**extra):
    env = {key: value for key, value in os.environ.items() if key not in SCRUBBED}
    env.update(extra)
    return env


def load_host(project):
    sys.path.insert(0, str(project))
    try:
        spec = importlib.util.spec_from_file_location("t051_host_" + hashlib.sha256(str(project).encode()).hexdigest()[:8],
                                                      project / "host.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module
    finally:
        sys.path.remove(str(project))


@pytest.fixture
def work():
    root = Path(tempfile.mkdtemp(prefix="hp-ref-", dir="/private/tmp"))
    assert os.fsencode(root) == os.path.realpath(os.fsencode(root))
    try:
        fake = root / "bin" / "haepari"
        fake.parent.mkdir()
        fake.write_text("#!/bin/sh\n'''exec' " + sys.executable + " \"$0\" \"$@\"\n' '''\n" + FAKE_CLI)
        fake.chmod(0o700)
        yield root
    finally:
        shutil.rmtree(root)


def copy_project(destination):
    shutil.copytree(SOURCE, destination, ignore=shutil.ignore_patterns("__pycache__", ".haepari-runs", "results"))
    return destination


def git_init(directory):
    subprocess.run(["/usr/bin/git", "init", "--template=", "-q", str(directory)], check=True, timeout=30,
                   env={"PATH": "/usr/bin:/bin", "HOME": str(directory), "LANG": "C"})


def run_host(work, project, run_name, env, timeout=60):
    log = work / (run_name + ".log")
    log.unlink(missing_ok=True)
    run = work / run_name
    started = time.monotonic()
    result = subprocess.run([sys.executable, str(project / "host.py"), "--haepari", str(work / "bin" / "haepari"),
                             "--resource", "fixture-local", "--run-dir", str(run)],
                            env=dict(env, T051_FAKE_LOG=str(log)), capture_output=True, timeout=timeout)
    elapsed = time.monotonic() - started
    assert result.returncode == 0, (result.stdout, result.stderr)
    calls = [json.loads(line) for line in log.read_text().splitlines()]
    assert [call["argv"][0] for call in calls] == ["doctor", "submit", "wait"]
    context = {call["argv"][0]: call["context"] for call in calls}
    return context, result.stderr.decode(), elapsed, run


def expected_ref(directory):
    return "aq:git:repo:" + hashlib.sha256(os.fsencode(directory / ".git")).hexdigest()


def decoded(context_hex):
    return None if context_hex is None else json.loads(bytes.fromhex(context_hex))


def test_section_7_3_vectors_and_realpath():
    host = load_host(SOURCE)
    for path, ref in VECTORS:
        kind = ref.split(":")[2]
        assert f"aq:git:{kind}:" + hashlib.sha256(path).hexdigest() == ref
        assert host._REF.fullmatch(ref)
    assert host._realpath(b"/tmp") == b"/private/tmp"
    with pytest.raises(OSError):
        host._realpath(b"/nonexistent-t051-path/x")


def test_project_ref_case_variant_and_symlinked_parent_paths(work):
    upper = work / "Proj"
    copy_project(upper)
    git_init(upper)
    expected = expected_ref(upper)
    probe = work / "CaseProbe"
    probe.write_bytes(b"")
    case_insensitive = (work / "caseprobe").exists()
    link = work / "link"
    link.symlink_to(upper, target_is_directory=True)
    spellings = [upper, Path("/tmp") / work.name / "Proj", link]
    if case_insensitive:
        spellings.append(work / "proj")
    env = scrubbed()
    for index, project in enumerate(spellings):
        context, stderr, _, _ = run_host(work, project, f"run-{index}", env)
        assert decoded(context["submit"]) == {"v": 1, "refs": [expected]}, project
        assert context["doctor"] is None and context["wait"] is None
        assert stderr == ""
    if not case_insensitive:
        pytest.skip("this volume is case-sensitive; the case-variant spelling was not exercised")


def test_outside_a_worktree_the_inherited_value_passes_through(work):
    project = copy_project(work / "plain")
    for index, inherited in enumerate([None, '{"v":1,"refs":["aq:x:y:z"]}', "junk", ""]):
        env = scrubbed() if inherited is None else scrubbed(AQUARIUM_CONTEXT=inherited)
        context, stderr, _, _ = run_host(work, project, f"plain-{index}", env)
        expected = None if inherited is None else inherited.encode().hex()
        assert context == {"doctor": expected, "submit": expected, "wait": expected}
        assert stderr == ""


def test_absent_or_hanging_git_leaves_the_ref_unknown(work):
    project = copy_project(work / "nogit-project")
    git_init(project)
    only_cli = work / "bin"
    for index, inherited in enumerate([None, '{"v":1,"refs":["aq:x:y:z"]}']):
        env = {"PATH": str(only_cli), "HOME": str(work), "LANG": "C"}
        if inherited is not None:
            env["AQUARIUM_CONTEXT"] = inherited
        context, stderr, _, _ = run_host(work, project, f"absent-git-{index}", env)
        assert context["submit"] == (None if inherited is None else inherited.encode().hex())
        assert stderr == ""
    baseline_env = {"PATH": str(only_cli), "HOME": str(work), "LANG": "C"}
    _, _, baseline, _ = run_host(work, project, "baseline", baseline_env)
    slow = work / "slow-git"
    slow.mkdir()
    (slow / "git").write_text("#!/bin/sh\nexec /bin/sleep 30\n")
    (slow / "git").chmod(0o700)
    context, stderr, elapsed, _ = run_host(work, project, "hanging-git", {"PATH": f"{slow}:{only_cli}", "HOME": str(work), "LANG": "C"})
    assert context["submit"] is None and stderr == ""
    assert elapsed - baseline <= 7, (elapsed, baseline)


def test_realpath_failure_makes_the_ref_unknown(work, monkeypatch):
    project = copy_project(work / "ctypes-project")
    git_init(project)
    host = load_host(project)
    assert host.project_ref() == expected_ref(project)

    def broken(path):
        raise OSError(5, "simulated realpath failure")

    monkeypatch.setattr(host, "_realpath", broken)
    assert host.project_ref() is None
    monkeypatch.setattr(host, "_realpath", lambda path: (_ for _ in ()).throw(AttributeError("no realpath")))
    assert host.project_ref() is None


def padded(refs, size):
    """A valid AQUARIUM_CONTEXT value of exactly size raw bytes."""
    base = '{"v":1,"refs":' + json.dumps(refs, separators=(",", ":")) + ',"pad":"'
    value = base + "x" * (size - len(base) - 2) + '"}'
    assert len(value.encode()) == size
    return value.encode()


def test_carrier_merge_vectors():
    host = load_host(SOURCE)
    ref = "aq:git:repo:" + "a" * 64
    other = ["aq:test:ns:" + str(i) for i in range(20)]
    cases = [
        (None, [ref], False),
        (b'{"v":1,"refs":["aq:test:ns:0","aq:test:ns:1"]}', [ref] + other[:2], False),
        (b'{"v":1,"refs":["' + ref.encode() + b'","aq:test:ns:0"]}', [ref, other[0]], False),
        (b'{"v":1,"refs":[],"unknown":{"V":2}}', [ref], False),
        (b'{"V":1,"refs":["aq:test:ns:0"]}', [ref], True),
        (b"", [ref], True),
        (b"junk", [ref], True),
        (b'{"v":1,"refs":["aq:test:ns:0"]} {}', [ref], True),
        (b'{"v":true,"refs":["aq:test:ns:0"]}', [ref], True),
        (b'{"v":1.0,"refs":["aq:test:ns:0"]}', [ref], True),
        (b'{"v":1e0,"refs":["aq:test:ns:0"]}', [ref], True),
        (b'{"v":1,"v":1,"refs":["aq:test:ns:0"]}', [ref], True),
        (b'{"v":1,"refs":["aq:test:ns:0"],"x":{"a":1,"a":2}}', [ref], True),
        (b'{"v":1,"refs":["aq:test:ns:0"],"x":NaN}', [ref], True),
        (b'{"v":1,"refs":null}', [ref], True),
        (b'{"v":1}', [ref], True),
        (b'["aq:test:ns:0"]', [ref], True),
        (b'{"v":1,"refs":["\xff"]}', [ref], True),
        (b'{"v":1,"refs":["aq:test:ns:0",1,"bad","aq:Test:ns:1","aq:test:ns:2"]}', [ref, other[0], other[2]], True),
        (padded(other[:2], 4095), [ref] + other[:2], False),
        (padded(other[:2], 4096), [ref] + other[:2], False),
        (padded(other[:2], 4097), [ref], True),
        (json.dumps({"v": 1, "refs": other[:17]}).encode(), [ref] + other[:15], True),
    ]
    for raw, refs, flagged in cases:
        extra, dropped = host.carrier(ref, raw)
        assert json.loads(extra["AQUARIUM_CONTEXT"]) == {"v": 1, "refs": refs}, raw
        assert extra["AQUARIUM_CONTEXT"] == json.dumps({"v": 1, "refs": refs}, separators=(",", ":"))
        assert dropped is flagged, raw
    long_refs = ["aq:test:ns:" + format(i, "02d") + "x" * 240 for i in range(15)]
    extra, dropped = host.carrier(ref, b'{"v":1,"refs":' + json.dumps(long_refs[:12]).encode() + b"}")
    exported = json.loads(extra["AQUARIUM_CONTEXT"])["refs"]
    assert dropped and len(extra["AQUARIUM_CONTEXT"].encode()) <= 4096
    assert exported == [ref] + long_refs[:len(exported) - 1] and len(exported) < 13
    assert host.carrier(None, b"junk") == (None, False)


def test_carrier_diagnostic_lines_and_spec_bytes(work):
    project = copy_project(work / "carrier-project")
    git_init(project)
    expected = expected_ref(project)
    lines = {}
    for name, inherited, refs, diagnostic in [
            ("valid", '{"v":1,"refs":["aq:test:ns:a"]}', [expected, "aq:test:ns:a"], 0),
            ("invalid", "junk", [expected], 1),
            ("empty", "", [expected], 1),
            ("overflow", json.dumps({"v": 1, "refs": ["aq:test:ns:" + str(i) for i in range(17)]}),
             [expected] + ["aq:test:ns:" + str(i) for i in range(15)], 1)]:
        context, stderr, _, _ = run_host(work, project, "carrier-" + name, scrubbed(AQUARIUM_CONTEXT=inherited))
        assert decoded(context["submit"]) == {"v": 1, "refs": refs}
        assert context["doctor"] == context["wait"] == inherited.encode().hex()
        assert len(stderr.splitlines()) == diagnostic, stderr
        lines[name] = stderr
    assert lines["invalid"].startswith("project-test: AQUARIUM_CONTEXT")
    assert "junk" not in lines["invalid"]
    # The carrier never enters the spec: the same run directory yields the same spec bytes
    # with the project inside and outside a worktree.
    run = work / "spec-run"
    context, _, _, _ = run_host(work, project, "spec-run", scrubbed())
    assert decoded(context["submit"]) == {"v": 1, "refs": [expected]}
    with_ref = (run / "spec-0.json").read_bytes()
    assert b"AQUARIUM_CONTEXT" not in with_ref
    shutil.rmtree(run)
    shutil.rmtree(project / ".git")
    context, _, _, _ = run_host(work, project, "spec-run", scrubbed())
    assert context["submit"] is None
    assert hashlib.sha256((run / "spec-0.json").read_bytes()).digest() == hashlib.sha256(with_ref).digest()


def test_ref_grammar_matches_the_compiled_cli(work):
    _preflight()
    host = load_host(SOURCE)
    spec = work / "spec.json"
    spec.write_text("{}")
    root = work / "absent-controller"
    root.mkdir(mode=0o700)
    longest = "aq:" + "a" * 32 + ":" + "b" * 32 + ":" + "C" * 187
    assert len(longest) == 256
    vectors = ["aq:x:y:z", "aq:git:repo:" + "f" * 64, "aq:git:worktree:" + "0" * 64, longest, "aq:a1:b-c:Z9._-",
               "aq:x:y-:z", longest + "C", "aq:" + "a" * 33 + ":b:c", "aq:X:y:z", "aq:x:Y:z", "aq:1x:y:z",
               "aq:x:-y:z", "aq:x:y:", "aq:x:y:-z", "aq:x:y:.z", "ax:x:y:z", "aq:x:y:z/1", "aq:x:y:z ",
               "aq:x:y:z\n", "aq:x:y:é", "aq:x:y", "", "aq::y:z"]
    for value in vectors:
        result = subprocess.run([str(BINARY), "submit", "--context-ref", value, "--spec", str(spec), "--request-key", "k", "--json"],
                                env={"PATH": "/usr/bin:/bin", "HOME": str(work), "LANG": "C", "HAEPARI_HOME": str(root)},
                                capture_output=True, text=True, timeout=15)
        valid = host._valid_ref(value)
        assert result.returncode == (6 if valid else 2), (value, result.returncode, result.stderr)
        assert result.stdout == ""
        if not valid:
            assert "is not a valid context reference" in result.stderr
            if len(value) >= 8:
                assert value.strip() not in result.stderr
