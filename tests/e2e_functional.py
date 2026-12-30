#!/usr/bin/env python3
"""End-to-end functional verification suite for RollMori.

Spins up an isolated homeroll-core HTTP + DeskLoop MCP Unix socket daemon in /tmp
(never touching ~/.homeroll/ledger.db) and verifies:
  1. Tauri 2 window drag/maximize/minimize/close capability permissions
  2. Local + YiKe + Google Takeout multi-source read-only scan with real PNG images
  3. Safe /api/media/file thumbnail endpoint (200 valid PNG + 404 on invalid id)
  4. Exact SHA-256 deduplication AND perceptual dHash visual similarity (hi-res vs downscaled)
  5. Asset category toggle (screenshot <-> family)
  6. Dry-Run Plan preview + confirmed idempotent Apply to disk + double-apply zero rewrite
  7. Family member creation + BYOS cross-device snapshot export & re-import
  8. Live DeskLoop MCP Unix socket bridge (35+ tools incl. updater + navigate App Action + UI state readback)
"""

from __future__ import annotations

import json
import os
import pathlib
import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
import zlib


def make_scene_png(path: pathlib.Path, size: int, tint: int = 0) -> None:
    """Write a valid RGB PNG with asymmetric gradient geometry so dHash matches across resolutions."""
    rows = []
    for y in range(size):
        row = bytearray([0])
        for x in range(size):
            r = min(255, int((x * 220) / size) + tint)
            g = int((y * 190) / size)
            b = int(((size - x) * 165) / size)
            if y > size // 2 and size // 3 < x < (2 * size) // 3:
                r, g, b = 35 + tint, 115, 55
            row.extend((r, g, b))
        rows.append(bytes(row))

    def chunk(tag: bytes, data: bytes) -> bytes:
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)

    ihdr = struct.pack(">IIBBBBB", size, size, 8, 2, 0, 0, 0)
    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", zlib.compress(b"".join(rows), 6)) + chunk(b"IEND", b"")
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(png)


