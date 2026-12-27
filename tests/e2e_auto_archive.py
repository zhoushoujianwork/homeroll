#!/usr/bin/env python3
"""Verify a single local archive grant across restarts, using disposable photos only."""

import shutil
import tempfile
import time
from functools import partial
from pathlib import Path

from e2e_archive_destinations import checked_api, isolated_core, make_scene_png


def wait_for(api, state, pending):
    for _ in range(240):
        status = api("archive/auto")
        if status["state"] == state and status["pending"] == pending:
            return
        time.sleep(0.1)
    raise AssertionError(status)


def exercise(tmp):
    source, target = tmp / "inbox", tmp / "archive"
    for i in range(35):
        make_scene_png(source / f"image{i}.png", 36, tint=i)
    scan = {"kind": "local", "source_name": "Test", "path": str(source)}
    cfg = {"target_kind": "local", "target_location": str(target), "burst_mode": "all", "screenshot_mode": "original"}
    available = shutil.disk_usage(tmp).free
    reserve = 50_000_000_000 if available > 51_000_000_000 else 10_000_000_000
    with isolated_core(tmp) as base:
        api = partial(checked_api, base)
        assert api("scan/local", scan)["new_assets"] == 35
        preview = api("archive/preview", {"config": api("archive/config", cfg)})
        assert not target.exists() and not api("archive/auto")["enabled"]
        grant = {"enabled": True, "confirm": True, "preview_id": preview["auto_preview_id"], "reserve_bytes": reserve}
        api("archive/auto", {**grant, "confirm": False}, 400)
        api("archive/auto", {**grant, "preview_id": preview["preview_id"]}, 409)
        assert not target.exists()
        status = api("archive/auto", grant)
        assert status["enabled"] and status["reserve_bytes"] == reserve
        if available < reserve + 100_000_000:
            # Small CI volumes must never need to override a real safety threshold.
            if available < reserve:
                wait_for(api, "low_space", 35)
                assert not target.exists()
            api("archive/auto", {"enabled": False, "confirm": True})
            return
        wait_for(api, "waiting", 3)
        assert api("archive/config")["local_archived_count"] == 32
        assert not api("archive/config").get("last_aligned_at")
        assert any(j.get("archive_auto") for j in api("jobs")["jobs"])
        # Let the same grant handle newly scanned items from an existing source.
        make_scene_png(source / "new.png", 49, tint=17)
        assert api("scan/local", scan)["new_assets"] == 1
    with isolated_core(tmp) as base:
        api = partial(checked_api, base)
        wait_for(api, "idle", 0)
        assert api("archive/auto")["reserve_bytes"] == reserve
        assert api("archive/config")["local_archived_count"] == 36
        assert sorted(f.read_bytes() for f in source.glob("*.png")) == sorted(f.read_bytes() for f in target.rglob("*.png"))
        assert not api("archive/auto", {"enabled": False, "confirm": True})["enabled"]
        api("archive/auto", grant, 409)
    with isolated_core(tmp) as base:
        assert checked_api(base, "archive/auto")["state"] == "off"
    print("Automatic archive verified: one approval, restart, 36 exact copies, persisted stop")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="hr-auto-") as directory:
        exercise(Path(directory))
