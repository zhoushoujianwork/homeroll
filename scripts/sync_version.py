#!/usr/bin/env python3
"""Single-source version checker & synchronizer for RollMori.

Reads version.json at repository root and verifies (--check) or updates (--write)
all 10 version-bearing targets across Desktop, Tauri, macOS Info.plist, Plugins,
and Go Core.
"""

from __future__ import annotations

import argparse
import json
import pathlib
import plistlib
import re
import sys
from typing import Any


JSON_VERSION_TARGETS = [
    "desktop/package.json",
    "desktop/src-tauri/tauri.conf.json",
    "plugins/homeroll/plugin.json",
    "plugins/homeroll/.claude-plugin/plugin.json",
    "plugins/homeroll/.codex-plugin/plugin.json",
]

RELEASE_CONFIG = "desktop/src-tauri/tauri.release-macos.conf.json"
CARGO_LOCK_TARGET = "desktop/src-tauri/Cargo.lock"
CARGO_TOML_TARGET = "desktop/src-tauri/Cargo.toml"
INFO_PLIST_TARGET = "desktop/src-tauri/Info.plist"
GO_VERSION_TARGET = "core/internal/version/version.go"


NUMBER = r"(?:0|[1-9][0-9]*)"
VERSION = re.compile(rf"{NUMBER}\.{NUMBER}\.{NUMBER}")
MACOS_VERSION = re.compile(rf"{NUMBER}\.{NUMBER}(?:\.{NUMBER})?")


def load_version_manifest(root: pathlib.Path) -> dict[str, Any]:
    manifest_path = root / "version.json"
    if not manifest_path.is_file():
        raise FileNotFoundError(f"missing single-source version manifest: {manifest_path}")
    data = json.loads(manifest_path.read_text(encoding="utf-8"))
    if not isinstance(data, dict):
        raise ValueError("version.json must contain an object")
    for key in ("version", "build", "min_macos", "release_notes"):
        if key not in data:
            raise ValueError(f"version.json missing required key: {key}")
    if not isinstance(data["version"], str) or not VERSION.fullmatch(data["version"]):
        raise ValueError("version.json 'version' must be X.Y.Z with no leading zeros")
    if type(data["build"]) is not int or data["build"] < 1:
        raise ValueError("version.json 'build' must be a positive integer")
    if not isinstance(data["min_macos"], str) or not MACOS_VERSION.fullmatch(data["min_macos"]):
        raise ValueError("version.json 'min_macos' must be X.Y or X.Y.Z with no leading zeros")
    if not isinstance(data["release_notes"], list) or not all(
        isinstance(item, str) for item in data["release_notes"]
    ):
        raise ValueError("version.json 'release_notes' must be a list of strings")
    return data


