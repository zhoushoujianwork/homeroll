"""Check source health against a private ledger and real temporary folders."""
from functools import partial
from pathlib import Path
import tempfile
import time

from e2e_archive_destinations import checked_api, isolated_core, run_archive
from e2e_functional import make_scene_png


def prepare_inventory(tmp, base):
    api = partial(checked_api, base)
    camera, drive, archive = tmp / "Camera", tmp / "Travel", tmp / "Archive"
    make_scene_png(camera / "April.png", 180)
    make_scene_png(camera / "July.png", 96, tint=14)
    originals = [p.read_bytes() for p in camera.glob("*.png")]
    camera_id = api("scan/local", {"source_name": "家庭相册", "kind": "local",
                                   "path": str(camera)})["source_id"]
    api("archive/config", {"target_kind": "local", "target_location": str(archive),
                           "screenshot_mode": "original", "burst_mode": "all"})
    plan = api("archive/preview", {"config": api("archive/config")})
    run_archive(api, plan)
    assert sorted(p.read_bytes() for p in archive.rglob("*.png")) == sorted(originals)
    make_scene_png(drive / "Island.png", 120, tint=20)
    (drive / "April.png").write_bytes(originals[0])
    drive_id = api("scan/local", {"source_name": "旅行移动硬盘", "kind": "local",
                                  "path": str(drive)})["source_id"]

    def health():
        return {row["source_id"]: row for row in api("sources/health")["sources"]}

    initial = health()
    assert initial[camera_id] == dict(source_id=camera_id, state="online",
                                      archived_assets=2, archived_bytes=sum(map(len, originals)))
    assert initial[drive_id] == dict(source_id=drive_id, state="online",
                                     archived_assets=1, archived_bytes=len(originals[0]))
    offline = tmp / "Detached"
    drive.rename(offline)
    before = api("jobs")
    assert health()[drive_id] == dict(initial[drive_id], state="offline")
    assert api("jobs") == before, "Checking health must not launch a scan"
    return drive_id, drive, offline, initial


def exercise(tmp, base):
    api = partial(checked_api, base)
    source_id, drive, offline, initial = prepare_inventory(tmp, base)
    before = {p.name: p.read_bytes() for p in offline.iterdir()}

    def rescan(expected):
        started = api("jobs/rescan", {"source_id": source_id}, 202)
        for _ in range(100):
            job = next(j for j in api("jobs")["jobs"] if j["id"] == started["id"])
            if job["status"] != "running":
                assert job["status"] == expected and job["location"] == source_id, job
                return job
            time.sleep(.05)
        raise RuntimeError("Rescan timed out")

    assert rescan("failed")["error"]
    offline.rename(drive)
    assert {s["source_id"]: s for s in api("sources/health")["sources"]} == initial
    assert rescan("completed")["skipped_unchanged"] == 2
    assert before == {p.name: p.read_bytes() for p in drive.iterdir()}
    print("PASS archived bytes, offline state, reconnect and scoped retry with no source writes")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="rm-inventory-") as folder:
        root = Path(folder)
        with isolated_core(root) as address:
            exercise(root, address)
