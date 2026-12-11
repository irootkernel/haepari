"""Offline checks for the packaged observer files; builds and installs nothing."""

import hashlib
import importlib.util
import os
from pathlib import Path
import shutil

import pytest


ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("release_package", ROOT / "tests/qualification/release_package.py")
RELEASE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(RELEASE)
NAMES = RELEASE.OBSERVER_FILES


def _pin(raw: bytes) -> str:
    return "sha256:" + hashlib.sha256(raw).hexdigest()


@pytest.fixture
def source(tmp_path):
    """A synthetic source root with the real observer files and a minimal pin table."""
    root = tmp_path / "source"
    profile = root / "internal/controller/observerprofile"
    profile.mkdir(parents=True)
    rows = []
    for name in NAMES:
        raw = (ROOT / "internal/controller/observerprofile" / name).read_bytes()
        (profile / name).write_bytes(raw)
        rows.append(f"| `{name}` | `{_pin(raw)}` |")
    (root / "docs/contracts").mkdir(parents=True)
    (root / "docs/contracts/observer.md").write_text(
        "| Pinned document | sha256 |\n| --- | --- |\n" + "\n".join(rows) + "\n\n### Headers and bootstrap\n")
    return root


@pytest.fixture
def package(tmp_path, source):
    """A synthetic package tree whose observer files and SHA256SUMS match the source."""
    tree = tmp_path / "package"
    (tree / "observer").mkdir(parents=True)
    (tree / "README.md").write_text("readme\n")
    os.chmod(tree / "README.md", 0o644)
    lines = [f"{hashlib.sha256(b'readme' + bytes([10])).hexdigest()}  README.md"]
    for name in NAMES:
        target = tree / "observer" / name
        shutil.copyfile(source / "internal/controller/observerprofile" / name, target)
        os.chmod(target, 0o644)
        lines.append(f"{hashlib.sha256(target.read_bytes()).hexdigest()}  observer/{name}")
    (tree / "SHA256SUMS").write_text("\n".join(sorted(lines, key=lambda line: line.split("  ")[1])) + "\n")
    return tree


def test_pristine_package_passes(package, source):
    assert RELEASE._observer_mismatches(package, source) == []


def test_repository_pins_match_the_embedded_files():
    pins = RELEASE._observer_pins(ROOT)
    for name in NAMES:
        assert pins[name] == _pin((ROOT / "internal/controller/observerprofile" / name).read_bytes())


def test_missing_file_is_reported(package, source):
    (package / "observer/operations.json").unlink()
    assert RELEASE._observer_mismatches(package, source) == ["missing: observer/operations.json"]


def test_tampered_byte_is_reported(package, source):
    target = package / "observer/haepari-observer.schema.json"
    target.write_bytes(target.read_bytes() + b" ")
    assert RELEASE._observer_mismatches(package, source) == [
        "differs from source: observer/haepari-observer.schema.json",
        "pin: observer/haepari-observer.schema.json",
    ]


def test_wrong_mode_is_reported(package, source):
    os.chmod(package / "observer/operations.json", 0o600)
    assert RELEASE._observer_mismatches(package, source) == ["mode: observer/operations.json (600, README.md 644)"]


def test_symlink_is_reported(package, source):
    target = package / "observer/operations.json"
    target.unlink()
    os.symlink(source / "internal/controller/observerprofile/operations.json", target)
    assert RELEASE._observer_mismatches(package, source) == ["not a regular file: observer/operations.json"]


def test_unlisted_file_is_reported(package, source):
    sums = package / "SHA256SUMS"
    sums.write_text("".join(line for line in sums.read_text().splitlines(keepends=True)
                            if not line.endswith("observer/operations.json\n")))
    assert RELEASE._observer_mismatches(package, source) == ["unlisted: observer/operations.json"]


def test_pin_mismatch_is_reported(package, source):
    document = source / "docs/contracts/observer.md"
    raw = (source / "internal/controller/observerprofile/operations.json").read_bytes()
    document.write_text(document.read_text().replace(_pin(raw), "sha256:" + "0" * 64))
    assert RELEASE._observer_mismatches(package, source) == ["pin: observer/operations.json"]
