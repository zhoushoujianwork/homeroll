"""Synthetic video and cross-volume workspace review, recycle and restore."""
from functools import partial
import os
from pathlib import Path
import subprocess
import tempfile
from urllib.parse import urlsplit
from urllib.request import urlopen

from e2e_archive_destinations import checked_api, isolated_core
from e2e_batch_restore import pending
from e2e_workspace import prepare, snapshot


def seed(root, other, base, archived=False):
    folder = root / "SSD"
    folder.mkdir()
    # A short local MP4 container with an INSV extension exercises decoding,
    # not proprietary camera stitching. No network, camera or live catalog.
    subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi",
                    "-i", "testsrc2=size=640x320:rate=10", "-t", "1", "-an",
                    "-c:v", "mpeg4", "-f", "mp4", str(folder / "全景测试.insv")],
                   check=True, timeout=15)
    roots, workspace = prepare(root, base, save=True, other=other)
    api = partial(checked_api, base)
    state = api("archive/tiers")
    revision = state["revision"]
    assert state["layout"]["release"][workspace] == "keep"

    def run(action):
        plan = api("archive/tiers/run/preview", dict(revision=revision, action=action))
        assert len(plan["items"]) == 2, plan
        result = api("archive/tiers/run/apply", dict(preview_id=plan["preview_id"],
                                                    selected_indices=[0, 1], confirm=True))
        assert result["completed"] == 2, result

    run("stage")
    items = api("archive/workspace")["items"]
    assert len(items) == 4, items
    if archived:
        for item in items:
            if "RollMori-Transit" in Path(item["source"]).parts:
                api("archive/workspace", dict(revision=revision, asset_id=item["asset_id"],
                                              sha256=item["sha256"], ready=True))
        run("ready")
        assert api("archive/workspace")["pending_count"] == 2
    return roots, api


def exercise(browser, root, other, base, width, height, locale, theme):
    from e2e_coverage_ui import open_fixture
    from playwright.sync_api import expect

    roots, api = seed(root, other, base)
    before = snapshot(roots)
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme, [
        "/api/archive/workspace", "/api/archive/tiers/run/preview", "/api/archive/tiers/run/apply"])
    posters = []

    def thumbnail(route):
        query = urlsplit(route.request.url).query
        if "poster=1" in query:
            posters.append(query)
        with urlopen(base + "/api/media/file?" + query, timeout=15) as response:
            route.fulfill(body=response.read(), content_type=response.headers["Content-Type"])

    page.route("**/api/media/file?*", thumbnail)
    page.locator(".nav-item").filter(has_text="照片" if locale == "zh-CN" else "Photos").first.click()
    page.locator("[data-workspace-open]").click()
    dialog = page.locator("[data-workspace-album][open]")
    rows = dialog.locator("[data-workspace-item]")
    batch = dialog.locator("[data-workspace-batch]")
    confirm = dialog.locator("[data-workspace-confirm]")
    choices = dialog.locator("[data-workspace-select]")

    def tab(name):
        dialog.locator(f"[data-workspace-tab={name}]").click()

    def check():
        assert dialog.evaluate("""e => e.scrollWidth <= e.clientWidth+1 &&
            e.getBoundingClientRect().bottom <= innerHeight+1 &&
            e.getBoundingClientRect().right <= innerWidth+1""")

    expect(rows).to_have_count(4)
    assert not posters
    dialog.locator("[data-workspace-poster]").first.click()
    page.wait_for_function("() => document.querySelector('[data-workspace-frame]')?.naturalWidth > 0")
    check()
    page.keyboard.press("Escape")
    expect(rows).to_have_count(4)
    assert posters and before == snapshot(roots)
    for target in ("ready", "pending", "ready"):
        for name in ("海边.png", "日落.png"):
            rows.filter(has_text=name).locator("[data-workspace-pick]").click()
        check()
        batch.click()
        expect(dialog.locator(f"[data-workspace-tab={target}]")).to_contain_text(
            "4" if target == "pending" else "2")
        tab(target)
        expect(rows).to_have_count(4 if target == "pending" else 2)
    assert before == snapshot(roots)
    dialog.locator("[data-workspace-preview]").click()
    expect(choices).to_have_count(2)
    choices.nth(0).check()
    choices.nth(1).check()
    confirm.click()
    expect(dialog.locator("[data-workspace-tab=ready]")).to_contain_text("0")
    archived = snapshot(roots)
    assert before.items() <= archived.items() and len(archived) == len(before) + 4

    def review():
        dialog.locator("[data-workspace-release]").click()
        expect(choices).to_have_count(2)
        expect(confirm).to_be_disabled()
        choices.first.check()
        check()

    review()
    page.keyboard.press("Escape")
    expect(dialog.locator("[data-workspace-release]")).to_be_visible()
    assert not pending(api) and archived == snapshot(roots)
    review()
    confirm.click()
    expect(dialog.locator("[data-workspace-release]")).to_be_enabled()
    batch_id, = pending(api)
    assert pending(api)[batch_id] == 1
    log, = api("cleanup/logs")["logs"]
    original = Path(log["original_uri"])
    assert roots[1] in original.parents and "RollMori-Transit" in original.parts
    assert not original.exists() and Path(log["trashed_uri"]).read_bytes() == archived[original]
    assert all(p.read_bytes() == data for p, data in archived.items() if p != original)
    assert [p["selected_indices"] for path, p in writes if path.endswith("/run/apply")] == [[0, 1], [0]]
    assert not errors, errors
    page.close()
    plan = api("cleanup/batches/preview", dict(batch_id=batch_id))
    restored = api("cleanup/batches/restore", dict(batch_id=batch_id, preview_id=plan["preview_id"], confirm=True))
    assert restored["restored_ids"] == [log["id"]] and snapshot(roots) == archived
    print("PASS on-demand poster, batch mark and undo, verified single recycle and restore", width, locale)


if __name__ == "__main__":
    from playwright.sync_api import sync_playwright
    parent = os.environ["HOMEROLL_TEST_SECOND_VOLUME"]
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        for args in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with tempfile.TemporaryDirectory() as tmp, tempfile.TemporaryDirectory(dir=parent) as other:
                root = Path(tmp).resolve()
                with isolated_core(root) as base:
                    exercise(browser, root, Path(other).resolve(), base, *args)
        browser.close()
