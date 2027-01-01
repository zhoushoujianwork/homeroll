"""Exercise the two approvals on synthetic data with a disposable Core."""
from functools import partial
import os
from pathlib import Path
import tempfile

from e2e_archive_destinations import checked_api, isolated_core
from e2e_functional import make_scene_png


def snapshot(roots):
    return {p: p.read_bytes() for root in roots for p in root.rglob("*") if p.is_file()}


def prepare(tmp, base, *, save=False, other=None):
    api = partial(checked_api, base)
    camera, work, archive = tmp / "相机", tmp / "SSD", tmp / "Archive"
    archive.mkdir()
    roots = [camera, work, archive]
    make_scene_png(camera / "海边.png", 128)
    make_scene_png(camera / "日落.png", 144, tint=2)
    make_scene_png(work / "山谷.png", 160, tint=4)

    def scan(folder):
        return api("scan/local", dict(path=str(folder), source_name=folder.name, kind="local"))["source_id"]

    origin, workspace = scan(camera), scan(work)
    if other:
        peer = other / "Peer"
        peer.mkdir()
        assert peer.stat().st_dev != archive.stat().st_dev
        roots.append(peer)
        peer_id = scan(peer)
    api("archive/config", dict(target_kind="local", target_location=str(archive),
                               screenshot_mode="original", burst_mode="all"))
    state = api("archive/tiers")
    layout = state["layout"]
    # The synthetic peer may itself live on an automatically selected SSD.
    # Return it to the input row before explicitly assigning it to the bottom.
    if state.get("workspace_auto"):
        layout["levels"][0].extend(layout["levels"].pop(1))
        layout.pop("workspace")
    if other:
        layout["levels"][0].remove(peer_id)
        layout["levels"][-1].append(peer_id)
        layout["release"][origin] = "after"
    if save:
        layout["levels"][0].remove(workspace)
        layout["levels"].insert(1, [workspace])
        layout["workspace"] = workspace
        layout["release"][workspace] = "keep"
    if save or other:
        preview = api("archive/tiers/preview", dict(revision=state["revision"], layout=layout))
        api("archive/tiers/apply", dict(preview_id=preview["preview_id"], confirm=True))
    return roots, workspace


def exercise(browser, tmp, other, base, width, height, locale, theme):
    from e2e_coverage_ui import open_fixture
    from playwright.sync_api import expect
    roots, workspace = prepare(tmp, base, other=other)
    api = partial(checked_api, base)
    before = snapshot(roots)
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme, [
        "/api/archive/" + suffix for suffix in ("tiers/preview", "tiers/apply", "tiers/run/preview",
                                                "tiers/run/apply", "advice")])
    page.locator(".nav-item").filter(has_text="归档同步" if locale == "zh-CN" else "Archive").first.click()
    page.locator('[data-archive-pane="tiers"]').click()
    tiers = page.locator(".archive-tiers[data-ready=true]")
    confirm = tiers.locator("[data-tier-confirm]")
    select = tiers.locator("[data-tier-select]")

    def preview(action):
        tiers.locator(f"[data-tier-preview={action}]").click()

    def finish():
        expect(confirm).to_be_enabled()
        confirm.click()
        expect(tiers.locator("[data-tier-preview=stage]")).to_be_enabled()

    tiers.locator("[data-tier-workspace]").select_option(workspace)
    preview("save")
    finish()
    assert api("archive/tiers")["layout"]["workspace"] == workspace
    preview("stage")
    expect(select).to_have_count(2)
    expect(confirm).to_be_disabled()
    select.first.check()
    tiers.locator("[data-tier-back]").click()
    assert snapshot(roots) == before
    preview("stage")
    expect(confirm).to_be_disabled()
    select.first.check()
    finish()
    staged = snapshot(roots)
    extra, = staged.keys() - before.keys()
    assert roots[1] in extra.parents and "RollMori-Transit" in extra.parts
    assert staged[extra] in snapshot(roots[:1]).values() and before.items() <= staged.items()
    preview("stage")
    expect(select).to_have_count(1)
    tiers.locator("[data-tier-back]").click()
    preview("finish")
    expect(select).to_have_count(2)
    expect(confirm).to_be_disabled()
    assert snapshot(roots) == staged
    expect(tiers).to_contain_text(next(p.name for p in before if before[p] == staged[extra]))
    select.first.check()
    assert tiers.evaluate("e => e.scrollWidth <= e.clientWidth + 1")
    finish()
    copied = snapshot(roots)
    assert staged.items() <= copied.items()
    copies = copied.keys() - staged.keys()
    assert len(copies) == len(roots[2:]) and len({copied[p] for p in copies}) == 1
    assert all(any(root in p.parents for p in copies) for root in roots[2:])
    preview("finish")
    expect(select).to_have_count(1)
    if other:
        release = api("archive/tiers/run/preview", dict(revision=api("archive/tiers")["revision"], action="release"))
        assert all(roots[0] in Path(item["source"]).parents for item in release["items"])
    assert [p["selected_indices"] for path, p in writes if path.endswith("/run/apply")] == [[0], [0]]
    assert not errors, errors
    page.close()
    print("PASS workspace", width, locale, theme, len(copies), "destinations")


if __name__ == "__main__":
    from playwright.sync_api import sync_playwright
    parent = os.environ.get("HOMEROLL_TEST_SECOND_VOLUME")
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        for args in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with tempfile.TemporaryDirectory() as tmp, tempfile.TemporaryDirectory(dir=parent) as other:
                root = Path(tmp).resolve()
                with isolated_core(root) as base:
                    exercise(browser, root, Path(other).resolve() if parent else None, base, *args)
        browser.close()
