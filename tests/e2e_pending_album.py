"""Two-step, reversible workspace review. Only disposable local originals."""
from functools import partial
from pathlib import Path
import tempfile
from urllib.parse import urlsplit
from urllib.request import urlopen

from e2e_archive_destinations import checked_api, isolated_core
from e2e_workspace import prepare, snapshot


def seed(root, base):
    roots, _ = prepare(root, base, save=True)
    api = partial(checked_api, base)
    revision = api("archive/tiers")["revision"]
    plan = api("archive/tiers/run/preview", dict(revision=revision, action="stage"))
    result = api("archive/tiers/run/apply", dict(preview_id=plan["preview_id"],
                                                confirm=True, selected_indices=[0, 1]))
    assert result["completed"] == 2
    state = api("archive/workspace?ready=false")
    assert state["pending_count"] == 3 and state["ready_count"] == 0
    return roots, api


def mark(api, ready):
    state = api("archive/workspace?ready=" + ("false" if ready else "true"))
    row = state["items"][0]
    assert api("archive/workspace", dict(revision=state["revision"], asset_id=row["asset_id"],
                                         sha256=row["sha256"], ready=ready))["ok"]


def check_setup_and_restart(browser, root):
    from e2e_coverage_ui import open_fixture
    from playwright.sync_api import expect

    with isolated_core(root) as base:
        page, writes, errors = open_fixture(browser, base, 880, 620, "zh-CN", "light",
                                            ["/api/archive/workspace"])
        page.locator(".nav-item").filter(has_text="照片").first.click()
        page.locator("[data-workspace-open]").click()
        page.locator("[data-workspace-setup]").click()
        expect(page.locator("[data-tier-workspace]")).to_be_visible()
        assert not errors and not [p for p, _ in writes if p.startswith("/api/archive/")]
        page.close()
        roots, api = seed(root, base)
        mark(api, True)
        original = api("archive/workspace?ready=true")["items"]
        before = snapshot(roots)

    disconnected = root / "disconnected"
    roots[2].rename(disconnected)
    with isolated_core(root) as base:
        api = partial(checked_api, base)
        ready = api("archive/workspace?ready=true")
        assert ready["items"] == original and len(original) == 1
        api("archive/tiers/run/preview", dict(revision=ready["revision"], action="ready"), 409)
        mark(api, False)
        assert api("archive/workspace")["pending_count"] == 3
        assert not roots[2].exists()
        disconnected.rename(roots[2])
        assert snapshot(roots) == before
    print("PASS unconfigured setup, restart, offline review and undo")


def exercise(browser, root, base, width, height, locale, theme):
    from e2e_coverage_ui import open_fixture
    from playwright.sync_api import expect
    roots, api = seed(root, base)
    before = snapshot(roots)
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme, [
        "/api/archive/workspace", "/api/archive/tiers/run/preview", "/api/archive/tiers/run/apply"])

    def thumbnail(route):
        query = urlsplit(route.request.url).query
        with urlopen(base + "/api/media/file?" + query, timeout=5) as response:
            route.fulfill(body=response.read(), content_type="image/png")

    page.route("**/api/media/file?*", thumbnail)
    page.locator(".nav-item").filter(has_text="照片" if locale == "zh-CN" else "Photos").first.click()
    opener = page.locator("[data-workspace-open]")
    dialog = page.locator("dialog[data-workspace-album][open]")
    rows = dialog.locator("[data-workspace-item]")
    toggle = dialog.locator("[data-workspace-toggle]")
    preview = dialog.locator("[data-workspace-preview]")
    confirm = dialog.locator("[data-workspace-confirm]")

    def check_layout():
        assert dialog.evaluate("""e => e.scrollWidth <= e.clientWidth + 1 &&
            e.getBoundingClientRect().bottom <= innerHeight + 1 &&
            e.getBoundingClientRect().right <= innerWidth + 1""")

    opener.click()
    expect(rows).to_have_count(3)
    check_layout()
    page.wait_for_function('''() => {
        const images = [...document.querySelectorAll("[data-workspace-item] img")];
        return images.length === 3 && images.every(image => image.naturalWidth > 0);
    }''')
    toggle.first.focus()
    page.keyboard.press("Enter")
    expect(rows).to_have_count(2)
    dialog.locator("[data-workspace-tab=ready]").click()
    expect(rows).to_have_count(1)
    toggle.first.click()
    expect(dialog.locator("[data-workspace-tab=ready]")).to_contain_text("0")
    expect(rows).to_have_count(0)
    assert api("archive/workspace")["pending_count"] == 3
    dialog.locator("[data-workspace-tab=pending]").click()
    expect(rows).to_have_count(3)
    for n in (2, 1):
        toggle.first.click()
        expect(rows).to_have_count(n)
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(opener).to_be_focused()
    opener.click()
    dialog.locator("[data-workspace-tab=ready]").click()
    expect(rows).to_have_count(2)
    check_layout()
    preview.click()
    expect(confirm).to_be_disabled()
    check_layout()
    dialog.locator("[data-workspace-select]").first.check()
    page.keyboard.press("Escape")
    expect(preview).to_be_enabled()
    assert before == snapshot(roots)
    assert not any(path.endswith("/run/apply") for path, _ in writes)
    preview.click()
    expect(confirm).to_be_disabled()
    dialog.locator("[data-workspace-select]").first.check()
    confirm.click()
    expect(rows).to_have_count(1)
    state = api("archive/workspace")
    assert state["ready_count"] == state["pending_count"] == 1
    after = snapshot(roots)
    copy, = after.keys() - before.keys()
    assert roots[2] in copy.parents and after[copy] in before.values()
    assert before.items() <= after.items()
    assert [p["selected_indices"] for path, p in writes if path.endswith("/run/apply")] == [[0]]
    assert not errors, errors
    page.close()
    print("PASS reversible marks, Escape, focus and one confirmed archive", width, locale, theme)


if __name__ == "__main__":
    from playwright.sync_api import sync_playwright
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        with tempfile.TemporaryDirectory() as tmp:
            check_setup_and_restart(browser, Path(tmp).resolve())
        for args in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp).resolve()
                with isolated_core(root) as base:
                    exercise(browser, root, base, *args)
        browser.close()
