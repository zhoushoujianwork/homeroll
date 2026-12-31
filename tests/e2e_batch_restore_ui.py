"""Verify the batch review with an isolated desktop Core and disposable files."""
from functools import partial
import os
from pathlib import Path
import tempfile

from e2e_archive_destinations import checked_api, isolated_core
from e2e_batch_restore import create_batch, pending
from e2e_coverage_ui import open_fixture
from playwright.sync_api import expect, sync_playwright


def exercise(browser, root, base, width, height, locale, theme):
    api = partial(checked_api, base)
    other, untouched, _ = create_batch(root, api, "Phone", 2, 9)
    batch, logs, original = create_batch(root, api, "Camera", 4, 1)
    before, after = (Path(log["original_uri"]) for log in logs[:2])
    before.write_bytes(b"new file")
    batches = "/api/cleanup/batches"
    preview, apply = batches + "/preview", batches + "/restore"
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme,
                                        (preview, apply, batches, "/api/cleanup/logs"))
    page.locator(".nav-item").filter(has_text="去重清理" if locale == "zh-CN" else "Dedupe").first.click()
    page.locator(".dd-trash-btn").click()
    if locale == "en-US":
        page.evaluate("document.documentElement.style.fontSize='20px'")
    button = page.locator(f'[data-batch-preview="{batch}"]')
    dialog = page.locator("dialog.batch-restore[open]")
    confirm = dialog.locator("[data-batch-confirm]")

    def inspect(name):
        assert dialog.evaluate("""d => d.matches(':modal') && d.contains(document.activeElement)
            && d.scrollWidth <= d.clientWidth + 1 && d.getBoundingClientRect().height <= innerHeight""")
        if os.environ.get("BATCH_SCREENSHOTS"):
            page.screenshot(path=str(Path(os.environ["BATCH_SCREENSHOTS"]) / f"{name}-{width}.png"))

    expect(page.locator("[data-batch-preview]")).to_have_count(2)
    button.click()
    expect(confirm).to_be_enabled()
    expect(dialog.locator("[data-batch-item]")).to_have_count(4)
    expect(dialog.locator('[data-batch-blocked="occupied"]')).to_have_count(1)
    inspect("preview")
    skipped = dialog.get_by_role("checkbox")
    skipped.check()
    expect(dialog.locator("[data-batch-item]")).to_have_count(1)
    skipped.uncheck()
    expect(dialog.locator("[data-batch-item]")).to_have_count(4)
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(button).to_be_focused()
    assert [path for path, _ in writes] == [preview]
    assert pending(api) == {batch: 4, other: 2}
    page.keyboard.press("Enter")
    expect(confirm).to_be_enabled()
    after.write_bytes(b"late conflict")
    confirm.click()
    expect(dialog.locator('[data-batch-result="2"]')).to_be_visible()
    inspect("partial")
    assert [path for path, _ in writes] == [preview, preview, apply]
    assert all(payload["batch_id"] == batch for _, payload in writes)
    assert writes[-1][1]["confirm"] is True and writes[-1][1]["preview_id"]
    assert before.read_bytes() == b"new file" and after.read_bytes() == b"late conflict"
    assert all(Path(log["original_uri"]).read_bytes() == original for log in logs[2:])
    assert all(Path(log["trashed_uri"]).is_file() for log in untouched)
    assert pending(api) == {batch: 2, other: 2}
    dialog.locator("[data-batch-done]").click()
    expect(dialog).to_have_count(0)
    expect(page.locator("[data-restore-preview]")).to_have_count(4)
    button.click()
    expect(dialog.locator('[data-batch-blocked="occupied"]')).to_have_count(2)
    assert not confirm.count() or confirm.is_disabled()
    before.rename(root / "saved-before")
    after.rename(root / "saved-after")
    dialog.locator("[data-batch-retry]").click()
    expect(confirm).to_be_enabled()
    expect(dialog.locator("[data-batch-blocked]")).to_have_count(0)
    confirm.click()
    expect(dialog.locator('[data-batch-result="2"]')).to_be_visible()
    dialog.locator("[data-batch-done]").click()
    expect(button).to_have_count(0)
    expect(page.locator("[data-restore-preview]")).to_have_count(2)
    assert pending(api) == {other: 2}
    assert before.read_bytes() == after.read_bytes() == original
    assert (root / "saved-before").read_bytes() == b"new file"
    assert (root / "saved-after").read_bytes() == b"late conflict"
    assert all(Path(log["trashed_uri"]).is_file() for log in untouched)
    assert not errors, errors
    page.close()


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with sync_playwright() as pw:
        for size in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with tempfile.TemporaryDirectory(prefix="rm-batch-ui-") as tmp, isolated_core(Path(tmp)) as base:
                browser = pw.chromium.launch(headless=True)
                exercise(browser, Path(tmp), base, *size)
                browser.close()
                print("PASS batch review, cancel, partial recovery, no eligible files", size)
