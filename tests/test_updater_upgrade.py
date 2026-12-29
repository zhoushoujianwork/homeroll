#!/usr/bin/env python3
"""End-to-end updater feed and isolated macOS signed-upgrade verification harness.

DeskLoop v0.5.1+ verification rules:
  - Reports `feed_checks` and `completed_upgrades` separately in JSON output.
  - Suite 1 (`feed_checks`, runs by default and under `--feed-only`):
      Spins up an isolated `homeroll-core serve` + controlled local HTTP feed +
      ephemeral Ed25519 keypair (`update-keygen` / `update-sign`) under /tmp and
      verifies current, newer signed, same-version higher-build, older downgrade,
      wrong channel, incompatible OS, invalid signature, offline retry, disabled
      auto-check + separate auto-download, coalesced concurrent checks, deferred
      install / install-on-quit toggles, and typed UI + MCP state exposure.
  - Suite 2 (`completed_upgrades`, runs under `--signed-upgrade` or automatically
      on macOS when a hidden-fixture-capable Dev app and a local signing identity
      are available):
      Clones `/Applications/HomeRoll Dev.app` into `/tmp/homeroll-upgrade-e2e.XXXXXX`
      under an isolated bundle ID (`com.homeroll.app.dev.upgradetest`), signs older
      (`0.8.9` Build `8`) and newer (`0.9.0` Build `9`) builds with the SAME bundle ID
      and SAME signing identity, seeds isolated SQLite + defaults preferences, and
      verifies BOTH:
        - Case A: Restart and Install (relaunch, Info.plist + live UIState readback,
          user data & preferences survival, same feed now reports `up_to_date`).
        - Case B: Install on Quit (stays running while armed, swaps cleanly on quit
          without relaunch, codesign --verify --deep --strict passes, relaunch readback
          confirms `0.9.0` Build `9`, user data & preferences survived, `up_to_date`).
      Always cleans up temporary `/tmp` test processes, isolated defaults domain,
      and `/tmp` directory without touching `/Applications/HomeRoll Dev.app`.
"""

from __future__ import annotations

import argparse
import base64
import concurrent.futures
import http.server
import json
import os
import pathlib
import platform
import plistlib
import re
import shutil
import signal
import socket
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import urllib.error
import urllib.request
import uuid
from typing import Any


ISOLATED_BUNDLE_ID = f"com.homeroll.app.dev.upgradetest.{uuid.uuid4().hex}"
OLD_VERSION = "0.8.9"
OLD_BUILD = 8
NEW_VERSION = "0.9.0"
NEW_BUILD = 9
SENTINEL_MEMBER = "UpgradeSentinel"
SENTINEL_PREF_KEY = "upgrade_sentinel_token"
SENTINEL_PREF_VAL = "keep-me-090"


def pick_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def detect_platform() -> str:
    sys_name = platform.system().lower()
    machine = platform.machine().lower()
    if sys_name == "darwin":
        arch = "aarch64" if machine in ("arm64", "aarch64") else "x86_64"
        return f"darwin-{arch}"
    if sys_name == "windows":
        arch = "aarch64" if machine in ("arm64", "aarch64") else "x86_64"
        return f"windows-{arch}"
    arch = "aarch64" if machine in ("arm64", "aarch64") else "x86_64"
    return f"linux-{arch}"


def get_staged_path(state: dict[str, Any]) -> str:
    return str(state.get("staged_artifact_path") or state.get("artifact_path") or "")


def get_staged_sha256(state: dict[str, Any]) -> str:
    return str(state.get("staged_sha256") or state.get("artifact_sha256") or "")


def get_installed_version(state: dict[str, Any]) -> str:
    return str(state.get("installed_version") or state.get("current_version") or "")