def handle_json_target(
    root: pathlib.Path, rel_path: str, expected_version: str, write: bool,
    field: str = "version",
) -> tuple[bool, list[str]]:
    path = root / rel_path
    if not path.is_file():
        return False, [f"{rel_path}: file not found"]
    data = json.loads(path.read_text(encoding="utf-8"))
    *parents, key = field.split(".")
    obj = data
    for parent in parents:
        if not isinstance(obj, dict) or parent not in obj:
            return False, [f"{rel_path}: missing parent for {field}"]
        obj = obj[parent]
    if not isinstance(obj, dict):
        return False, [f"{rel_path}: invalid parent for {field}"]
    actual = obj.get(key)
    if actual == expected_version:
        return True, []
    if write:
        obj[key] = expected_version
        path.write_text(json.dumps(data, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        return True, [f"{rel_path}: updated {field} {actual!r} -> {expected_version!r}"]
    return False, [f"{rel_path}: {field}={actual!r}, expected {expected_version!r}"]


def _find_cargo_package_version(text: str) -> tuple[re.Match[str] | None, int, int]:
    pkg_match = re.search(r"(?m)^\[package\]\s*$", text)
    if not pkg_match:
        return None, -1, -1
    section_start = pkg_match.end()
    next_section = re.search(r"(?m)^\[[^\]]+\]\s*$", text[section_start:])
    section_end = section_start + next_section.start() if next_section else len(text)
    section_body = text[section_start:section_end]
    ver_match = re.search(r'(?m)^(version\s*=\s*)"([^"]*)"', section_body)
    return ver_match, section_start, section_end


def handle_cargo_toml(
    root: pathlib.Path, expected_version: str, write: bool
) -> tuple[bool, list[str]]:
    path = root / CARGO_TOML_TARGET
    if not path.is_file():
        return False, [f"{CARGO_TOML_TARGET}: file not found"]
    text = path.read_text(encoding="utf-8")
    ver_match, section_start, section_end = _find_cargo_package_version(text)
    if ver_match is None:
        return False, [f"{CARGO_TOML_TARGET}: [package] version not found"]
    actual = ver_match.group(2)
    if actual == expected_version:
        return True, []
    if write:
        section_body = text[section_start:section_end]
        updated_body = (
            section_body[: ver_match.start()]
            + f'{ver_match.group(1)}"{expected_version}"'
            + section_body[ver_match.end() :]
        )
        path.write_text(text[:section_start] + updated_body + text[section_end:], encoding="utf-8")
        return True, [f"{CARGO_TOML_TARGET}: updated [package] version {actual!r} -> {expected_version!r}"]
    return False, [f"{CARGO_TOML_TARGET}: [package] version={actual!r}, expected {expected_version!r}"]


def handle_cargo_lock(
    root: pathlib.Path, expected_version: str, write: bool
) -> tuple[bool, list[str]]:
    path = root / CARGO_LOCK_TARGET
    if not path.is_file():
        return False, [f"{CARGO_LOCK_TARGET}: file not found"]
    text = path.read_text(encoding="utf-8")
    # Cargo emits these fields in order. Refuse ambiguous entries rather than
    # rewriting another crate that happens to have the same version.
    entries = list(re.finditer(
        r'(?m)^\[\[package\]\]\nname = "homeroll-desktop"\nversion = "([^"\n]*)"$', text
    ))
    if len(entries) != 1:
        return False, [f"{CARGO_LOCK_TARGET}: expected one homeroll-desktop package"]
    match = entries[0]
    actual = match.group(1)
    if actual == expected_version:
        return True, []
    if write:
        updated = text[:match.start(1)] + expected_version + text[match.end(1):]
        path.write_text(updated, encoding="utf-8")
        return True, [f"{CARGO_LOCK_TARGET}: updated homeroll-desktop to {expected_version}"]
    return False, [f"{CARGO_LOCK_TARGET}: homeroll-desktop={actual!r}, expected {expected_version!r}"]


def handle_info_plist(
    root: pathlib.Path, expected_version: str, expected_build: str, write: bool
) -> tuple[bool, list[str]]:
    path = root / INFO_PLIST_TARGET
    if not path.is_file():
        return False, [f"{INFO_PLIST_TARGET}: file not found"]
    data = plistlib.loads(path.read_bytes())
    actual_ver = data.get("CFBundleShortVersionString")
    actual_build = data.get("CFBundleVersion")
    diffs: list[str] = []
    if actual_ver != expected_version:
        diffs.append(
            f"{INFO_PLIST_TARGET}: CFBundleShortVersionString={actual_ver!r}, expected {expected_version!r}"
        )
    if str(actual_build) != expected_build or actual_build is None:
        diffs.append(
            f"{INFO_PLIST_TARGET}: CFBundleVersion={actual_build!r}, expected {expected_build!r}"
        )
    if not diffs:
        return True, []
    if write:
        data["CFBundleShortVersionString"] = expected_version
        data["CFBundleVersion"] = expected_build
        rendered = plistlib.dumps(data, fmt=plistlib.FMT_XML, sort_keys=False)
        path.write_bytes(rendered)
        return True, [
            f"{INFO_PLIST_TARGET}: updated CFBundleShortVersionString={expected_version!r}, CFBundleVersion={expected_build!r}"
        ]
    return False, diffs


def _render_go_release_notes_block(notes: list[str], indent: str) -> str:
    if not notes:
        return ""
    lines = ["\n"]
    item_indent = indent + "\t"
    for note in notes:
        lines.append(f"{item_indent}{json.dumps(note, ensure_ascii=False)},\n")
    lines.append(indent)
    return "".join(lines)


def _generate_default_version_go(
    expected_version: str,
    expected_build: str,
    expected_min_macos: str,
    expected_notes: list[str],
) -> str:
    notes_lines = "\n".join(
        f"\t{json.dumps(note, ensure_ascii=False)}," for note in expected_notes
    )
    return (
        "package version\n\n"
        "// Single-source build metadata synchronized from repository version.json.\n"
        "// Version and Build can be overridden via Go -ldflags -X at build time.\n"
        "var (\n"
        f'\tVersion  = "{expected_version}"\n'
        f'\tBuild    = "{expected_build}"\n'
        f'\tMinMacOS = "{expected_min_macos}"\n'
        ")\n\n"
        "var ReleaseNotes = []string{\n"
        f"{notes_lines}\n"
        "}\n"
    )


def handle_go_version(
    root: pathlib.Path,
    expected_version: str,
    expected_build: str,
    expected_min_macos: str,
    expected_notes: list[str],
    write: bool,
) -> tuple[bool, list[str]]:
    path = root / GO_VERSION_TARGET
    if not path.is_file():
        if write:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(
                _generate_default_version_go(
                    expected_version, expected_build, expected_min_macos, expected_notes
                ),
                encoding="utf-8",
            )
            return True, [f"{GO_VERSION_TARGET}: created from version.json"]
        return False, [f"{GO_VERSION_TARGET}: file not found"]

    text = path.read_text(encoding="utf-8")
    diffs: list[str] = []

    scalar_specs = [
        ("Version", expected_version),
        ("Build", expected_build),
        ("MinMacOS", expected_min_macos),
    ]

    updated = text
    for field_name, expected_val in scalar_specs:
        pattern = re.compile(rf'(?m)^([ \t]*(?:(?:var|const)[ \t]+)?{field_name}[ \t]*=[ \t]*)"([^"]*)"')
        m = pattern.search(updated)
        if not m:
            diffs.append(f"{GO_VERSION_TARGET}: {field_name} assignment not found")
            continue
        actual_val = m.group(2)
        if actual_val != expected_val:
            diffs.append(f"{GO_VERSION_TARGET}: {field_name}={actual_val!r}, expected {expected_val!r}")
            if write:
                updated = (
                    updated[: m.start()]
                    + f'{m.group(1)}"{expected_val}"'
                    + updated[m.end() :]
                )

    notes_pattern = re.compile(
        r"(?s)^([ \t]*)(?:var[ \t]+)?ReleaseNotes[ \t]*=[ \t]*\[\]string\{(.*?)\}",
        re.MULTILINE,
    )
    nm = notes_pattern.search(updated)
    if not nm:
        diffs.append(f"{GO_VERSION_TARGET}: ReleaseNotes = []string{{...}} not found")
    else:
        indent = nm.group(1)
        body = nm.group(2)
        raw_literals = re.findall(r'"((?:\\.|[^"\\])*)"', body)
        actual_notes = [json.loads(f'"{lit}"') for lit in raw_literals]
        if actual_notes != expected_notes:
            diffs.append(
                f"{GO_VERSION_TARGET}: ReleaseNotes={actual_notes!r}, expected {expected_notes!r}"
            )
            if write:
                prefix_end = nm.start(2)
                suffix_start = nm.end(2)
                new_body = _render_go_release_notes_block(expected_notes, indent)
                updated = updated[:prefix_end] + new_body + updated[suffix_start:]

    if not diffs:
        return True, []
    if write:
        # Ensure we didn't have missing symbols that couldn't be replaced
        missing = [d for d in diffs if "not found" in d]
        if missing:
            return False, missing
        path.write_text(updated, encoding="utf-8")
        return True, [f"{GO_VERSION_TARGET}: synchronized from version.json"]
    return False, diffs


def sync_all(root: pathlib.Path, write: bool) -> tuple[bool, list[str]]:
    manifest = load_version_manifest(root)
    version = manifest["version"]
    build = str(manifest["build"])
    min_macos = manifest["min_macos"]
    release_notes = manifest["release_notes"]

    all_ok = True
    messages: list[str] = []

    for rel in JSON_VERSION_TARGETS:
        ok, msgs = handle_json_target(root, rel, version, write)
        all_ok = all_ok and ok
        messages.extend(msgs)

    ok, msgs = handle_json_target(root, RELEASE_CONFIG, min_macos, write, "bundle.macOS.minimumSystemVersion")
    all_ok = all_ok and ok
    messages.extend(msgs)

    ok, msgs = handle_cargo_lock(root, version, write)
    all_ok = all_ok and ok
    messages.extend(msgs)

    ok, msgs = handle_cargo_toml(root, version, write)
    all_ok = all_ok and ok
    messages.extend(msgs)

    ok, msgs = handle_info_plist(root, version, build, write)
    all_ok = all_ok and ok
    messages.extend(msgs)

    ok, msgs = handle_go_version(root, version, build, min_macos, release_notes, write)
    all_ok = all_ok and ok
    messages.extend(msgs)

    return all_ok, messages


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Check or synchronize RollMori version metadata from version.json"
    )
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument(
        "--check",
        action="store_true",
        help="Verify all 10 targets match version.json (exit 1 on mismatch)",
    )
    mode.add_argument(
        "--write",
        action="store_true",
        help="Update all 10 targets from version.json",
    )
    parser.add_argument(
        "--root",
        type=pathlib.Path,
        default=pathlib.Path(__file__).resolve().parent.parent,
        help="Repository root path (defaults to parent of scripts/)",
    )
    args = parser.parse_args(argv)

    root = args.root.resolve()
    try:
        manifest = load_version_manifest(root)
        ok, messages = sync_all(root, write=args.write)
    except Exception as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1

    if args.check:
        if ok:
            print(
                f"OK: all 10 version targets match version.json "
                f"(v{manifest['version']} build {manifest['build']}, min_macos {manifest['min_macos']})"
            )
            return 0
        print("VERSION MISMATCH detected against version.json:", file=sys.stderr)
        for msg in messages:
            print(f"  - {msg}", file=sys.stderr)
        print("Run `make sync-version` (python3 scripts/sync_version.py --write) to align.", file=sys.stderr)
        return 1

    if not ok:
        print("ERROR: failed to synchronize some targets:", file=sys.stderr)
        for msg in messages:
            print(f"  - {msg}", file=sys.stderr)
        return 1

    if messages:
        for msg in messages:
            print(f"  - {msg}")
    else:
        print("All 10 version targets are already up to date with version.json.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
