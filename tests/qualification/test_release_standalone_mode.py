"""Offline checks for release_package.py's standalone mode; runs no binary and installs nothing."""

import importlib.util
from pathlib import Path
import re
import sys

import pytest


ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("release_package_standalone", ROOT / "tests/qualification/release_package.py")
RELEASE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(RELEASE)


def test_mode_flags_are_mutually_exclusive(monkeypatch, capsys):
    monkeypatch.setattr(sys, "argv", ["release_package.py", "--archive", "/nonexistent.tar.gz",
                                      "--archive-only", "--standalone-only"])
    with pytest.raises(SystemExit) as raised:
        RELEASE.main()
    assert raised.value.code == 2
    assert "not allowed with argument" in capsys.readouterr().err


def test_standalone_guard_accepts_only_non_service_argvs():
    binary = "/private/tmp/hp-relpkg-x/tree/haepari-0.1.2-darwin-arm64/haepari"
    allowed = [[binary, "version", "--json"], [binary, "capabilities", "--json"], [binary, "help", "--json"],
               ["/usr/bin/python3", "verify_tree.py", "--root", "x"]]
    assert RELEASE._standalone_guard(allowed) == []
    refused = [[binary, "service", "plan", "--release", "--json"], [binary, "daemon", "run", "--backend", "local"],
               ["/bin/launchctl", "print", "gui/501/io.rootkernel.haepari.h7-t25-rel-t051"]]
    assert RELEASE._standalone_guard(allowed + refused) == refused


def test_help_rows_append_once_after_the_golden_list():
    assert len(RELEASE.HELP_V011) == 45 and len(RELEASE.HELP_ADDED_V012) == 7
    following = {"changes wait": "wait"}
    rows = []
    for row in RELEASE.HELP_V011:
        rows.append(row)
        rows.extend(added for added in RELEASE.HELP_ADDED_V012
                    if following.get(added[0], added[0]) == row[0] and row is max(
                        (old for old in RELEASE.HELP_V011 if old[0] == row[0]), key=RELEASE.HELP_V011.index))
    commands = [{"name": name, "usage": usage} for name, usage in rows]
    assert len(commands) == 52 and RELEASE._help_mismatches(commands) == []
    assert RELEASE._help_mismatches(commands[:-1] + commands[-1:] + [commands[1]])
    changed = [dict(entry) for entry in commands]
    changed[0]["usage"] += " "
    assert RELEASE._help_mismatches(changed)
    missing = [entry for entry in commands if entry["name"] != "changes wait"]
    assert RELEASE._help_mismatches(missing) == ["added row 'changes wait' appears 0 times"]


def test_golden_rows_match_the_source_help_table():
    body = (ROOT / "cmd/haepari/help.go").read_text().split("commands := []commandHelp{\n")[1].split("\n\t}\n")[0]
    rows = re.findall(r'\{"([^"]*)", "([^"]*)"\}', body)
    assert RELEASE._help_mismatches([{"name": name, "usage": usage} for name, usage in rows]) == []
