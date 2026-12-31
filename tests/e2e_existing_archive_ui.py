"""Review archive recognition with the real Core and a synthetic local library."""
from functools import partial
import os
from pathlib import Path
import tempfile

from playwright.sync_api import expect, sync_playwright
from e2e_archive_destinations import checked_api, isolated_core
from e2e_coverage_ui import open_fixture
from e2e_existing_archive import APPLY, ENDPOINT, PREVIEW, fixture, history, snapshot


def exercise(browser, root, base, width, height, locale, theme):
    api = partial(checked_api, base)
    ids, legacy = fixture(root, api)
    # Sparse, distinct files with the same content. Keep them out of the
    # in-memory snapshot and check their identity and timestamps separately.
    before = snapshot(root)
    movies = (root / "Camera" / "video.mp4", legacy / "old.mp4")
    for item in movies:
        with item.open("wb") as stream:
            stream.truncate(256_000_000)
    api("scan/local", dict(kind="local", path=str(root / "Camera"), source_name="Camera"))
    def unchanged():
        return [(p.stat().st_ino, p.stat().st_size, p.stat().st_mtime_ns) for p in movies]
    original = unchanged()
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme,
                                        ["/api/" + path for path in (ENDPOINT, PREVIEW, APPLY, ENDPOINT + "/task")])
    page.locator(".nav-item").filter(has_text="归档同步" if locale == "zh-CN" else "Archive").first.click()
    page.locator(".archive-coverage select").select_option(label="Camera")
    if locale == "en-US":
        page.evaluate("document.documentElement.style.fontSize='20px'")
    opener = page.locator("[data-existing-open]")
    dialog = page.locator("dialog.existing-backup[open]")
    apply = dialog.locator("[data-existing-apply]")

    def inspect(stage):
        assert dialog.evaluate("""d => d.matches(':modal') && d.contains(document.activeElement)
            && d.scrollWidth <= d.clientWidth + 1 && d.getBoundingClientRect().height <= innerHeight""")
        if os.environ.get("EXISTING_SCREENSHOTS"):
            page.screenshot(path=str(Path(os.environ["EXISTING_SCREENSHOTS"]) / f"{stage}-{width}.png"))

    def preview():
        opener.click()
        dialog.locator("[data-existing-root]").fill(str(legacy))
        expect(dialog.locator("[data-existing-large]")).not_to_be_checked()
        dialog.locator("[data-existing-preview]").click()
        expect(apply).to_be_enabled()
        expect(dialog.locator("[data-existing-item]")).to_have_count(2)
        expect(dialog).to_contain_text("Renamed.png")
        expect(dialog).not_to_contain_text("another.png")
        assert history(api, ids["Camera"]) == []

    preview()
    inspect("preview")
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(opener).to_be_focused()
    assert original == unchanged()
    preview()
    apply.click()
    expect(dialog.locator("[data-existing-result]")).to_be_visible()
    assert len(history(api, ids["Camera"])) == 2 and not history(api, ids["Phone"])
    assert [p for p, _ in writes] == ["/api/" + path for path in (PREVIEW, PREVIEW, APPLY)]
    for _, body in writes[:2]:
        assert body["source_id"] == ids["Camera"] and body["root"] == str(legacy)
        assert not body.get("include_large")
    assert writes[-1][1]["confirm"] is True and writes[-1][1]["preview_id"]
    inspect("registered")
    dialog.locator("[data-existing-close]").first.click()
    expect(dialog).to_have_count(0)
    opener.click()
    dialog.locator("[data-existing-history]").click()
    expect(dialog).to_contain_text("Renamed.png")
    assert not errors, errors
    assert original == unchanged()
    page.keyboard.press("Escape")
    opener.click()
    dialog.locator("[data-existing-root]").fill(str(legacy))
    dialog.locator("[data-existing-large]").check()
    dialog.locator("[data-existing-preview]").click()
    dialog.locator("[data-existing-pause]").click()
    resume = dialog.locator("[data-existing-resume]")
    expect(resume).to_be_enabled()
    inspect("paused")
    page.keyboard.press("Escape")
    opener.click()
    expect(resume).to_be_enabled()
    expect(dialog.locator("[data-existing-folder]")).to_have_attribute("title", str(legacy))
    resume.click()
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    opener.click()
    expect(apply).to_be_enabled(timeout=15000)
    expect(dialog).to_contain_text("old.mp4")
    expect(dialog.locator("[data-existing-task]")).to_have_attribute("data-existing-task","completed")
    inspect("large")
    assert len(history(api, ids["Camera"])) == 2
    apply.click()
    expect(dialog.locator("[data-existing-result]")).to_be_visible(timeout=15000)
    assert len(history(api, ids["Camera"])) == 3
    assert [body["action"] for path, body in writes if path.endswith("/task")] == ["start","pause","resume"]
    assert original == unchanged() and not errors, errors
    for p in movies:
        p.unlink()
    assert before == snapshot(root)
    page.close()


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with sync_playwright() as pw:
        for size in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with tempfile.TemporaryDirectory(prefix="rm-existing-ui-", dir="/tmp") as tmp:
                root = Path(tmp).resolve()
                with isolated_core(root) as base:
                    browser = pw.chromium.launch(headless=True)
                    exercise(browser, root, base, *size)
                    browser.close()
                    print("PASS existing copy review, cancel, registration and history", size)
