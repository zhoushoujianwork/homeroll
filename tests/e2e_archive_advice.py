"""Read-only recommendations and an explicitly confirmed, single-source repair.
Run after make build-core test-desktop, only with a disposable Core.
"""
import os
from functools import partial
from pathlib import Path
from tempfile import TemporaryDirectory

from e2e_archive_destinations import checked_api, isolated_core, make_scene_png


def prepare_advice(root, base):
    api = partial(checked_api, base)
    mobile, disk, target = (root / n for n in ("Phone", "Camera", "Archive"))
    for folder in (mobile, disk, target):
        folder.mkdir()
    make_scene_png(mobile / "Lake.png", 135, tint=1)
    make_scene_png(mobile / "Mountains.png", 114, tint=2)
    make_scene_png(disk / "Garden.png", 105, tint=3)
    make_scene_png(disk / "frame_00001.png", 97, tint=4)
    make_scene_png(disk / "Disconnected.png", 92, tint=5)
    (disk / "View.insv").write_bytes(b"synthetic panorama" * 9000)
    (disk / "Duplicate.png").write_bytes((mobile / "Lake.png").read_bytes())
    # The ordinary source is deliberately indexed first.
    for folder, name in ((disk, "相机导入"), (mobile, "手机直传 · iPhone")):
        api("scan/local", dict(kind="local", path=str(folder), source_name=name))
    (disk / "Disconnected.png").rename(root / "unmounted.png")
    api("archive/config", dict(target_kind="local", target_location=str(target),
                               screenshot_mode="original", burst_mode="all"))
    advice = api("archive/advice")
    assert [advice[key]["count"] for key in ("missing", "mobile", "panorama", "other",
                                             "sequence", "unavailable", "cloud_only")] == [4, 2, 1, 1, 1, 1, 0], advice
    assert advice["missing"]["bytes"] == sum(p.stat().st_size for p in (
        mobile / "Lake.png", mobile / "Mountains.png", disk / "Garden.png", disk / "View.insv"))
    assert [item["group"] for item in advice["actions"]] == ["advice_mobile", "advice_panorama", "advice_other"]
    assert not list(target.iterdir())
    return mobile, disk, target, advice


def exercise(browser, root, base, width, height, locale, theme):
    from playwright.sync_api import expect
    from e2e_coverage_ui import open_fixture
    api = partial(checked_api, base)
    mobile, disk, target, before = prepare_advice(root, base)
    originals = {p: p.read_bytes() for folder in (mobile, disk) for p in folder.iterdir()}
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme,
                                        extra_routes=("/api/archive/advice",))
    page.locator(".nav-item").filter(has_text="归档同步" if locale == "zh-CN" else "Archive").first.click()
    card = page.locator("[data-backup-advice]")
    action = card.locator('[data-advice-group="advice_mobile"]').first
    expect(action).to_be_enabled()
    if locale == "en-US":
        page.evaluate("document.documentElement.style.fontSize='20px'")
    dialog = page.locator("dialog.archive-repair[open]")
    confirm = dialog.locator("button.primary")

    def inspect(el, name):
        expect(el).to_be_visible()
        assert el.evaluate("e => e.scrollWidth <= e.clientWidth + 1 && e.getBoundingClientRect().right <= innerWidth")
        if os.environ.get("ADVICE_SHOTS"):
            page.screenshot(path=str(Path(os.environ["ADVICE_SHOTS"]) / f"{name}-{width}.png"))

    inspect(card, "advice")
    disclosure = card.locator("details > summary")
    disclosure.click()
    expect(card.locator("details dt")).to_have_count(5)
    expect(card.locator('[data-advice-group="advice_panorama"]')).to_be_visible()
    inspect(card, "categories")
    disclosure.click()
    assert not writes
    action.click()
    expect(confirm).to_be_enabled()
    inspect(dialog, "preview")
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(action).to_be_focused()
    assert not list(target.iterdir()) and api("archive/advice") == before
    page.keyboard.press("Enter")
    expect(confirm).to_be_enabled()
    confirm.click()
    expect(dialog).to_have_count(0)
    expect(card.locator('[data-advice-group="advice_panorama"]').first).to_be_visible(timeout=15000)
    expect(action).to_have_count(0)
    inspect(card, "after")
    after = api("archive/advice")
    assert after["missing"]["count"] == 2 and after["mobile"]["count"] == 0
    assert after["sequence"] == before["sequence"] and after["unavailable"] == before["unavailable"]
    assert [path for path, _ in writes] == ["/api/archive/preview"] * 2 + ["/api/jobs/archive"], [p for p,b in writes]
    for _, body in writes[:2]:
        assert body["repair_group"] == "advice_mobile"
        assert body["repair_source_id"] == before["actions"][0]["source_id"]
    assert writes[-1][1]["confirm"] is True
    assert sorted(p.read_bytes() for p in target.rglob("*") if p.is_file()) == sorted(
        data for p, data in originals.items() if p.parent == mobile)
    assert all(p.read_bytes() == data for p, data in originals.items())
    assert not errors, errors
    page.close()


if __name__ == "__main__":
    from playwright.sync_api import sync_playwright
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with sync_playwright() as pw:
        for size in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with TemporaryDirectory(prefix="hr-advice-") as tmp, isolated_core(Path(tmp)) as url:
                browser = pw.chromium.launch(headless=True)
                exercise(browser, Path(tmp), url, *size)
                browser.close()
                print("PASS distinct content, scope, cancel, refresh and original integrity", size)
