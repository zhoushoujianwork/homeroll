"""Check existing backups in a private ledger. Never use a production endpoint."""
from functools import partial
import os
from pathlib import Path
import tempfile

from e2e_archive_destinations import checked_api, isolated_core, make_scene_png

ENDPOINT = "archive/existing"
PREVIEW = ENDPOINT + "/preview"
APPLY = ENDPOINT + "/apply"


def fixture(root, api):
    legacy = root / "Existing"
    managed = root / "Archive"
    managed.mkdir()
    legacy.mkdir()
    camera = root / "Camera"
    phone = root / "Phone"
    for index, name in enumerate(("Portrait", "Summer", "Camera", "Trip")):
        make_scene_png(camera / (name + ".png"), 60 + index, tint=index)
    make_scene_png(phone / "another.png", 47, tint=8)
    for folder in (camera, phone):
        api("scan/local", dict(kind="local", path=str(folder), source_name=folder.name))
    api("archive/config", dict(target_kind="local", target_location=str(managed),
                              screenshot_mode="original", burst_mode="all"))
    ids = {s["name"]: s["source_id"] for s in api("archive/coverage")["sources"]}
    # An unrelated phone is backed up in the same directory. A valid match
    # may be renamed, but the same bytes at two paths must count only once.
    for key, name in [("Portrait", "Renamed"), ("Summer", "July"), ("Summer", "August")]:
        (legacy / (name + ".png")).write_bytes((camera / (key + ".png")).read_bytes())
    (legacy / "another.png").write_bytes((phone / "another.png").read_bytes())
    data = (camera / "Trip.png").read_bytes()
    (legacy / "Trip.png").write_bytes(data[:-1] + bytes([data[-1] ^ 1]))
    package = legacy / "Protected.photoslibrary"
    package.mkdir()
    (package / "Camera.png").write_bytes((camera / "Camera.png").read_bytes())
    return ids, legacy


def snapshot(root):
    return {p: p.read_bytes() for folder in ("Existing", "Archive", "Camera", "Phone")
            for p in (root / folder).rglob("*") if p.is_file()}


def history(api, source):
    return api(ENDPOINT + "?source_id=" + source)["items"]


def exercise(root):
    with isolated_core(root) as base:
        api = partial(checked_api, base)
        ids, legacy = fixture(root, api)
        source = ids["Camera"]
        before = snapshot(root)
        coverage = api("archive/coverage")
        body = dict(source_id=source, root=str(legacy), include_large=False)
        api(PREVIEW, dict(body, root=str(root / "Camera")), 400)
        plan = api(PREVIEW, body)
        assert plan["checked"] == 4 and plan["unmatched"] == 2
        assert len(plan["items"]) == 2 and plan["preview_id"]
        assert {Path(row["source_path"]).stem for row in plan["items"]} == {"Portrait", "Summer"}
        assert history(api, source) == [] and before == snapshot(root)
        token = dict(preview_id=plan["preview_id"], confirm=True)
        api(APPLY, dict(token, confirm=False), 400)
        assert history(api, source) == []
        # A same-length change after approval must prevent the entire transaction.
        changed = Path(plan["items"][-1]["backup_path"])
        assert legacy in changed.parents
        changed.write_bytes(b"x" * len(before[changed]))
        api(APPLY, token, 409)
        assert history(api, source) == []
        changed.write_bytes(before[changed])
        retry = api(PREVIEW, body)
        token["preview_id"] = retry["preview_id"]
        result = api(APPLY, token)
        assert result == dict(registered=2, bytes=sum(i["bytes"] for i in retry["items"]))
        api(APPLY, token, 409)
        assert not history(api, ids["Phone"])
        assert api("archive/coverage") == coverage
        assert before == snapshot(root)
    with isolated_core(root) as base:
        api = partial(checked_api, base)
        saved = history(api, source)
        assert len(saved) == 2 and all(r["verified_at"] for r in saved)
        assert {r["asset_id"] for r in saved} == {r["asset_id"] for r in retry["items"]}
        api(APPLY, token, 409)
        assert before == snapshot(root)


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with tempfile.TemporaryDirectory(prefix="rm-existing-", dir="/tmp") as tmp:
        exercise(Path(tmp).resolve())
    print("PASS existing copies, identity, protected packages, atomic registration, restart and unchanged files")