def pick_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def http_json(base: str, method: str, path: str, payload: dict | None = None) -> tuple[int, dict]:
    data = json.dumps(payload).encode() if payload is not None else None
    req = urllib.request.Request(
        base + path,
        data=data,
        method=method,
        headers={"Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            return resp.status, json.loads(resp.read().decode())
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read().decode())


def mcp_unix_call(sock_path: str, req: dict) -> dict:
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as s:
        s.settimeout(25)
        s.connect(sock_path)
        s.sendall((json.dumps(req) + "\n").encode())
        buf = b""
        while not buf.endswith(b"\n"):
            chunk = s.recv(65536)
            if not chunk:
                break
            buf += chunk
        return json.loads(buf.decode())


def main() -> int:
    repo = pathlib.Path(__file__).resolve().parent.parent
    core_bin = repo / "core" / "bin" / "homeroll-core"
    if not core_bin.exists():
        print(f"ERROR: missing {core_bin}, run make build-core first", file=sys.stderr)
        return 1

    # 1. Verify Tauri 2 window drag & window-control capability permissions
    cap = json.loads((repo / "desktop/src-tauri/capabilities/default.json").read_text())
    required_perms = {
        "core:default",
        "core:window:allow-start-dragging",
        "core:window:allow-toggle-maximize",
        "core:window:allow-minimize",
        "core:window:allow-close",
    }
    missing = required_perms - set(cap.get("permissions", []))
    assert not missing, f"Missing Tauri window permissions: {missing}"

    plist_text = (repo / "desktop/src-tauri/Info.plist").read_text()
    assert "NSPhotoLibraryUsageDescription" in plist_text, "Missing NSPhotoLibraryUsageDescription in Info.plist"

    with tempfile.TemporaryDirectory(prefix="homeroll-e2e-") as tmp_str:
        tmp = pathlib.Path(tmp_str)
        db_path = tmp / "ledger.db"
        sock_path = str(tmp / "bridge.sock")
        port = pick_free_port()
        base = f"http://127.0.0.1:{port}"

        # Create realistic multi-source fixtures
        mac_dir = tmp / "mac_local"
        yike_dir = tmp / "yike_export"
        takeout_dir = tmp / "google_takeout"
        archive_out = tmp / "archive_out"

        # High-res original PNG in Mac + exact duplicate in Takeout + downscaled visually-similar copy in YiKe
        make_scene_png(mac_dir / "IMG_20250601_100000.png", 160, tint=0)
        make_scene_png(mac_dir / "Screenshot_20250602.png", 96, tint=15)
        takeout_dir.mkdir(parents=True, exist_ok=True)
        (takeout_dir / "takeout_copy.png").write_bytes((mac_dir / "IMG_20250601_100000.png").read_bytes())
        (takeout_dir / "takeout_copy.png.supplemental-metadata.json").write_text(
            json.dumps({"title": "takeout_copy.png", "photoTakenTime": {"timestamp": "1748772000"}})
        )
        # Smaller visually-similar version (different SHA-256, same scene dHash)
        make_scene_png(yike_dir / "yike_compressed.png", 72, tint=1)

        core_env = os.environ.copy()
        core_env["HOMEROLL_MOBILE_DISABLE_LAN"] = "1"
        core_env["HOMEROLL_MOBILE_ADDR"] = "off"
        proc = subprocess.Popen(
            [str(core_bin), "serve", "--db", str(db_path), "--addr", f"127.0.0.1:{port}", "--mcp-socket", sock_path],
            env=core_env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        try:
            # Wait for health
            for _ in range(40):
                try:
                    code, h = http_json(base, "GET", "/health")
                    if code == 200 and h.get("status") == "ok":
                        break
                except Exception:
                    time.sleep(0.1)
            else:
                raise RuntimeError("homeroll-core serve did not become healthy")

            # 2. Scan 3 sources via HTTP API
            code, s1 = http_json(base, "POST", "/api/scan/local", {"source_name": "Mac Local", "kind": "local", "path": str(mac_dir)})
            assert code == 200 and s1["media_indexed"] == 2, f"local scan failed: {code} {s1}"

            code, s2 = http_json(base, "POST", "/api/scan/takeout", {"source_name": "Google Takeout", "path": str(takeout_dir)})
            assert code == 200 and s2["media_indexed"] == 1 and s2["duplicate_hits"] == 1, f"takeout scan failed: {code} {s2}"

            code, s3 = http_json(base, "POST", "/api/scan/local", {"source_name": "YiKe Export", "kind": "yike-import", "path": str(yike_dir)})
            assert code == 200 and s3["media_indexed"] == 1, f"yike scan failed: {code} {s3}"

            # 3. Verify assets + safe /api/media/file thumbnail endpoint
            code, a_res = http_json(base, "GET", "/api/assets?limit=50")
            assert code == 200 and len(a_res["assets"]) == 3, f"expected 3 unique assets, got {a_res}"
            first_asset = a_res["assets"][0]
            assert first_asset.get("original_name") and first_asset.get("canonical_replica_id")

            with urllib.request.urlopen(f"{base}/api/media/file?replica_id={first_asset['canonical_replica_id']}", timeout=5) as r:
                raw_img = r.read()
                assert r.status == 200 and raw_img.startswith(b"\x89PNG"), "thumbnail did not return valid PNG"

            bad_code = 0
            try:
                urllib.request.urlopen(f"{base}/api/media/file?replica_id=../../../etc/passwd", timeout=5)
            except urllib.error.HTTPError as e:
                bad_code = e.code
            assert bad_code == 404, f"expected 404 on invalid replica_id, got {bad_code}"

            # 4. Verify exact duplicate cluster AND perceptual dHash visual similarity cluster
            code, dup_res = http_json(base, "GET", "/api/duplicates")
            assert code == 200 and len(dup_res["clusters"]) == 1, f"expected 1 exact dup cluster, got {dup_res}"

            code, sim_res = http_json(base, "GET", "/api/similar?max_distance=8")
            assert code == 200 and len(sim_res["clusters"]) == 1, f"expected 1 visual similar cluster, got {sim_res}"
            top_member = sim_res["clusters"][0]["members"][0]
            assert top_member["replica"]["original_name"] == "IMG_20250601_100000.png", f"expected hi-res master, got {top_member}"

            assert top_member["relation"] == "reference" and top_member["copy_count"] == 2
            assert sim_res["clusters"][0]["reclaimable_bytes"] == 0
            assert all(not m["is_recommended_master"] for m in sim_res["clusters"][0]["members"])
            asset_id = top_member["asset_id"]
            code, trace = http_json(base, "GET", f"/api/assets/{asset_id}/copies")
            assert code == 200 and len(trace["copies"]) == 2 and not trace["archives"], trace
            assert all(c["status"] == "verified" for c in trace["copies"]), trace
            code, similar_preview = http_json(base, "POST", "/api/cleanup/preview", {"scope": "similar"})
            assert code == 200 and not similar_preview["groups"] and similar_preview["trashable_count"] == 0
            code, exact_preview = http_json(base, "POST", "/api/cleanup/preview", {"scope": "exact", "asset_id": asset_id})
            assert code == 200 and exact_preview["trashable_count"] == 1, exact_preview
            assert exact_preview["groups"][0]["keep_replica_id"] == top_member["replica"]["id"]

            # 5. Category toggle test
            screenshot_asset = next(a for a in a_res["assets"] if a["category"] == "screenshot")
            code, _ = http_json(base, "POST", "/api/assets/category", {"asset_id": screenshot_asset["id"], "category": "family"})
            assert code == 200
            code, _ = http_json(base, "POST", "/api/assets/category", {"asset_id": screenshot_asset["id"], "category": "screenshot"})
            assert code == 200

            # 6. Plan preview + unconfirmed rejection + confirmed idempotent apply
            code, plan = http_json(base, "POST", "/api/plans/preview", {
                "target_kind": "local",
                "target_location": str(archive_out),
                "persist": True,
            })
            assert code == 200 and plan["copy_count"] == 2 and plan["quarantine_count"] == 1 and plan["skip_count"] == 1, plan

            code, _ = http_json(base, "POST", "/api/plans/apply", {"plan_id": plan["id"], "confirm": False})
            assert code == 400, "apply without confirm=true must fail"

            code, app1 = http_json(base, "POST", "/api/plans/apply", {"plan_id": plan["id"], "confirm": True})
            assert code == 200 and app1["copied_count"] == 2 and app1["quarantined_count"] == 1, app1
            assert (archive_out / "FamilyArchive" / "2025" / "06" / "IMG_20250601_100000.png").exists()
            assert (archive_out / "Quarantine" / "screenshot" / "Screenshot_20250602.png").exists()

            code, app2 = http_json(base, "POST", "/api/plans/apply", {"plan_id": plan["id"], "confirm": True})
            assert code == 200 and app2["copied_count"] == 0 and app2["skipped_existing"] == 3, f"expected idempotent apply: {app2}"

            # 7. Family members + BYOS snapshot export/import
            code, mem = http_json(base, "POST", "/api/members", {"name": "妈妈", "role": "member"})
            assert code == 200 and mem["name"] == "妈妈"
            snap_file = str(tmp / "family-snapshot.json")
            code, exp = http_json(base, "POST", "/api/sync/snapshot", {"mode": "export", "file_path": snap_file, "device_name": "test-mac"})
            assert code == 200 and exp["assets"] == 3
            code, imp = http_json(base, "POST", "/api/sync/snapshot", {"mode": "import", "file_path": snap_file})
            assert code == 200 and imp["cross_device_duplicates"] == 4 and imp["new_family_assets"] == 0, imp

            # 8. Live DeskLoop MCP Unix socket + aligned storage compression + burst cleanup + volume detection
            code, rescan = http_json(base, "POST", "/api/sources/rescan", {})
            assert code == 200 and rescan["sources_rescanned"] == 3 and rescan["skipped_unchanged"] == 3 and rescan["new_assets"] == 0, rescan

            # 8a. Aligned storage config + screenshot compression plan + background apply job
            aligned_out = tmp / "aligned_external"
            code, vols = http_json(base, "GET", "/api/storage/volumes")
            assert code == 200 and "volumes" in vols, vols

            code, cfg = http_json(base, "POST", "/api/archive/config", {
                "target_kind": "local",
                "target_location": str(aligned_out),
                "volume_name": "MockExternal",
                "screenshot_mode": "compress",
                "screenshot_quality": 78,
                "screenshot_max_edge": 1920,
                "burst_mode": "best_only",
            })
            assert code == 200 and cfg["configured"] is True and cfg["screenshot_mode"] == "compress", cfg

            code, comp_plan = http_json(base, "POST", "/api/plans/preview", {
                "target_kind": "local",
                "target_location": str(aligned_out),
                "persist": True,
                "screenshot_mode": "compress",
                "screenshot_quality": 78,
                "screenshot_max_edge": 1920,
                "burst_mode": "best_only",
            })
            assert code == 200 and comp_plan.get("compress_count") == 1, comp_plan

            code, align_job = http_json(base, "POST", "/api/jobs/apply-plan", {
                "plan_id": comp_plan["id"],
                "confirm": True,
            })
            assert code == 202 and align_job.get("kind") == "archive_align", align_job

            # Wait for background alignment job to finish
            finished_job = None
            for _ in range(50):
                _, jlist = http_json(base, "GET", "/api/jobs")
                match = next((j for j in jlist.get("jobs", []) if j["id"] == align_job["id"]), None)
                if match and match["status"] != "running":
                    finished_job = match
                    break
                time.sleep(0.1)
            assert finished_job and finished_job["status"] == "completed" and finished_job.get("compressed_count") == 1, finished_job
            compressed_jpg = aligned_out / "Screenshots" / "2025" / "06" / "Screenshot_20250602.jpg"
            assert compressed_jpg.exists() and compressed_jpg.read_bytes().startswith(b"\xff\xd8\xff"), f"missing compressed JPEG: {compressed_jpg}"

            # 8a-2. Verify SQLite archive index prevents duplicate processing & supports exclude_archived=1
            code, arch_recs = http_json(base, "GET", "/api/archive/records")
            assert code == 200 and arch_recs.get("archived_assets_count", 0) == 3, arch_recs

            code, comp_plan2 = http_json(base, "POST", "/api/plans/preview", {
                "target_kind": "local",
                "target_location": str(aligned_out),
                "persist": True,
                "screenshot_mode": "compress",
                "screenshot_quality": 78,
                "screenshot_max_edge": 1920,
                "burst_mode": "best_only",
            })
            assert code == 200 and comp_plan2.get("already_archived_count") == 3 and comp_plan2.get("copy_count") == 0 and comp_plan2.get("compress_count", 0) == 0, comp_plan2

            code, unarchived = http_json(base, "GET", "/api/assets?limit=50&exclude_archived=1")
            assert code == 200 and len(unarchived["assets"]) == 0, f"expected 0 unarchived assets after full archive, got {unarchived}"

            code, trace = http_json(base, "GET", f"/api/assets/{asset_id}/copies")
            assert code == 200 and any(a["status"] == "verified" for a in trace["archives"]), trace

            # 8b. Clutter exclusion + App-Level Smart Tags + Full-Library Search
            code, clean_assets = http_json(base, "GET", "/api/assets?limit=50&exclude_clutter=1")
            assert code == 200 and len(clean_assets["assets"]) == 2, f"exclude_clutter failed: {clean_assets}"
            assert all(a["category"] != "screenshot" for a in clean_assets["assets"]), clean_assets

            target_asset_id = clean_assets["assets"][0]["id"]
            code, tag_res = http_json(base, "POST", "/api/assets/tags", {
                "asset_id": target_asset_id,
                "add": ["证件", "护照"],
                "source": "user",
            })
            assert code == 200 and "证件" in tag_res.get("tags", []), tag_res

            code, tags_summary = http_json(base, "GET", "/api/tags")
            assert code == 200 and any(t["tag"] == "证件" and t["count"] >= 1 for t in tags_summary.get("tags", [])), tags_summary

            code, tag_search = http_json(base, "GET", "/api/assets?q=%E8%AF%81%E4%BB%B6&limit=20")
            assert code == 200 and any(a["id"] == target_asset_id for a in tag_search.get("assets", [])), tag_search

            r_list = mcp_unix_call(sock_path, {"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
            tool_names = {t["name"] for t in r_list["result"]["tools"]}
            tools_cnt = len(tool_names)
            assert tools_cnt >= 35, f"expected >= 35 MCP tools, got {tools_cnt}"
            for req_tool in ("homeroll_get_update_state", "homeroll_check_updates", "homeroll_get_ui_state", "homeroll_review_photos"):
                assert req_tool in tool_names, f"missing required MCP tool {req_tool} in {sorted(tool_names)}"

            r_tags = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0",
                "id": 19,
                "method": "tools/call",
                "params": {"name": "homeroll_list_tags", "arguments": {}},
            })
            assert "error" not in r_tags, r_tags

            r_search = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0",
                "id": 20,
                "method": "tools/call",
                "params": {"name": "homeroll_search_assets", "arguments": {"query": "证件"}},
            })
            assert "error" not in r_search, r_search

            # Missing explicit IDs must never fall back to recent photos. This
            # checks the live bridge without requiring models on CI runners.
            r_review = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0",
                "id": 21,
                "method": "tools/call",
                "params": {"name": "homeroll_review_photos", "arguments": {"asset_ids": ["ast_missing"]}},
            })
            review = json.loads(r_review["result"]["content"][0]["text"])
            assert review["requested"] == review["skipped"] == 1 and review["reviewed"] == 0, review
            assert review["items"] == [], review

            r_cln = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0",
                "id": 16,
                "method": "tools/call",
                "params": {"name": "homeroll_preview_cleanup", "arguments": {"scope": "bursts"}},
            })
            assert "error" not in r_cln, r_cln
            read_only = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0", "id": 21, "method": "tools/call",
                "params": {"name": "homeroll_preview_cleanup", "arguments": {"scope": "similar"}},
            })
            preview = json.loads(read_only["result"]["content"][0]["text"])
            assert preview["trashable_count"] == 0 and not preview["groups"], preview

            r_vol = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0",
                "id": 17,
                "method": "tools/call",
                "params": {"name": "homeroll_list_storage_volumes", "arguments": {}},
            })
            assert "error" not in r_vol, r_vol

            r_cfg = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0",
                "id": 18,
                "method": "tools/call",
                "params": {"name": "homeroll_configure_archive_storage", "arguments": {}},
            })
            assert "error" not in r_cfg, r_cfg

            r_disc = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0",
                "id": 15,
                "method": "tools/call",
                "params": {"name": "homeroll_discover_local", "arguments": {"roots": [str(mac_dir)]}},
            })
            assert "error" not in r_disc, r_disc

            # A desktop SSE connection keeps picker progress live. Only counts cross MCP.
            with urllib.request.urlopen(base + "/api/events", timeout=5) as events:
                assert events.readline().strip() == b"event: state"
                for pending in (1, 0):
                    progress = {"open": bool(pending), "saved": 2 - pending, "pending": pending, "failed": 1}
                    code, result = http_json(base, "POST", "/api/ui/yike-picker", progress)
                    assert code == 200 and result["ok"], result
                    reply = mcp_unix_call(sock_path, {
                        "jsonrpc": "2.0", "id": 21, "method": "tools/call",
                        "params": {"name": "homeroll_get_ui_state", "arguments": {}},
                    })
                    state = json.loads(reply["result"]["content"][0]["text"])
                    assert state["yike_picker"] == progress, state.get("yike_picker")

            r_nav = mcp_unix_call(sock_path, {
                "jsonrpc": "2.0",
                "id": 2,
                "method": "tools/call",
                "params": {"name": "homeroll_trigger_app_action", "arguments": {"action": "navigate_overview"}},
            })
            nav_state = json.loads(r_nav["result"]["content"][0]["text"])
            assert nav_state["active_tab"] == "overview" and nav_state["last_action_by"] == "mcp"

            print(json.dumps({
                "status": "passed",
                "checks": 8,
                "exact_dup_clusters": len(dup_res["clusters"]),
                "similar_clusters": len(sim_res["clusters"]),
                "apply_idempotent_skipped": app2["skipped_existing"],
                "mcp_tools": tools_cnt,
            }, indent=2))
            return 0
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()


if __name__ == "__main__":
    raise SystemExit(main())