def http_json(
    base: str,
    method: str,
    path: str,
    payload: dict[str, Any] | None = None,
    timeout: float = 15.0,
) -> tuple[int, dict[str, Any]]:
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    req = urllib.request.Request(
        base + path,
        data=data,
        method=method,
        headers={"Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8")
            return resp.status, json.loads(raw) if raw else {}
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8", errors="replace")
        try:
            body = json.loads(raw)
        except Exception:
            body = {"raw": raw}
        return exc.code, body


def mcp_unix_call(sock_path: str, req: dict[str, Any], timeout: float = 10.0) -> dict[str, Any]:
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
        s.settimeout(timeout)
        s.connect(sock_path)
        s.sendall((json.dumps(req) + "\n").encode("utf-8"))
        buf = b""
        while not buf.endswith(b"\n"):
            chunk = s.recv(65536)
            if not chunk:
                break
            buf += chunk
        return json.loads(buf.decode("utf-8"))


def wait_core_healthy(base: str, timeout_sec: float = 10.0) -> None:
    deadline = time.monotonic() + timeout_sec
    while time.monotonic() < deadline:
        try:
            code, body = http_json(base, "GET", "/health", timeout=2.0)
            if code == 200 and body.get("status") == "ok":
                return
        except Exception:
            pass
        time.sleep(0.1)
    raise RuntimeError(f"homeroll-core at {base} did not become healthy within {timeout_sec}s")


def run_update_keygen(core_bin: pathlib.Path) -> tuple[str, str]:
    proc = subprocess.run(
        [str(core_bin), "update-keygen"],
        capture_output=True,
        text=True,
        check=True,
    )
    data = json.loads(proc.stdout)
    pub = data.get("public_key") or data.get("publicKey")
    priv = data.get("private_key") or data.get("privateKey")
    if not pub or not priv:
        raise RuntimeError(f"unexpected update-keygen output: {data}")
    return str(pub), str(priv)


def build_signed_feed(
    core_bin: pathlib.Path,
    *,
    private_key: str,
    artifact_path: pathlib.Path,
    version: str,
    build: int,
    channel: str,
    platform_key: str,
    artifact_url: str,
    min_os: str,
    notes: list[str] | None = None,
) -> dict[str, Any]:
    notes_arg = "||".join(notes) if notes else f"Controlled test release v{version} build {build}"
    proc = subprocess.run(
        [
            str(core_bin),
            "update-sign",
            "--key",
            private_key,
            "--file",
            str(artifact_path),
            "--version",
            version,
            "--build",
            str(build),
            "--channel",
            channel,
            "--platform",
            platform_key,
            "--url",
            artifact_url,
            "--min-os",
            min_os,
            "--notes",
            notes_arg,
        ],
        capture_output=True,
        text=True,
        check=True,
    )
    feed = json.loads(proc.stdout)
    if "platforms" not in feed or platform_key not in feed["platforms"]:
        raise RuntimeError(f"unexpected update-sign feed JSON: {feed}")
    return feed


class ControlledFeedServer:
    """Thread-safe local HTTP server serving controlled update feeds and artifacts."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self.feed_payload: dict[str, Any] = {}
        self.feed_status: int = 200
        self.feed_delay_sec: float = 0.0
        self.feed_hits: int = 0
        self.artifacts: dict[str, bytes] = {}
        self.port = pick_free_port()
        parent = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, format: str, *args: Any) -> None:  # noqa: A002
                return

            def do_GET(self) -> None:  # noqa: N802
                path = self.path.split("?", 1)[0]
                if path == "/latest.json":
                    with parent._lock:
                        parent.feed_hits += 1
                        delay = parent.feed_delay_sec
                        status = parent.feed_status
                        payload = dict(parent.feed_payload)
                    if delay > 0:
                        time.sleep(delay)
                    if status != 200:
                        body = json.dumps({"error": f"simulated HTTP {status}"}).encode("utf-8")
                        self.send_response(status)
                        self.send_header("Content-Type", "application/json")
                        self.send_header("Content-Length", str(len(body)))
                        self.end_headers()
                        self.wfile.write(body)
                        return
                    body = json.dumps(payload).encode("utf-8")
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                    return

                if path.startswith("/artifacts/"):
                    name = path[len("/artifacts/") :]
                    with parent._lock:
                        blob = parent.artifacts.get(name)
                    if blob is None:
                        self.send_response(404)
                        self.end_headers()
                        return
                    self.send_response(200)
                    self.send_header("Content-Type", "application/gzip")
                    self.send_header("Content-Length", str(len(blob)))
                    self.end_headers()
                    self.wfile.write(blob)
                    return

                self.send_response(404)
                self.end_headers()

        self._server = http.server.ThreadingHTTPServer(("127.0.0.1", self.port), Handler)
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)

    @property
    def base_url(self) -> str:
        return f"http://127.0.0.1:{self.port}"

    @property
    def feed_url(self) -> str:
        return f"{self.base_url}/latest.json"

    def start(self) -> None:
        self._thread.start()

    def stop(self) -> None:
        self._server.shutdown()
        self._server.server_close()

    def reset_hits(self) -> None:
        with self._lock:
            self.feed_hits = 0

    def get_hits(self) -> int:
        with self._lock:
            return self.feed_hits

    def set_feed(
        self,
        payload: dict[str, Any],
        status: int = 200,
        delay_sec: float = 0.0,
    ) -> None:
        with self._lock:
            self.feed_payload = payload
            self.feed_status = status
            self.feed_delay_sec = delay_sec

    def put_artifact(self, name: str, data: bytes) -> str:
        with self._lock:
            self.artifacts[name] = data
        return f"{self.base_url}/artifacts/{name}"


def make_dummy_archive(path: pathlib.Path, content: bytes = b"homeroll-test-bundle-payload") -> None:
    src_dir = path.parent / f"_dummy_{path.stem}"
    src_dir.mkdir(parents=True, exist_ok=True)
    marker = src_dir / "payload.txt"
    marker.write_bytes(content)
    with tarfile.open(path, "w:gz") as tf:
        tf.add(marker, arcname="HomeRoll.app/Contents/Resources/payload.txt")


def tamper_signature(sig_b64: str) -> str:
    raw = bytearray(base64.b64decode(sig_b64))
    if not raw:
        raw = bytearray(64)
    raw[0] ^= 0xFF
    return base64.b64encode(bytes(raw)).decode("ascii")


def run_feed_checks(core_bin: pathlib.Path) -> dict[str, Any]:
    """Suite 1: Controlled feed & core updater verification."""
    cases: dict[str, dict[str, Any]] = {}
    feed = ControlledFeedServer()
    feed.start()
    plat = detect_platform()

    try:
        with tempfile.TemporaryDirectory(prefix="homeroll-feed-e2e.") as td:
            tmp = pathlib.Path(td)
            pub_key, priv_key = run_update_keygen(core_bin)
            artifact_path = tmp / "HomeRoll-0.9.1-test.app.tar.gz"
            make_dummy_archive(artifact_path)
            artifact_url = feed.put_artifact(artifact_path.name, artifact_path.read_bytes())

            db_path = tmp / "ledger.db"
            sock_path = str(tmp / "bridge.sock")
            port = pick_free_port()
            base = f"http://127.0.0.1:{port}"

            env = os.environ.copy()
            env["HOMEROLL_CHANNEL"] = "dev"
            env["HOMEROLL_UPDATE_PUBLIC_KEY"] = pub_key
            env["HOMEROLL_UPDATE_FEED_URL"] = feed.feed_url
            env["HOMEROLL_MOBILE_DISABLE_LAN"] = "1"
            env["HOMEROLL_MOBILE_ADDR"] = "off"

            proc = subprocess.Popen(
                [
                    str(core_bin),
                    "serve",
                    "--db",
                    str(db_path),
                    "--addr",
                    f"127.0.0.1:{port}",
                    "--mcp-socket",
                    sock_path,
                ],
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
            )
            try:
                wait_core_healthy(base)

                def configure(**overrides: Any) -> dict[str, Any]:
                    cfg: dict[str, Any] = {
                        "installed_version": "0.9.0",
                        "installed_build": 9,
                        "current_version": "0.9.0",
                        "current_build": 9,
                        "channel": "dev",
                        "platform": plat,
                        "os_version": "15.0",
                        "bundle_id": "com.homeroll.app.dev",
                        "feed_url": feed.feed_url,
                        "public_key": pub_key,
                        "auto_check": True,
                        "auto_download": False,
                    }
                    cfg.update(overrides)
                    code, body = http_json(base, "POST", "/api/updater/config", cfg)
                    assert code == 200, f"configure updater failed: {code} {body}"
                    return body

                configure()

                # 1. Current build -> up_to_date
                feed.set_feed(
                    build_signed_feed(
                        core_bin,
                        private_key=priv_key,
                        artifact_path=artifact_path,
                        version="0.9.0",
                        build=9,
                        channel="dev",
                        platform_key=plat,
                        artifact_url=artifact_url,
                        min_os="13.0",
                    )
                )
                code, st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert code == 200 and st.get("phase") == "up_to_date", f"current build expected up_to_date: {code} {st}"
                cases["current_build_up_to_date"] = {"passed": True, "phase": st["phase"]}

                # 2. Newer signed build -> available -> download -> ready (SHA-256 + Ed25519 verified)
                newer_feed = build_signed_feed(
                    core_bin,
                    private_key=priv_key,
                    artifact_path=artifact_path,
                    version="0.9.1",
                    build=10,
                    channel="dev",
                    platform_key=plat,
                    artifact_url=artifact_url,
                    min_os="13.0",
                )
                expected_sha = newer_feed["platforms"][plat]["sha256"]
                feed.set_feed(newer_feed)
                code, st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert (
                    code == 200
                    and st.get("phase") == "available"
                    and st.get("target_version") == "0.9.1"
                    and st.get("target_build") == 10
                ), f"newer build check failed: {code} {st}"
                assert not get_staged_path(st), f"auto_download=false should not pre-download: {st}"

                code, dl = http_json(base, "POST", "/api/updater/download", {"wait": True})
                staged_path = get_staged_path(dl)
                assert (
                    code == 200
                    and dl.get("phase") == "ready"
                    and dl.get("signature_verified") is not False
                    and get_staged_sha256(dl) == expected_sha
                    and staged_path
                    and pathlib.Path(staged_path).is_file()
                ), f"newer signed download failed: {code} {dl}"
                cases["newer_signed_build_ready"] = {
                    "passed": True,
                    "target_version": dl["target_version"],
                    "target_build": dl["target_build"],
                    "sha256_verified": True,
                    "signature_verified": True,
                }

                # 3. Same version higher build -> available
                feed.set_feed(
                    build_signed_feed(
                        core_bin,
                        private_key=priv_key,
                        artifact_path=artifact_path,
                        version="0.9.0",
                        build=10,
                        channel="dev",
                        platform_key=plat,
                        artifact_url=artifact_url,
                        min_os="13.0",
                    )
                )
                code, st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert (
                    code == 200
                    and st.get("phase") == "available"
                    and st.get("target_version") == "0.9.0"
                    and st.get("target_build") == 10
                ), f"same version higher build failed: {code} {st}"
                cases["same_version_higher_build"] = {
                    "passed": True,
                    "target_version": st["target_version"],
                    "target_build": st["target_build"],
                }

                # 4. Older build -> up_to_date (rejected downgrade)
                feed.set_feed(
                    build_signed_feed(
                        core_bin,
                        private_key=priv_key,
                        artifact_path=artifact_path,
                        version="0.8.9",
                        build=8,
                        channel="dev",
                        platform_key=plat,
                        artifact_url=artifact_url,
                        min_os="13.0",
                    )
                )
                code, st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert code == 200 and st.get("phase") == "up_to_date", f"older build downgrade not rejected: {code} {st}"
                cases["older_build_rejected_downgrade"] = {"passed": True, "phase": st["phase"]}

                # 5. Wrong channel -> error_code == "wrong_channel"
                feed.set_feed(
                    build_signed_feed(
                        core_bin,
                        private_key=priv_key,
                        artifact_path=artifact_path,
                        version="0.9.2",
                        build=11,
                        channel="release",
                        platform_key=plat,
                        artifact_url=artifact_url,
                        min_os="13.0",
                    )
                )
                code, st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert (
                    st.get("phase") == "error" and st.get("error_code") == "wrong_channel"
                ), f"wrong channel not rejected: {code} {st}"
                cases["wrong_channel_rejected"] = {"passed": True, "error_code": st["error_code"]}

                # 6. Incompatible OS -> error_code == "incompatible_os"
                feed.set_feed(
                    build_signed_feed(
                        core_bin,
                        private_key=priv_key,
                        artifact_path=artifact_path,
                        version="0.9.2",
                        build=11,
                        channel="dev",
                        platform_key=plat,
                        artifact_url=artifact_url,
                        min_os="99.0",
                    )
                )
                code, st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert (
                    st.get("phase") == "error" and st.get("error_code") == "incompatible_os"
                ), f"incompatible OS not rejected: {code} {st}"
                cases["incompatible_os_rejected"] = {"passed": True, "error_code": st["error_code"]}

                # 7. Invalidly signed build -> error_code == "invalid_signature", staged file absent
                bad_artifact = tmp / "HomeRoll-0.9.2-badsig.app.tar.gz"
                make_dummy_archive(bad_artifact, b"tampered-or-bad-sig-payload")
                bad_url = feed.put_artifact(bad_artifact.name, bad_artifact.read_bytes())
                bad_feed = build_signed_feed(
                    core_bin,
                    private_key=priv_key,
                    artifact_path=bad_artifact,
                    version="0.9.2",
                    build=11,
                    channel="dev",
                    platform_key=plat,
                    artifact_url=bad_url,
                    min_os="13.0",
                )
                bad_feed["platforms"][plat]["signature"] = tamper_signature(
                    bad_feed["platforms"][plat]["signature"]
                )
                feed.set_feed(bad_feed)
                code, st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert code == 200 and st.get("phase") == "available", f"badsig pre-check failed: {code} {st}"
                code, bad_dl = http_json(base, "POST", "/api/updater/download", {"wait": True})
                assert (
                    bad_dl.get("phase") == "error"
                    and bad_dl.get("error_code") == "invalid_signature"
                ), f"invalid signature not rejected: {code} {bad_dl}"
                bad_staged = get_staged_path(bad_dl)
                assert not bad_staged or not pathlib.Path(bad_staged).exists(), (
                    f"invalidly signed staged artifact must not exist: {bad_staged}"
                )
                cases["invalid_signature_rejected"] = {
                    "passed": True,
                    "error_code": bad_dl["error_code"],
                    "staged_absent": True,
                }

                # 8. Offline retry (503 -> error -> recover -> available)
                feed.set_feed(newer_feed, status=503)
                _, err_st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert err_st.get("phase") == "error", f"503 offline check should report error: {err_st}"

                feed.set_feed(newer_feed, status=200)
                code, rec_st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert code == 200 and rec_st.get("phase") == "available", f"offline retry did not recover: {code} {rec_st}"
                cases["offline_retry_recovers"] = {
                    "passed": True,
                    "offline_phase": err_st["phase"],
                    "recovered_phase": rec_st["phase"],
                }

                # 9. Disabled automatic checks (auto_check: false) + separate auto_download: false
                cfg_st = configure(auto_check=False, auto_download=False)
                assert cfg_st.get("auto_check") is False and cfg_st.get("auto_download") is False, cfg_st
                feed.reset_hits()
                _, bg_st = http_json(base, "POST", "/api/updater/check", {"manual": False, "force": False})
                assert feed.get_hits() == 0, f"auto_check=false should skip non-manual check (hits={feed.get_hits()}, state={bg_st})"
                code, man_st = http_json(base, "POST", "/api/updater/check", {"manual": True, "force": True})
                assert (
                    code == 200
                    and feed.get_hits() == 1
                    and man_st.get("phase") == "available"
                    and not get_staged_path(man_st)
                ), f"manual check under auto_check=false/auto_download=false failed: {code} {man_st}"
                configure(auto_check=True, auto_download=False)
                cases["disabled_auto_check_and_separate_auto_download"] = {
                    "passed": True,
                    "background_hits": 0,
                    "manual_hits": 1,
                }

                # 10. Duplicate concurrent POST /api/updater/check calls coalesce (server hit count == 1)
                feed.set_feed(newer_feed, status=200, delay_sec=0.35)
                feed.reset_hits()
                with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
                    futs = [
                        pool.submit(
                            http_json,
                            base,
                            "POST",
                            "/api/updater/check",
                            {"manual": True, "force": True},
                        )
                        for _ in range(3)
                    ]
                    results = [f.result() for f in futs]
                feed.set_feed(newer_feed, status=200, delay_sec=0.0)
                hits = feed.get_hits()
                assert hits == 1, f"expected coalesced concurrent checks to hit feed once, got {hits}: {results}"
                assert all(c == 200 and r.get("phase") == "available" for c, r in results), results
                cases["duplicate_concurrent_checks_coalesced"] = {
                    "passed": True,
                    "concurrent_requests": len(results),
                    "server_hits": hits,
                }

                # 11. Deferred installation + install_on_quit toggle
                code, dl = http_json(base, "POST", "/api/updater/download", {"wait": True})
                assert code == 200 and dl.get("phase") == "ready", dl
                code, def_st = http_json(base, "POST", "/api/updater/defer", {"version": "0.9.1"})
                assert code == 200 and def_st.get("deferred_version") == "0.9.1", f"defer failed: {code} {def_st}"
                code, arm_st = http_json(base, "POST", "/api/updater/install-on-quit", {"enabled": True})
                assert code == 200 and arm_st.get("install_on_quit") is True, f"install-on-quit enable failed: {code} {arm_st}"
                code, disarm_st = http_json(base, "POST", "/api/updater/install-on-quit", {"enabled": False})
                assert code == 200 and disarm_st.get("install_on_quit") is False, f"install-on-quit disable failed: {code} {disarm_st}"
                cases["deferred_install_and_install_on_quit"] = {
                    "passed": True,
                    "deferred_version": def_st["deferred_version"],
                }

                # 12. Typed state exposure via GET /api/ui/state & MCP tools
                code, ui_state = http_json(base, "GET", "/api/ui/state")
                assert code == 200 and isinstance(ui_state.get("updater"), dict), f"GET /api/ui/state missing updater: {code} {ui_state}"
                assert get_installed_version(ui_state["updater"]) == "0.9.0", ui_state["updater"]
                assert ui_state["updater"].get("target_version") == "0.9.1", ui_state["updater"]

                mcp_upd = mcp_unix_call(
                    sock_path,
                    {
                        "jsonrpc": "2.0",
                        "id": 101,
                        "method": "tools/call",
                        "params": {"name": "homeroll_get_update_state", "arguments": {}},
                    },
                )
                assert "error" not in mcp_upd, mcp_upd
                mcp_upd_payload = json.loads(mcp_upd["result"]["content"][0]["text"])
                assert mcp_upd_payload.get("target_version") == "0.9.1", mcp_upd_payload

                mcp_ui = mcp_unix_call(
                    sock_path,
                    {
                        "jsonrpc": "2.0",
                        "id": 102,
                        "method": "tools/call",
                        "params": {"name": "homeroll_get_ui_state", "arguments": {}},
                    },
                )
                assert "error" not in mcp_ui, mcp_ui
                mcp_ui_payload = json.loads(mcp_ui["result"]["content"][0]["text"])
                assert isinstance(mcp_ui_payload.get("updater"), dict), mcp_ui_payload

                cases["typed_ui_and_mcp_state_exposure"] = {
                    "passed": True,
                    "ui_phase": ui_state["updater"].get("phase"),
                    "mcp_phase": mcp_upd_payload.get("phase"),
                }

                return {
                    "status": "passed",
                    "passed": len(cases),
                    "total": len(cases),
                    "cases": cases,
                }
            finally:
                proc.terminate()
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
    finally:
        feed.stop()


def find_macos_signing_identity() -> str | None:
    explicit = os.environ.get("DEV_SIGN_IDENTITY", "").strip()
    if explicit:
        return explicit
    if sys.platform != "darwin":
        return None
    proc = subprocess.run(
        ["security", "find-identity", "-v", "-p", "codesigning"],
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        return None
    dev_id: str | None = None
    apple_dev: str | None = None
    for line in proc.stdout.splitlines():
        m = re.search(r'"([^"]+)"', line)
        if not m:
            continue
        ident = m.group(1)
        if ident.startswith("Developer ID Application:"):
            dev_id = ident
        elif ident.startswith("Apple Development:"):
            apple_dev = ident
    return dev_id or apple_dev


def set_plist_string(plist_path: pathlib.Path, key: str, value: str) -> None:
    res = subprocess.run(
        ["/usr/libexec/PlistBuddy", "-c", f"Set :{key} {value}", str(plist_path)],
        capture_output=True,
        text=True,
    )
    if res.returncode != 0:
        subprocess.run(
            ["/usr/libexec/PlistBuddy", "-c", f"Add :{key} string {value}", str(plist_path)],
            check=True,
            capture_output=True,
            text=True,
        )


def read_bundle_version_info(app_path: pathlib.Path) -> tuple[str, int, str, str]:
    data = plistlib.loads((app_path / "Contents" / "Info.plist").read_bytes())
    ver = str(data.get("CFBundleShortVersionString", ""))
    build = int(str(data.get("CFBundleVersion", "0")))
    bundle_id = str(data.get("CFBundleIdentifier", ""))
    channel = str(data.get("HomeRollChannel", ""))
    return ver, build, bundle_id, channel


def prepare_signed_bundle(
    src_app: pathlib.Path,
    dst_app: pathlib.Path,
    *,
    bundle_id: str,
    version: str,
    build: int,
    channel: str,
    sign_identity: str,
) -> None:
    from quiet_fixture import prepare_bundle

    if pathlib.Path("/tmp").resolve() not in dst_app.resolve().parent.parents or dst_app.is_symlink():
        raise RuntimeError("Only disposable bundles inside a private /tmp directory are allowed")
    if dst_app.exists():
        shutil.rmtree(dst_app)
    shutil.copytree(src_app, dst_app, symlinks=True)
    plist_path = dst_app / "Contents" / "Info.plist"
    set_plist_string(plist_path, "CFBundleIdentifier", bundle_id)
    set_plist_string(plist_path, "CFBundleShortVersionString", version)
    set_plist_string(plist_path, "CFBundleVersion", str(build))
    set_plist_string(plist_path, "HomeRollChannel", channel)
    prepare_bundle(dst_app)
    subprocess.run(["xattr", "-cr", str(dst_app)], capture_output=True)

    helper = dst_app / "Contents" / "MacOS" / "homeroll-vision-tagger"
    if helper.is_file():
        subprocess.run(
            ["codesign", "--force", "--sign", sign_identity, str(helper)],
            check=True,
            capture_output=True,
            text=True,
        )
    subprocess.run(
        ["codesign", "--force", "--sign", sign_identity, "--identifier", bundle_id, str(dst_app)],
        check=True,
        capture_output=True,
        text=True,
    )
    subprocess.run(
        ["codesign", "--verify", "--deep", "--strict", str(dst_app)],
        check=True,
        capture_output=True,
        text=True,
    )


def find_running_pids_for_bundle(app_path: pathlib.Path) -> list[int]:
    # Never match a shell or some other process that mentions our path in an argument.
    marker = r"^(/private)?" + re.escape(str(app_path / "Contents" / "MacOS") + "/")
    proc = subprocess.run(["pgrep", "-f", marker], capture_output=True, text=True)
    if proc.returncode != 0:
        return []
    pids: list[int] = []
    for line in proc.stdout.splitlines():
        line = line.strip()
        if line.isdigit():
            pids.append(int(line))
    return pids


def terminate_bundle_processes(app_path: pathlib.Path) -> None:
    pids = find_running_pids_for_bundle(app_path)
    for pid in pids:
        try:
            os.kill(pid, signal.SIGTERM)
        except OSError:
            pass
    deadline = time.monotonic() + 5.0
    while time.monotonic() < deadline and find_running_pids_for_bundle(app_path):
        time.sleep(0.1)
    for pid in find_running_pids_for_bundle(app_path):
        try:
            os.kill(pid, signal.SIGKILL)
        except OSError:
            pass


def wait_ui_version(
    base: str, expected_version: str, expected_build: int, *, sock_path: str,
    bundle_id: str, timeout_sec: float = 25.0
) -> dict[str, Any]:
    deadline = time.monotonic() + timeout_sec
    last: dict[str, Any] = {}
    last_err = ""
    while time.monotonic() < deadline:
        try:
            code, ui = http_json(base, "GET", "/api/ui/state", timeout=3.0)
            if code == 200:
                last = ui
                last_err = ""
                if (
                    ui.get("app_version") == expected_version
                    and int(ui.get("app_build") or 0) == expected_build
                    and ui.get("bundle_id") == bundle_id
                    and ui.get("connected_ui") == 1
                ):
                    reply = mcp_unix_call(sock_path, {
                        "jsonrpc": "2.0", "id": 101, "method": "tools/call",
                        "params": {"name": "homeroll_get_ui_state", "arguments": {}},
                    }, timeout=3)
                    state = json.loads(reply["result"]["content"][0]["text"])
                    if all(state.get(k) == ui[k] for k in
                           ("bundle_id", "app_version", "app_build", "connected_ui")):
                        return ui
                    last_err = "MCP endpoint does not match isolated HTTP UI"
            else:
                last_err = f"http {code}: {ui}"
        except Exception as exc:
            last_err = f"{type(exc).__name__}: {exc}"
        time.sleep(0.25)
    raise RuntimeError(
        f"timed out waiting for live UIState version={expected_version} build={expected_build} connected_ui=1 bundle={bundle_id}; last={last}; last_err={last_err}"
    )


def upgrade_environment(
    app_path: pathlib.Path,
    *,
    core_url: str,
    db_path: pathlib.Path,
    sock_path: str,
    core_bin: pathlib.Path,
) -> dict[str, str]:
    from quiet_fixture import isolated_env

    env = os.environ.copy()
    env["HOMEROLL_CORE_URL"] = core_url
    env["HOMEROLL_DB"] = str(db_path)
    env["HOMEROLL_MCP_SOCKET"] = sock_path
    env["HOMEROLL_CORE_BIN"] = str(core_bin)
    env["HOMEROLL_TEST_RELAUNCH"] = "1"
    env["HOMEROLL_VERIFY_QUIT_FILE"] = str(db_path.parent / "quit-request")
    return isolated_env(env, app_path)


def launch_isolated_app(app_path: pathlib.Path, env: dict[str, str]) -> subprocess.Popen[bytes]:
    plist = plistlib.loads((app_path / "Contents" / "Info.plist").read_bytes())
    exe_path = app_path / "Contents" / "MacOS" / plist["CFBundleExecutable"]
    return subprocess.Popen(
        [str(exe_path)],
        env=env,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )


def trigger_app_action(sock_path: str, action: str, req_id: int) -> dict[str, Any]:
    resp = mcp_unix_call(
        sock_path,
        {
            "jsonrpc": "2.0",
            "id": req_id,
            "method": "tools/call",
            "params": {
                "name": "homeroll_trigger_app_action",
                "arguments": {"action": action},
            },
        },
    )
    if "error" in resp:
        raise RuntimeError(f"MCP action {action!r} failed: {resp}")
    return resp


def verify_user_data_and_prefs_survived(base: str, env: dict[str, str]) -> None:
    code, members = http_json(base, "GET", "/api/members")
    assert code == 200, f"GET /api/members failed: {code} {members}"
    names = [m.get("name") for m in members.get("members", [])]
    assert SENTINEL_MEMBER in names, f"SQLite user data lost across upgrade: {members}"

    pref = subprocess.run(
        ["defaults", "read", ISOLATED_BUNDLE_ID, SENTINEL_PREF_KEY], env=env,
        capture_output=True,
        text=True,
    )
    assert pref.returncode == 0 and pref.stdout.strip() == SENTINEL_PREF_VAL, (
        f"isolated defaults preference lost across upgrade: rc={pref.returncode} out={pref.stdout!r}"
    )


def run_signed_upgrade_tests(
    core_bin: pathlib.Path, dev_app: pathlib.Path, sign_identity: str
) -> dict[str, Any]:
    """Suite 2: Isolated macOS signed-upgrade verification (Restart-and-Install + Install-on-Quit)."""
    from quiet_fixture import QuietGuard

    with QuietGuard(ISOLATED_BUNDLE_ID) as guard:
        result = _run_hidden_upgrades(core_bin, dev_app, sign_identity)
    result["quiet_verification"] = guard.report
    return result


def _run_hidden_upgrades(
    core_bin: pathlib.Path, dev_app: pathlib.Path, sign_identity: str
) -> dict[str, Any]:
    feed = ControlledFeedServer()
    feed.start()
    plat = detect_platform()
    cases: dict[str, dict[str, Any]] = {}

    tmp_dir = pathlib.Path(tempfile.mkdtemp(prefix="homeroll-upgrade-e2e.", dir="/tmp"))
    install_app = tmp_dir / "install" / "HomeRoll UpgradeTest.app"
    core_proc: subprocess.Popen[bytes] | None = None
    app_env = None

    try:
        pub_key, priv_key = run_update_keygen(core_bin)

        # Build newer target bundle (0.9.0 Build 9) with SAME isolated bundle ID & signing identity
        target_dir = tmp_dir / "target_build"
        target_app = target_dir / "HomeRoll UpgradeTest.app"
        prepare_signed_bundle(
            dev_app,
            target_app,
            bundle_id=ISOLATED_BUNDLE_ID,
            version=NEW_VERSION,
            build=NEW_BUILD,
            channel="dev",
            sign_identity=sign_identity,
        )
        archive_name = f"HomeRoll-{NEW_VERSION}-{plat}.app.tar.gz"
        archive_path = tmp_dir / archive_name
        subprocess.run(
            ["tar", "-czf", str(archive_path), "-C", str(target_dir), target_app.name],
            check=True,
            capture_output=True,
            text=True,
        )
        artifact_url = feed.put_artifact(archive_name, archive_path.read_bytes())
        signed_feed = build_signed_feed(
            core_bin,
            private_key=priv_key,
            artifact_path=archive_path,
            version=NEW_VERSION,
            build=NEW_BUILD,
            channel="dev",
            platform_key=plat,
            artifact_url=artifact_url,
            min_os="13.0",
        )
        feed.set_feed(signed_feed)

        # Start isolated homeroll-core serve
        db_path = tmp_dir / "upgrade-ledger.db"
        sock_path = str(tmp_dir / "upgrade-bridge.sock")
        core_port = pick_free_port()
        core_base = f"http://127.0.0.1:{core_port}"

        prepare_signed_bundle(
            dev_app,
            install_app,
            bundle_id=ISOLATED_BUNDLE_ID,
            version=OLD_VERSION,
            build=OLD_BUILD,
            channel="dev",
            sign_identity=sign_identity,
        )
        app_env = upgrade_environment(
            install_app,
            core_url=core_base,
            db_path=db_path,
            sock_path=sock_path,
            core_bin=core_bin,
        )
        core_env = app_env.copy()
        core_env["HOMEROLL_CHANNEL"] = "dev"
        core_env["HOMEROLL_UPDATE_PUBLIC_KEY"] = pub_key
        core_env["HOMEROLL_UPDATE_FEED_URL"] = feed.feed_url

        core_proc = subprocess.Popen(
            [
                str(core_bin),
                "serve",
                "--db",
                str(db_path),
                "--addr",
                f"127.0.0.1:{core_port}",
                "--mcp-socket",
                sock_path,
            ],
            env=core_env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        wait_core_healthy(core_base)
        if core_proc.poll() is not None or not pathlib.Path(sock_path).is_socket():
            raise RuntimeError("Isolated updater Core failed to bind its own endpoints")

        # Seed isolated SQLite ledger entry & macOS defaults preference BEFORE upgrade
        code, mem = http_json(
            core_base, "POST", "/api/members", {"name": SENTINEL_MEMBER, "role": "member"}
        )
        assert code == 200 and mem.get("name") == SENTINEL_MEMBER, f"seed member failed: {code} {mem}"
        subprocess.run(
            ["defaults", "write", ISOLATED_BUNDLE_ID, SENTINEL_PREF_KEY, "-string", SENTINEL_PREF_VAL], env=app_env,
            check=True,
            capture_output=True,
            text=True,
        )

        # --- Case A: Restart and Install ---
        app_proc_a = launch_isolated_app(install_app, app_env)
        old_pid = app_proc_a.pid
        wait_ui_version(core_base, OLD_VERSION, OLD_BUILD, sock_path=sock_path, bundle_id=ISOLATED_BUNDLE_ID)

        code, cfg = http_json(
            core_base,
            "POST",
            "/api/updater/config",
            {
                "feed_url": feed.feed_url,
                "public_key": pub_key,
                "auto_check": False,
                "auto_download": False,
            },
        )
        assert code == 200, cfg
        code, chk = http_json(core_base, "POST", "/api/updater/check", {"manual": True, "force": True})
        assert code == 200 and chk.get("phase") == "available", f"Case A check failed: {code} {chk}"
        code, dl = http_json(core_base, "POST", "/api/updater/download", {"wait": True})
        assert code == 200 and dl.get("phase") == "ready" and get_staged_path(dl), dl

        trigger_app_action(sock_path, "restart_and_install", 201)

        # Wait for old PID to exit and new bundle to relaunch at 0.9.0 Build 9
        deadline = time.monotonic() + 30.0
        while time.monotonic() < deadline and app_proc_a.poll() is None:
            time.sleep(0.2)
        assert app_proc_a.poll() is not None, f"Case A old PID {old_pid} did not exit for restart-and-install"

        ui_after_a = wait_ui_version(core_base, NEW_VERSION, NEW_BUILD, sock_path=sock_path, bundle_id=ISOLATED_BUNDLE_ID, timeout_sec=30.0)
        ver_a, build_a, bid_a, _ = read_bundle_version_info(install_app)
        assert (ver_a, build_a, bid_a) == (NEW_VERSION, NEW_BUILD, ISOLATED_BUNDLE_ID), (
            f"Case A on-disk plist mismatch: {(ver_a, build_a, bid_a)}"
        )
        subprocess.run(
            ["codesign", "--verify", "--deep", "--strict", str(install_app)],
            check=True,
            capture_output=True,
            text=True,
        )
        verify_user_data_and_prefs_survived(core_base, app_env)

        code, recheck_a = http_json(core_base, "POST", "/api/updater/check", {"manual": True, "force": True})
        assert code == 200 and recheck_a.get("phase") == "up_to_date", (
            f"Case A same feed should now be up_to_date: {code} {recheck_a}"
        )
        terminate_bundle_processes(install_app)

        cases["restart_and_install"] = {
            "passed": True,
            "from": f"{OLD_VERSION} ({OLD_BUILD})",
            "to": f"{ver_a} ({build_a})",
            "live_ui_version": ui_after_a.get("app_version"),
            "live_ui_build": ui_after_a.get("app_build"),
            "data_and_prefs_survived": True,
            "recheck_phase": recheck_a.get("phase"),
        }

        # --- Case B: Install on Quit ---
        prepare_signed_bundle(
            dev_app,
            install_app,
            bundle_id=ISOLATED_BUNDLE_ID,
            version=OLD_VERSION,
            build=OLD_BUILD,
            channel="dev",
            sign_identity=sign_identity,
        )
        app_proc_b = launch_isolated_app(install_app, app_env)
        wait_ui_version(core_base, OLD_VERSION, OLD_BUILD, sock_path=sock_path, bundle_id=ISOLATED_BUNDLE_ID)

        code, chk_b = http_json(core_base, "POST", "/api/updater/check", {"manual": True, "force": True})
        assert code == 200 and chk_b.get("phase") == "available", f"Case B check failed: {code} {chk_b}"
        code, dl_b = http_json(core_base, "POST", "/api/updater/download", {"wait": True})
        assert code == 200 and dl_b.get("phase") == "ready" and get_staged_path(dl_b), dl_b

        trigger_app_action(sock_path, "install_on_quit", 202)

        # Wait for install_on_quit to arm and confirm app stays running & usable
        arm_deadline = time.monotonic() + 12.0
        armed = False
        while time.monotonic() < arm_deadline:
            code, st_b = http_json(core_base, "GET", "/api/updater/state")
            if code == 200 and st_b.get("install_on_quit") is True:
                armed = True
                break
            time.sleep(0.2)
        assert armed, "Case B install_on_quit did not become armed"
        time.sleep(1.0)
        assert app_proc_b.poll() is None, "Case B app exited prematurely while install_on_quit was armed"
        ver_before_quit, build_before_quit, _, _ = read_bundle_version_info(install_app)
        assert (ver_before_quit, build_before_quit) == (OLD_VERSION, OLD_BUILD), (
            "Case B bundle should remain old version until app quits"
        )

        # Quit cleanly so Tauri fires RunEvent::Exit and spawns non-relaunching swapper
        pathlib.Path(app_env["HOMEROLL_VERIFY_QUIT_FILE"]).touch(exist_ok=False)
        quit_deadline = time.monotonic() + 15.0
        while time.monotonic() < quit_deadline and app_proc_b.poll() is None:
            time.sleep(0.2)
        assert app_proc_b.poll() is not None, "Case B app did not exit on clean quit"

        # Wait for background swapper to finish WITHOUT relaunching
        swap_deadline = time.monotonic() + 20.0
        swapped = False
        while time.monotonic() < swap_deadline:
            try:
                ver_now, build_now, _, _ = read_bundle_version_info(install_app)
                if (ver_now, build_now) == (NEW_VERSION, NEW_BUILD):
                    swapped = True
                    break
            except Exception:
                pass
            time.sleep(0.25)
        assert swapped, "Case B background swapper did not replace bundle after quit"
        time.sleep(1.5)
        assert not find_running_pids_for_bundle(install_app), (
            "Case B install-on-quit must NOT auto-relaunch the app"
        )
        subprocess.run(
            ["codesign", "--verify", "--deep", "--strict", str(install_app)],
            check=True,
            capture_output=True,
            text=True,
        )

        # Relaunch once manually to verify live readback + data survival + up_to_date
        relaunch_proc = launch_isolated_app(install_app, app_env)
        try:
            ui_after_b = wait_ui_version(core_base, NEW_VERSION, NEW_BUILD, sock_path=sock_path, bundle_id=ISOLATED_BUNDLE_ID, timeout_sec=25.0)
            verify_user_data_and_prefs_survived(core_base, app_env)
            code, recheck_b = http_json(core_base, "POST", "/api/updater/check", {"manual": True, "force": True})
            assert code == 200 and recheck_b.get("phase") == "up_to_date", (
                f"Case B same feed should now be up_to_date: {code} {recheck_b}"
            )
        finally:
            if relaunch_proc.poll() is None:
                relaunch_proc.terminate()
            terminate_bundle_processes(install_app)

        cases["install_on_quit"] = {
            "passed": True,
            "from": f"{OLD_VERSION} ({OLD_BUILD})",
            "to": f"{NEW_VERSION} ({NEW_BUILD})",
            "stayed_running_while_armed": True,
            "no_auto_relaunch_on_quit": True,
            "live_ui_version": ui_after_b.get("app_version"),
            "live_ui_build": ui_after_b.get("app_build"),
            "data_and_prefs_survived": True,
            "recheck_phase": recheck_b.get("phase"),
        }

        return {
            "status": "passed",
            "passed": len(cases),
            "total": len(cases),
            "signing_identity": sign_identity,
            "isolated_bundle_id": ISOLATED_BUNDLE_ID,
            "cases": cases,
        }
    finally:
        terminate_bundle_processes(install_app)
        if core_proc is not None:
            core_proc.terminate()
            try:
                core_proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                core_proc.kill()
                core_proc.wait(timeout=5)
        feed.stop()
        if app_env is not None:
            subprocess.run(
                ["defaults", "delete", ISOLATED_BUNDLE_ID],
                env=app_env, capture_output=True, text=True,
            )
        shutil.rmtree(tmp_dir, ignore_errors=True)


def main(argv: list[str] | None = None) -> int:
    repo = pathlib.Path(__file__).resolve().parent.parent
    parser = argparse.ArgumentParser(
        description="HomeRoll controlled updater feed & isolated macOS signed-upgrade E2E harness"
    )
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument(
        "--feed-only",
        action="store_true",
        help="Run only Suite 1 (controlled feed & core updater verification)",
    )
    mode.add_argument(
        "--signed-upgrade",
        action="store_true",
        help="Run Suite 1 AND require Suite 2 (isolated macOS signed upgrades)",
    )
    mode.add_argument(
        "--signed-upgrade-only",
        action="store_true",
        help="Run only Suite 2 (isolated macOS signed upgrades)",
    )
    parser.add_argument(
        "--core-bin",
        type=pathlib.Path,
        default=repo / "core" / "bin" / "homeroll-core",
        help="Path to homeroll-core binary",
    )
    parser.add_argument(
        "--dev-app",
        type=pathlib.Path,
        default=pathlib.Path(os.environ.get("HOMEROLL_VERIFY_APP", "/Applications/HomeRoll Dev.app")),
        help="Path to installed HomeRoll Dev.app bundle (macOS)",
    )
    args = parser.parse_args(argv)

    if not args.core_bin.is_file():
        print(f"ERROR: missing {args.core_bin}; run `make build-core` first", file=sys.stderr)
        return 1

    report: dict[str, Any] = {
        "status": "passed",
        "feed_checks": {"status": "skipped"},
        "completed_upgrades": {"status": "skipped"},
    }
    exit_code = 0

    # Suite 1: Controlled Feed & Core Updater Checks
    if args.signed_upgrade_only:
        report["feed_checks"] = {"status": "skipped", "reason": "--signed-upgrade-only"}
    else:
        try:
            report["feed_checks"] = run_feed_checks(args.core_bin)
        except Exception as exc:
            report["feed_checks"] = {"status": "failed", "error": str(exc)}
            report["status"] = "failed"
            exit_code = 1

    # Suite 2: Isolated macOS Signed Upgrade Tests
    if args.feed_only:
        report["completed_upgrades"] = {"status": "skipped", "reason": "--feed-only"}
    else:
        sign_id = find_macos_signing_identity()
        hidden_ready = False
        if sys.platform == "darwin" and args.dev_app.is_dir():
            from quiet_fixture import supports_hidden
            hidden_ready = supports_hidden(args.dev_app)
        can_run_signed = hidden_ready and bool(sign_id)
        if not can_run_signed:
            reason = (
                "macOS required for signed .app upgrade test"
                if sys.platform != "darwin"
                else f"missing {args.dev_app}"
                if not args.dev_app.is_dir()
                else "Dev bundle lacks hidden fixture support. Build a current Dev fixture."
                if not hidden_ready
                else "no local Apple codesigning identity found"
            )
            if args.signed_upgrade or args.signed_upgrade_only:
                report["completed_upgrades"] = {"status": "failed", "error": reason}
                report["status"] = "failed"
                exit_code = 1
            else:
                report["completed_upgrades"] = {"status": "skipped", "reason": reason}
        else:
            assert sign_id is not None
            try:
                report["completed_upgrades"] = run_signed_upgrade_tests(
                    args.core_bin, args.dev_app, sign_id
                )
            except Exception as exc:
                report["completed_upgrades"] = {"status": "failed", "error": str(exc)}
                report["status"] = "failed"
                exit_code = 1

    print(json.dumps(report, indent=2, ensure_ascii=False))
    return exit_code


if __name__ == "__main__":
    raise SystemExit(main())
