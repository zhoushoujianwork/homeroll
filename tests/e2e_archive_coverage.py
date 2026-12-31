"""Exercise scoped local repair through a real disposable Core and loopback bucket."""
import os
import tempfile
import threading
from functools import partial
from pathlib import Path

from e2e_archive_destinations import BUCKET, Bucket, checked_api, isolated_core, make_scene_png, run_archive


def exercise(root, base, bucket):
    api = partial(checked_api, base)
    target = root / "archive"
    config = dict(target_kind="s3-oss", target_location=str(target), screenshot_mode="original",
                  burst_mode="all", cloud=dict(endpoint=f"http://127.0.0.1:{bucket.server_port}",
                                              region="us-east-1", bucket=BUCKET, prefix="album", path_style=True))

    def scan(name, file, tint):
        path = root / name / file
        make_scene_png(path, 42, tint)
        assert api("scan/local", dict(kind="local", path=str(path.parent), source_name=name))["new_assets"] == 1
        return path, path.read_bytes()

    cloud = scan("Camera", "old.png", 1)
    api("archive/config", config)
    run_archive(api, api("archive/preview", {"config": api("archive/config")}))
    assert bucket.media("album") == [cloud[1]]
    fresh = scan("Camera", "new.png", 2)
    other = scan("Phone", "private.png", 3)
    api("archive/config", dict(config, target_kind="both"))
    cfg = api("archive/config")
    requests = []
    original = bucket.finish_request

    def record(request, address):
        requests.append(address)
        return original(request, address)

    bucket.finish_request = record

    def coverage():
        return {row["name"]: row for row in api("archive/coverage")["sources"]}

    rows = coverage()
    src = rows["Camera"]["source_id"]
    assert rows["Camera"]["coverage"]["cloud_only"] == dict(count=1, bytes=len(cloud[1]))
    assert rows["Camera"]["coverage"]["missing"] == dict(count=1, bytes=len(fresh[1]))
    assert rows["Phone"]["coverage"]["missing"]["count"] == 1
    # Compare both groups locally even when the app is configured for a cloud target.
    existing = root / "Legacy"
    existing.mkdir()
    for name, (_, data) in (("Vacation", cloud), ("Summer", fresh), ("Private", other)):
        (existing / (name + ".png")).write_bytes(data)
    found = api("archive/existing/preview", dict(source_id=src, root=str(existing), include_large=False))
    assert {Path(i["source_path"]).name for i in found["items"]} == {"old.png", "new.png"}
    result = api("archive/existing/apply", dict(preview_id=found["preview_id"], confirm=True))
    assert result["registered"] == 2 and not requests
    assert coverage() == rows
    # Recording the two matches may not silently alter either repair plan.
    # A new directory at the same path cannot inherit the earlier approval.
    target.mkdir(exist_ok=True)
    stale = api("archive/preview", dict(config=cfg, repair_source_id=src, repair_group="missing"))
    parked = target.rename(root / "previous-archive")
    target.mkdir()
    api("jobs/archive", dict(preview_id=stale["preview_id"], confirm=True), 409)
    assert not list(target.iterdir()) and not list(parked.iterdir()) and not requests
    target.rmdir()
    parked.rename(target)
    stored = []
    for group, item, result in (("missing", fresh, "local_only"), ("cloud_only", cloud, "both")):
        scope = dict(repair_source_id=src, repair_group=group)
        preview = api("archive/preview", dict(config=cfg, **scope))
        assert all(preview[k] == v for k, v in scope.items())
        assert not preview.get("auto_preview_id") and not preview.get("pull")
        plan, = preview["plans"]
        assert plan["target_kind"] == "local" and plan["copy_count"] == 1
        token = preview["preview_id"]
        api("jobs/archive", dict(preview_id=token, confirm=False), 400)
        assert sorted(p.read_bytes() for p in target.rglob("*.png")) == sorted(stored)
        job = run_archive(api, preview)
        assert job["archive_repair_source_id"] == src and job["archive_repair_group"] == group
        api("jobs/archive", dict(preview_id=token, confirm=True), 409)
        stored.append(item[1])
        assert sorted(p.read_bytes() for p in target.rglob("*.png")) == sorted(stored)
        rows = coverage()
        assert rows["Camera"]["coverage"][result]["count"] == 1
        assert rows["Camera"]["coverage"][group]["count"] == 0
        assert rows["Phone"]["coverage"]["missing"]["count"] == 1
        assert not requests, "local repair contacted cloud storage"
    assert api("archive/config")["target_kind"] == "both"
    assert not api("archive/auto")["enabled"]
    assert all(p.read_bytes() == data for p, data in (cloud, fresh, other))


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with tempfile.TemporaryDirectory(prefix="hr-coverage-") as folder, Bucket() as bucket:
        worker = threading.Thread(target=bucket.serve_forever, daemon=True)
        worker.start()
        try:
            with isolated_core(Path(folder)) as url:
                exercise(Path(folder), url, bucket)
        finally:
            bucket.shutdown()
            worker.join()
    print("PASS scoped local repair, confirmation, no remote requests, source integrity")
