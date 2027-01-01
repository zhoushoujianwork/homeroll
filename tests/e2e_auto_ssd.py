"""Use a real external SSD with temporary generated files and a private Core."""
from functools import partial
import os
from pathlib import Path
import tempfile

from e2e_archive_destinations import checked_api, isolated_core
from e2e_functional import make_scene_png
from e2e_workspace import snapshot


def scan(api, folder):
    return api("scan/local", dict(kind="local", path=str(folder), source_name=folder.name))["source_id"]


def seed(root, external, base):
    api = partial(checked_api, base)
    camera, work, archive = root / "相机", external / "媒体库", root / "Archive"
    archive.mkdir()
    make_scene_png(camera / "日落.png", 126)
    make_scene_png(work / "湖畔.png", 130, tint=10)
    roots = [camera, work, archive]
    before = snapshot(roots)
    origin = scan(api, camera)
    assert not api("archive/tiers")["layout"].get("workspace")
    chosen = scan(api, work)
    state = api("archive/tiers")
    assert state.get("workspace_auto") and state["layout"]["workspace"] == chosen, state
    assert api("archive/workspace")["pending_count"] == 1
    api("archive/config", dict(target_kind="local", target_location=str(archive),
                               screenshot_mode="original", burst_mode="all"))
    state = api("archive/tiers")
    assert state["workspace_auto"] and state["layout"]["levels"][:2] == [[origin], [chosen]]
    assert state["layout"]["release"][chosen] == "keep"
    assert snapshot(roots) == before
    return api, roots, chosen


def exercise(browser, root, external, width, height, locale, theme):
    from e2e_coverage_ui import open_fixture
    from playwright.sync_api import expect

    with isolated_core(root) as base:
        api, roots, chosen = seed(root, external, base)
        other = external / "新接入"
        for i in range(2):
            make_scene_png(other / f"scene{i}.png", 128 + i)
        replacement = scan(api, other)
        roots.append(other)
        before = snapshot(roots)
        state = api("archive/tiers")
        assert state["layout"]["workspace"] == chosen
        plan = api("archive/tiers/run/preview", dict(action="stage", revision=state["revision"]))
        assert len(plan["items"]) == 3
        assert all(roots[1] in Path(item["targets"][0]).parents for item in plan["items"])
        detached = external / "disconnected"
        roots[1].rename(detached)
        try:
            offline = api("archive/tiers")
            assert offline["layout"].get("workspace") != replacement
            api("archive/tiers/run/preview", dict(action="stage", revision=offline["revision"]), 409)
        finally:
            detached.rename(roots[1])
        assert snapshot(roots) == before

    with isolated_core(root) as base:
        api = partial(checked_api, base)
        state = api("archive/tiers")
        assert state["workspace_auto"] and state["layout"]["workspace"] == chosen
        page, writes, errors = open_fixture(browser, base, width, height, locale, theme, [
            "/api/archive/tiers/preview", "/api/archive/tiers/apply", "/api/archive/advice"])
        page.locator(".nav-item").filter(has_text="归档同步" if locale == "zh-CN" else "Archive").first.click()
        page.locator('[data-archive-pane="tiers"]').click()
        picker = page.locator("[data-tier-workspace]")
        badge = page.locator("[data-workspace-auto]")
        expect(badge).to_be_visible()
        expect(picker).to_have_value(chosen)
        assert not any(path.startswith("/api/archive/tiers/") for path, _ in writes)
        assert page.locator(".archive-tiers").evaluate("e => e.scrollWidth <= e.clientWidth + 1")
        for value in (replacement, ""):
            picker.select_option(value)
            expect(badge).not_to_be_visible()
            page.locator("[data-tier-preview=save]").click()
            page.locator("[data-tier-confirm]").click()
            expect(picker).to_have_value(value)
            state = api("archive/tiers")
            assert not state.get("workspace_auto") and state["layout"].get("workspace", "") == value
        assert not errors and snapshot(roots) == before
        page.close()
    with isolated_core(root) as base:
        api = partial(checked_api, base)
        state = api("archive/tiers")
        assert state["workspace_disabled"] and not state["layout"].get("workspace")
        assert snapshot(roots) == before
    print("PASS automatic SSD, reconnect, persisted override and disable", width, locale)


if __name__ == "__main__":
    from playwright.sync_api import sync_playwright
    parent = os.environ["HOMEROLL_TEST_SECOND_VOLUME"]
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        for args in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with tempfile.TemporaryDirectory() as tmp, tempfile.TemporaryDirectory(dir=parent) as other:
                exercise(browser, Path(tmp).resolve(), Path(other).resolve(), *args)
        browser.close()
