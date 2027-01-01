"""Verify an isolated macOS WebView without activating or resizing installed apps."""
from functools import partial
import json
import os
from pathlib import Path
import plistlib
import subprocess
import tempfile
import time
import uuid

from PIL import Image, ImageStat
from e2e_archive_destinations import checked_api
from e2e_batch_restore import create_batch, pending
from e2e_functional import make_scene_png
from quiet_fixture import QuietGuard, isolated_env, supports_hidden
from test_updater_upgrade import (find_macos_signing_identity, http_json, mcp_unix_call,
                                  pick_free_port, prepare_signed_bundle, wait_core_healthy,
                                  wait_ui_version)

ROOT = Path(__file__).resolve().parents[1]
CORE = ROOT / "core/bin/homeroll-core"


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(6)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def capture(sock, profile, bundle_id, out, tabs, *, gallery=None):
    def call(tool, **args):
        reply = mcp_unix_call(str(sock), dict(jsonrpc="2.0", id=1, method="tools/call",
                              params=dict(name="homeroll_" + tool, arguments=args)), timeout=16)
        if "error" in reply or reply["result"].get("isError"):
            raise RuntimeError(str(reply)[:400])
        return json.loads(reply["result"]["content"][0]["text"])

    def check_ui(expected=None):
        state = call("get_ui_state")
        if state.get("bundle_id") != bundle_id or state["connected_ui"] != 1:
            raise RuntimeError("MCP is not bound to the isolated fixture")
        if expected and state["active_tab"] != expected:
            raise RuntimeError("Unsettled view: " + state["active_tab"])

    seen = set()
    for width, height in [(880, 620), (1040, 680)]:
        for tab in tabs:
            check_ui()
            asset_id = gallery.get(tab) if gallery else None
            expected = "dedupe" if tab.startswith("dedupe_") else tab
            if tab in ("timeline_year", "timeline_month", "timeline_day", "timeline_pending", "timeline_ready", "timeline_review", "timeline_batch", "timeline_poster", "timeline_recycle"):
                expected = "timeline"
            if tab.startswith("plan_"):
                expected = "plan"
            if tab in ("sources_config", "yike_login", "google_login", "discover_sources", "oss_wizard", "restore_settings", "restore_preview"):
                expected = "overview"
            # Let the hidden-only actions dismiss the previous preview before navigating.
            if asset_id:
                expected = "timeline"
                state = call("trigger_app_action", action="navigate_timeline", asset_id=asset_id)
                if state.get("selected_asset_id") != asset_id:
                    raise RuntimeError("Gallery selection did not reach Core")
                # waitForCapture already waits for visible images, but not media decoding.
                if tab == "video":
                    time.sleep(0.75)
            elif expected not in ("explore", "mobile", "printing") and tab not in ("plan_coverage", "plan_repair", "plan_existing", "plan_workspace", "plan_stage", "plan_finish", "timeline_pending", "timeline_ready", "timeline_review", "timeline_batch", "timeline_poster", "timeline_recycle", "dedupe_batch"):
                call("trigger_app_action", action="navigate_" + expected)
                check_ui(expected)
            print(f"Capturing {tab} {width}x{height}", flush=True)
            started = time.time_ns()
            # Preview names are local output labels. Capture the current view without navigating.
            target = {} if asset_id else {"tab": tab}
            result = call("capture_window", width=width, height=height, include_image=False, **target)
            check_ui(expected)
            path = Path(result["path"]).resolve(strict=True)
            if path.parent != profile or path.stat().st_mtime_ns < started or path in seen:
                raise RuntimeError("Stale or out-of-profile screenshot")
            seen.add(path)
            with Image.open(path) as image:
                if image.size != (result["width"], result["height"]) or image.size not in (
                        (width, height), (width * 2, height * 2)):
                    raise RuntimeError(f"Unexpected {tab} viewport {image.size}")
                body = image.crop((image.width // 3, image.height // 6, image.width, image.height))
                if ImageStat.Stat(body.convert("L")).stddev[0] < 3:
                    raise RuntimeError(f"Blank {tab} capture")
            path.replace(out / f"{tab}-{width}.png")


def review_previews(tmp, base, capture_views):
    """Run after existing captures, keeping the archive and trash samples independent."""
    api = partial(checked_api, base)

    def originals():
        return {p: p.read_bytes() for folder in ("Examples", "Archive", "Peer")
                for p in (tmp / folder).rglob("*.png")}

    files = originals()
    source, = [s for s in api("archive/coverage")["sources"] if s["name"] == "Examples"]
    if source["coverage"]["missing"] != {"count": 1, "bytes": len(files[tmp / "Examples/Pending.png"])}:
        raise RuntimeError("Expected just one unarchived original in Examples")
    existing = tmp / "Existing"
    existing.mkdir()
    original = files[tmp / "Examples/Pending.png"]
    renamed = existing / "Old copy.png"
    renamed.write_bytes(original)
    capture_views(["plan_coverage", "plan_repair", "plan_existing"])
    if (api("archive/existing?source_id=" + source["source_id"])["items"] or
            list(existing.iterdir()) != [renamed] or renamed.read_bytes() != original):
        raise RuntimeError("Existing backup preview unexpectedly changed the library")

    # Use only new synthetic files in the disposable Core profile. Introduce one
    # collision after cleanup so the read-only review has both possible outcomes.
    batch, logs, data = create_batch(tmp, api, "Camera", 3, 7)
    occupied = Path(logs[0]["original_uri"])
    with occupied.open("xb") as f:
        f.write(b"new occupant")
    camera = {p: p.read_bytes() for p in (tmp / "Camera").glob("*.png")}
    capture_views(["dedupe_batch"])
    if pending(api) != {batch: len(logs)} or any(p.read_bytes() != before for p, before in camera.items()):
        raise RuntimeError("Batch review modified the pending batch, kept copy or occupied path")
    if (any(Path(log["trashed_uri"]).read_bytes() != data for log in logs)
            or any(Path(log["original_uri"]).exists() for log in logs[1:])):
        raise RuntimeError("Batch review moved or changed a file")
    if files != originals() or source not in api("archive/coverage")["sources"]:
        raise RuntimeError("Preview changed the archived files or pending source")


def run(tmp, out):
    source = Path(os.environ.get("HOMEROLL_VERIFY_APP", "/Applications/RollMori Dev.app"))
    if not supports_hidden(source):
        raise RuntimeError("No hidden-capable Dev build. Refusing a visible fallback.")
    bundle = tmp / "RollMori Fixture.app"
    bid = "com.homeroll.app.dev.verify." + uuid.uuid4().hex
    meta = json.loads((ROOT / "version.json").read_text())
    prepare_signed_bundle(source, bundle, bundle_id=bid, version=meta["version"],
                          build=int(meta["build"]), channel="dev",
                          sign_identity=find_macos_signing_identity() or "-")
    name = plistlib.loads((bundle / "Contents/Info.plist").read_bytes())["CFBundleExecutable"]
    base = "http://127.0.0.1:" + str(pick_free_port())
    db, sock = tmp / "test.db", tmp / "mcp.sock"
    env = isolated_env(dict(os.environ, HOMEROLL_CORE_URL=base, HOMEROLL_CORE_BIN=str(CORE),
                            HOMEROLL_DB=str(db), HOMEROLL_MCP_SOCKET=str(sock),
                            HOMEROLL_CHANNEL="dev", HOMEROLL_FIXTURE_YIKE="remembered",
                            HOMEROLL_UPDATE_FEED_URL="http://127.0.0.1:1/unused"),
                       bundle)
    def verify_tabs(tabs, *, reviews=False, gallery=None):
        with QuietGuard(bid) as guard:
            proc = subprocess.Popen([str(bundle / "Contents/MacOS" / name)], env=env,
                                    stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL)
            try:
                wait_ui_version(base, meta["version"], int(meta["build"]), sock_path=str(sock), bundle_id=bid)
                capture_views = partial(capture, sock, Path(env["HOME"]), bid, out)
                capture_views(tabs, gallery=gallery)
                if reviews:
                    review_previews(tmp, base, capture_views)
            finally:
                stop(proc)
        print(json.dumps({"snapshots": str(out), "guard": guard.report}))

    gallery_only = os.environ.get("HOMEROLL_VERIFY_GALLERY_ONLY") == "1"
    if gallery_only:
        env["HOMEROLL_APPLE_PHOTOS_BIN"] = str(ROOT / "helpers/apple-photos/.build/homeroll-apple-photos")
    core = subprocess.Popen([str(CORE), "serve", "--addr", base[7:], "--db", str(db),
                             "--mcp-socket", str(sock)], env=env, stdout=subprocess.DEVNULL)
    try:
        wait_core_healthy(base)
        if core.poll() is not None or not sock.is_socket():
            raise RuntimeError("Isolated Core did not bind its endpoints")
        if gallery_only:
            from gallery_fixture import seed_gallery
            # Switching to Explore dismisses the video before any subsequent date views.
            verify_tabs(["timeline", "photo", "live", "video", "explore",
                         "timeline_year", "timeline_month", "timeline_day"],
                        gallery=seed_gallery(tmp, base))
            return
        if os.environ.get("HOMEROLL_VERIFY_PRINT_ONLY") == "1":
            from PIL import ImageDraw
            photos = tmp / "Samples"
            photos.mkdir()
            for i, scene_name in enumerate(("枫林", "山谷", "海湾", "晨光")):
                sky, hill, lake = (("#ffd7ad", "#bb503a", "#7a3642"),
                                   ("#cfe8dd", "#57978c", "#24485b"),
                                   ("#95d2ef", "#4874aa", "#15476c"),
                                   ("#ffc599", "#ab6681", "#454475"))[i]
                scene = Image.new("RGB", (720, 480), sky)
                draw = ImageDraw.Draw(scene)
                x = 130 + i * 130
                draw.ellipse((x-55, 67, x+55, 177), fill="#fff6d2")
                draw.polygon([(0, 240), (190, 140), (396, 265), (580, 165),
                              (720, 230), (720, 480), (0, 480)], fill=hill)
                draw.rectangle((0, 308, 720, 480), fill=lake)
                for y in range(320, 416, 12):
                    width = (430-y)//2
                    draw.line((x-width, y, x+width, y), fill=sky, width=3)
                scene.save(photos / (scene_name + ".jpg"), quality=94)
            checked_api(base, "scan/local", dict(source_name="Samples", kind="local", path=str(photos)))
            verify_tabs(["printing"])
            return
        if os.environ.get("HOMEROLL_VERIFY_AUTOSSD_ONLY") == "1":
            from e2e_auto_ssd import seed
            from e2e_workspace import snapshot
            with tempfile.TemporaryDirectory(dir=os.environ["HOMEROLL_TEST_SECOND_VOLUME"]) as other:
                api, roots, chosen = seed(tmp, Path(other).resolve(), base)
                before = snapshot(roots)
                verify_tabs(["plan_workspace", "timeline_pending"])
                state = api("archive/tiers")
                if before != snapshot(roots) or not state["workspace_auto"] or state["layout"]["workspace"] != chosen:
                    raise RuntimeError("Automatic selection or album browsing changed the workspace")
            return
        if os.environ.get("HOMEROLL_VERIFY_WORKFLOW_ONLY") == "1":
            from e2e_workspace import snapshot
            from e2e_workspace_flow import seed
            with tempfile.TemporaryDirectory(dir=os.environ["HOMEROLL_TEST_SECOND_VOLUME"]) as other:
                roots, api = seed(tmp, Path(other).resolve(), base, archived=True)
                before = snapshot(roots)
                state = api("archive/workspace")
                verify_tabs(["timeline_pending", "timeline_batch", "timeline_poster", "timeline_recycle"])
                if before != snapshot(roots) or state != api("archive/workspace") or pending(api):
                    raise RuntimeError("Opening workspace previews changed the library")
            return
        if os.environ.get("HOMEROLL_VERIFY_ALBUM_ONLY") == "1":
            from e2e_pending_album import seed, mark
            from e2e_workspace import snapshot
            roots, api = seed(tmp, base)
            mark(api, True)
            mark(api, True)
            before = snapshot(roots)
            state = api("archive/workspace?ready=true")
            verify_tabs(["timeline", "timeline_pending", "timeline_ready", "timeline_review"])
            if before != snapshot(roots) or state != api("archive/workspace?ready=true"):
                raise RuntimeError("Album previews changed workspace state")
            return
        if os.environ.get("HOMEROLL_VERIFY_WORKSPACE_ONLY") == "1":
            from e2e_workspace import prepare, snapshot
            roots, _ = prepare(tmp, base, save=True)
            before = snapshot(roots)
            verify_tabs(["plan_workspace", "plan_stage", "plan_finish"])
            if before != snapshot(roots):
                raise RuntimeError("Preview changed workspace files")
            return
        if os.environ.get("HOMEROLL_VERIFY_ADVICE_ONLY") == "1":
            from e2e_archive_advice import prepare_advice
            _, _, target, before = prepare_advice(tmp, base)
            verify_tabs(["plan", "overview"])
            if list(target.iterdir()) or checked_api(base, "archive/advice") != before:
                raise RuntimeError("Opening recommendations changed the archive")
            return
        if os.environ.get("HOMEROLL_VERIFY_SOURCES_ONLY") == "1":
            from e2e_source_inventory import prepare_inventory
            prepare_inventory(tmp, base)
            verify_tabs(["overview", "sources_config"])
            return
        photos = tmp / "Examples"
        photos.mkdir()
        make_scene_png(photos / "Landscape.png", 160)
        make_scene_png(photos / "Small.png", 72, tint=1)
        # Keep the archive fixture small while covering multiple years and months.
        for photo, stamp in (("Landscape.png", 1736942400), ("Small.png", 1754049600)):
            os.utime(photos / photo, (stamp, stamp))
        code, _ = http_json(base, "POST", "/api/scan/local",
                            {"source_name": "Examples", "kind": "local", "path": str(photos)})
        if code != 200 or not http_json(base, "GET", "/api/similar?max_distance=8")[1]["clusters"]:
            raise RuntimeError("Synthetic comparison unavailable")
        archive = tmp / "Archive"
        archive.mkdir()
        (archive / "HomeRoll-Originals").mkdir()  # Existing and fresh drives use different names.
        code, _ = http_json(base, "POST", "/api/archive/config",
                            {"target_kind": "both", "target_location": str(archive), "volume_name": "Archive",
                             "cloud": {"endpoint": "http://127.0.0.1:1", "path_style": True,
                                       "bucket": "fixture", "region": "oss-cn-shanghai"}})
        if code != 200:
            raise RuntimeError("Isolated archive setup failed")
        peer = tmp / "Peer"
        peer.mkdir()
        code, _ = http_json(base, "POST", "/api/scan/local",
                            {"source_name": "Backup", "kind": "local", "path": str(peer)})
        if code != 200:
            raise RuntimeError("Could not add isolated peer")
        _, state = http_json(base, "GET", "/api/archive/tiers")
        levels = state["layout"]["levels"]
        peer_id = next(n["id"] for n in state["nodes"] if n["location"] == str(peer))
        levels[0].remove(peer_id)
        levels[-1].append(peer_id)
        state["layout"]["release"][levels[0][0]] = "after"
        _, preview = http_json(base, "POST", "/api/archive/tiers/preview",
                               {"revision": state["revision"], "layout": state["layout"]})
        code, saved = http_json(base, "POST", "/api/archive/tiers/apply",
                            {"preview_id": preview["preview_id"], "confirm": True})
        if code != 200:
            raise RuntimeError("Isolated peer setup failed")
        # Populate both local peers through the same confirmed copy path as the UI.
        code, plan = http_json(base, "POST", "/api/archive/tiers/run/preview",
                               {"revision": saved["revision"], "action": "copy"})
        if code != 200 or len(plan["items"]) != 2 or not plan["preview_id"]:
            raise RuntimeError("Isolated archive preview failed")
        roots = {(archive / "HomeRoll-Originals").resolve(), (peer / "RollMori-Originals").resolve()}
        for item in plan["items"]:
            targets = [Path(t).resolve() for t in item["targets"]]
            if (Path(item["source"]).resolve().parent != photos.resolve() or len(targets) != 2
                    or {t.parent.parent for t in targets} != roots):
                raise RuntimeError("Unexpected archive fixture path")
        code, result = http_json(base, "POST", "/api/archive/tiers/run/apply",
                                 {"preview_id": plan["preview_id"], "confirm": True})
        if code != 200 or result["completed"] != 2 or result["warnings"]:
            raise RuntimeError("Isolated archive copy failed")
        for item in plan["items"]:
            original = Path(item["source"]).read_bytes()
            if any(Path(t).read_bytes() != original for t in item["targets"]):
                raise RuntimeError("Isolated archive differs from its source")

        # Keep an unarchived original for the blocked release preview.
        make_scene_png(photos / "Pending.png", 112, tint=12)
        code, _ = http_json(base, "POST", "/api/scan/local",
                            {"source_name": "Examples", "kind": "local", "path": str(photos)})
        if code != 200:
            raise RuntimeError("Isolated source refresh failed")
        code, results = http_json(base, "GET", "/api/archive/results?offset=0&limit=24")
        if (code != 200 or results["total"] != 4 or results["covered"] != 2 or results["eligible"] != 3
                or {i["path"] for i in results["items"]} != {t for i in plan["items"] for t in i["targets"]}):
            raise RuntimeError("Incorrect isolated archive coverage")
        # Private HOME and Keychain bypass were established before launching Core.
        # Exercise the configured button without creating a browser session.
        code, status = http_json(base, "POST", "/api/google-photos/config",
                                 {"client_id": "fixture.invalid", "client_secret": "synthetic"})
        if code != 200 or status.get("client_source") != "custom" or status["connected"]:
            raise RuntimeError("Isolated Google fixture configuration unavailable")
        if os.environ.get("HOMEROLL_VERIFY_ARCHIVE_ONLY") == "1":
            verify_tabs(["overview", "plan", "plan_results", "plan_quicklook", "plan_disks",
                         "plan_history", "plan_release", "dedupe"], reviews=True)
            return
        if os.environ.get("HOMEROLL_VERIFY_TIERS_ONLY") == "1":
            # Navigate away after each review so the next viewport starts fresh.
            verify_tabs(["plan", "plan_release", "overview"])
            return
        verify_tabs(["mobile", "overview", "sources_config", "yike_login", "google_login", "discover_sources", "timeline", "timeline_year", "timeline_month", "timeline_day", "explore", "printing", "dedupe_cloud", "dedupe_similar", "dedupe_compare", "plan", "plan_results", "plan_quicklook", "plan_disks", "plan_history", "plan_release", "oss_wizard",
                         "restore_settings", "restore_preview"], reviews=True)
    finally:
        stop(core)


if __name__ == "__main__":
    evidence = Path(tempfile.mkdtemp(dir="/tmp", prefix="hr-evidence-"))
    with tempfile.TemporaryDirectory(dir="/tmp", prefix="hr-hidden-") as folder:
        run(Path(folder), evidence)
