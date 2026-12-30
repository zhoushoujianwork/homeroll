"""Preview and undo an exact-copy cleanup inside a temporary home on loopback."""
from functools import partial
import os
from pathlib import Path
import tempfile

from e2e_archive_destinations import checked_api, isolated_core, make_scene_png
from e2e_coverage_ui import open_fixture
from playwright.sync_api import expect, sync_playwright


def setup(root, api):
    folder = root / "Photos"
    first = folder / "2025" / "original.png"
    second = folder / "2024" / ("副本" * 24 + ".png")
    make_scene_png(first, 72)
    data = first.read_bytes()
    second.parent.mkdir()
    second.write_bytes(data)
    api("scan/local", dict(kind="local", path=str(folder), source_name="Fixture"))
    assert not api("cleanup/preview", {"scope": "similar"})["trashable_count"]
    plan = api("cleanup/preview", {"scope": "exact"})
    group, = plan["groups"]
    item, = group["redundant"]
    assert item["action"] == "move_to_trash" and group["cluster_kind"] == "exact"
    source = Path(item["uri"])
    kept = Path(group["keep_uri"])
    assert {source, kept} == {first, second} and kept.read_bytes() == source.read_bytes()
    result = api("cleanup/execute", {"confirm": True, "items": [item]})
    log, = result["logs"]
    trash = Path(log["trashed_uri"])
    assert root.resolve() in trash.resolve().parents
    assert trash.read_bytes() == data and not source.exists() and kept.read_bytes() == data
    return log, kept, source, trash, data


def exercise(browser, root, base, width, height, locale, theme):
    api = partial(checked_api, base)
    log, kept, source, trash, data = setup(root, api)
    preview_path = "/api/cleanup/restore/preview"
    apply_path = "/api/cleanup/restore"
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme,
                                         (preview_path, apply_path, "/api/cleanup/logs", "/api/cleanup/batches"))
    page.locator(".nav-item").filter(has_text="去重清理" if locale == "zh-CN" else "Dedupe").first.click()
    page.locator(".dd-trash-btn").click()
    button = page.locator("[data-restore-preview]").first
    dialog = page.locator("dialog.cleanup-restore[open]")
    confirm = dialog.locator("[data-restore-confirm]")

    def inspect(name):
        expect(dialog).to_be_visible()
        assert dialog.evaluate("""d => d.matches(':modal') && d.contains(document.activeElement)
            && d.scrollWidth <= d.clientWidth + 1 && d.getBoundingClientRect().height <= innerHeight""")
        if os.environ.get("RESTORE_SCREENSHOTS"):
            page.screenshot(path=str(Path(os.environ["RESTORE_SCREENSHOTS"]) / f"{name}-{width}.png"))

    if locale == "en-US":
        page.evaluate("document.documentElement.style.fontSize='20px'")
    button.click()
    expect(confirm).to_be_enabled()
    expect(dialog).to_contain_text(str(source))
    inspect("ready")
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(button).to_be_focused()
    assert not source.exists() and trash.read_bytes() == kept.read_bytes() == data
    source.write_bytes(b"new occupant")
    page.keyboard.press("Enter")
    expect(dialog.locator('[data-restore-blocked="occupied"]')).to_be_visible()
    assert not confirm.count() or confirm.is_disabled()
    inspect("occupied")
    assert source.read_bytes() == b"new occupant" and trash.read_bytes() == data
    assert [path for path, _ in writes] == [preview_path, preview_path]
    source.rename(root / "occupant")
    dialog.locator("[data-restore-retry]").click()
    expect(confirm).to_be_enabled()
    confirm.click()
    expect(dialog).to_have_count(0)
    expect(button).to_have_count(0)
    assert [path for path, _ in writes] == [preview_path] * 3 + [apply_path], writes
    body = writes[-1][1]
    assert body["confirm"] is True and body["preview_id"] and body["log_id"] == log["id"]
    assert source.read_bytes() == kept.read_bytes() == data and not trash.exists()
    assert (root / "occupant").read_bytes() == b"new occupant"
    # The trash endpoint lists pending files only. Read back the exact log separately.
    assert api("cleanup/logs")["logs"] == []
    restored = api("cleanup/restore/preview", {"log_id": log["id"]})
    assert restored["log"]["status"] == restored["blocked"] == "restored"
    assert not restored["preview_id"]
    assert not errors, errors
    page.close()


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with sync_playwright() as pw:
        for size in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with tempfile.TemporaryDirectory(prefix="rm-review-") as folder, isolated_core(Path(folder)) as url:
                browser = pw.chromium.launch(headless=True)
                exercise(browser, Path(folder), url, *size)
                browser.close()
                print("PASS exact preview, trash, cancel, conflict, retry, restore", size)
