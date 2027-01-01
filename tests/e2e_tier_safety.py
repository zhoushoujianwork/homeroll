"""Cross-filesystem preview checks. Only generated samples are copied or altered."""
from functools import partial
import os
from pathlib import Path
import tempfile

from e2e_archive_destinations import checked_api, isolated_core
from e2e_functional import make_scene_png


def check(tmp, other, base):
    api = partial(checked_api, base)
    source, local = tmp / "source", tmp / "archive"
    local.mkdir()
    source.mkdir()
    second = other / "peer"
    second.mkdir()
    if local.stat().st_dev == second.stat().st_dev:
        raise RuntimeError("Use a second filesystem for HOMEROLL_TEST_SECOND_VOLUME")
    original = source / "Lake.png"
    make_scene_png(original, 128)
    data = original.read_bytes()
    changed = data[:-1] + bytes([data[-1] ^ 1])
    def scan(folder):
        return api("scan/local", dict(path=str(folder), source_name=folder.name, kind="local"))["source_id"]
    origin = scan(source)
    peer = scan(second)
    api("archive/config", dict(target_kind="local", target_location=str(local),
                               screenshot_mode="original", burst_mode="all"))
    state = api("archive/tiers")
    layout = state["layout"]
    # The synthetic peer may itself live on an automatically selected SSD.
    # Return it to the input row before explicitly assigning it to the bottom.
    if state.get("workspace_auto"):
        layout["levels"][0].extend(layout["levels"].pop(1))
        layout.pop("workspace")
    layout["levels"][0].remove(peer)
    layout["levels"][-1].append(peer)
    layout["release"][origin] = "after"
    preview = api("archive/tiers/preview", dict(revision=state["revision"], layout=layout))
    saved = api("archive/tiers/apply", dict(preview_id=preview["preview_id"], confirm=True))

    def plan(action="release", code=200):
        return api("archive/tiers/run/preview", dict(revision=saved["revision"], action=action), code)
    def expect(kind):
        result = plan()
        summary = result["safety"]
        for label in ("verified", "missing", "unverified", "pending_cloud"):
            n = int(kind == label)
            assert summary[label] == dict(count=n, bytes=n * len(data)), result
        assert bool(result["preview_id"]) == bool(result["items"]) == (kind == "verified")
        assert summary["examples"] == ([] if kind == "verified" else [dict(source=str(original), reason=kind)])
        return result

    expect("missing")
    copy = plan("copy")
    assert "safety" not in copy
    item, = copy["items"]
    targets = [Path(path) for path in item["targets"]]
    assert Path(item["source"]) == original and len(targets) == 2
    assert {p.resolve().parents[2] for p in targets} == {local.resolve(), second.resolve()}
    copied = api("archive/tiers/run/apply", dict(preview_id=copy["preview_id"], confirm=True))
    assert copied["completed"] == 1
    assert all(p.read_bytes() == data for p in targets)
    approved = expect("verified")
    target, = [p for p in targets if second in p.parents]
    target.write_bytes(changed)
    # The old valid preview must not permit a move after a peer changed.
    rejected = api("archive/tiers/run/apply", dict(preview_id=approved["preview_id"], confirm=True))
    assert rejected["completed"] == 0 and rejected["warnings"] and original.read_bytes() == data
    expect("unverified")
    target.write_bytes(data)
    original.write_bytes(changed)
    expect("unverified")
    original.write_bytes(data)
    detached = other / "disconnected"
    second.rename(detached)
    assert not plan(code=409).get("preview_id")
    detached.rename(second)
    expect("verified")
    assert original.read_bytes() == data and all(p.read_bytes() == data for p in targets)
    print("PASS missing, verified, same-size peer and source changes, stale preview, offline and reconnect")


if __name__ == "__main__":
    directory = os.environ.get("HOMEROLL_TEST_SECOND_VOLUME")
    if not directory:
        raise SystemExit("Set HOMEROLL_TEST_SECOND_VOLUME to a writable directory on a second filesystem")
    with tempfile.TemporaryDirectory(prefix="rm-check-") as tmp, \
            tempfile.TemporaryDirectory(dir=directory, prefix="rm-peer-") as peer:
        root = Path(tmp).resolve()
        with isolated_core(root) as base:
            check(root, Path(peer).resolve(), base)
