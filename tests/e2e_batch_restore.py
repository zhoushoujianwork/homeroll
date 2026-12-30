"""Exercise group boundaries and recovery after a Core restart in a disposable home."""
from functools import partial
import os
from pathlib import Path
import tempfile

from e2e_archive_destinations import checked_api, isolated_core, make_scene_png


def create_batch(root, api, name, count, tint):
    folder = root / name
    master = folder / "master.png"
    make_scene_png(master, 48, tint)
    original = master.read_bytes()
    for index in range(count):
        (folder / f"IMG_{index:04}.png").write_bytes(original)
    api("scan/local", dict(kind="local", path=str(folder), source_name=name))
    groups = api("cleanup/preview", {"scope": "exact"})["groups"]
    group, = [g for g in groups if Path(g["keep_uri"]).parent == folder]
    items = group["redundant"]
    assert len(items) == count and all(item["action"] == "move_to_trash" for item in items)
    result = api("cleanup/execute", {"items": items, "confirm": True})
    assert result["trashed_count"] == count
    logs = result["logs"]
    batch, = set(log["batch_id"] for log in logs)
    assert batch and len(logs) == count
    for log in logs:
        trash = Path(log["trashed_uri"])
        assert root.resolve() in trash.resolve().parents and trash.read_bytes() == original
        assert not Path(log["original_uri"]).exists()
    assert Path(group["keep_uri"]).read_bytes() == original
    return batch, logs, original


def pending(api):
    return {row["batch_id"]: row["count"] for row in api("cleanup/batches")["batches"]}


def exercise(root):
    with isolated_core(root) as base:
        api = partial(checked_api, base)
        batch, logs, data = create_batch(root, api, "First", 65, 1)
        other, untouched, _ = create_batch(root, api, "Second", 2, 8)
        assert pending(api) == {batch: 65, other: 2}
        assert len(api("cleanup/logs")["logs"]) == 60
        stale = api("cleanup/batches/preview", dict(batch_id=batch))
        assert len(stale["items"]) == 65 and stale["preview_id"]
    with isolated_core(root) as base:
        api = partial(checked_api, base)
        assert pending(api) == {batch: 65, other: 2}
        apply = "cleanup/batches/restore"
        api(apply, dict(batch_id=batch, preview_id=stale["preview_id"], confirm=True), 409)
        first, second = (Path(log["original_uri"]) for log in logs[:2])
        first.write_bytes(b"occupied before preview")
        review = api("cleanup/batches/preview", dict(batch_id=batch))
        assert review["batch_id"] == batch
        assert {it["log"]["id"] for it in review["items"]} == {log["id"] for log in logs}
        assert [it["blocked"] for it in review["items"] if it["blocked"]] == ["occupied"]
        assert all(Path(log["trashed_uri"]).is_file() for log in logs)
        # A newly free path was not authorized. A newly occupied path is also protected.
        first.rename(root / "moved-away")
        second.write_bytes(b"occupied after preview")
        body = dict(batch_id=batch, preview_id=review["preview_id"], confirm=True)
        result = api(apply, body)
        assert set(result["restored_ids"]) == {log["id"] for log in logs[2:]}
        assert {item["log_id"] for item in result["skipped"]} == {log["id"] for log in logs[:2]}
        api(apply, body, 409)
        assert not first.exists() and second.read_bytes() == b"occupied after preview"
        assert pending(api) == {batch: 2, other: 2}
        second.rename(root / "also-moved")
        retry = api("cleanup/batches/preview", dict(batch_id=batch))
        assert len(retry["items"]) == 2
        result = api(apply, dict(body, preview_id=retry["preview_id"]))
        assert len(result["restored_ids"]) == 2 and not result["skipped"]
        assert pending(api) == {other: 2}
        assert all(Path(log["original_uri"]).read_bytes() == data for log in logs)
        assert all(Path(log["trashed_uri"]).is_file() for log in untouched)


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with tempfile.TemporaryDirectory(prefix="rm-batch-") as tmp:
        exercise(Path(tmp))
    print("PASS 65-file recovery, restart, conflicts before and after preview, replay, task isolation")
