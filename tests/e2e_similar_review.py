"""Run after make test-desktop, with Python Playwright and Chromium or Chrome.

Only a built UI and synthetic photos are used. No request reaches a live Core.
"""

import argparse
from pathlib import Path
import re
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


DIST = Path(__file__).resolve().parents[1] / "desktop/dist"
ORIGIN = "http://review.test"


def member(i):
    return {
        "asset_id": f"a{i}", "relation": "visual" if i else "reference",
        "copy_count": 1, "archive_count": 0, "hamming_distance": i,
        "replica": {
            "id": f"r{i}", "asset_id": f"a{i}", "source_id": "disk",
            "original_name": f"sample-{i}.jpg", "uri": f"/fixture/sample-{i}.jpg",
            "width": 1000, "height": 750, "size_bytes": 250000,
        },
    }


def mock_api(path):
    if path == "/api/similar":
        return {"max_distance": 8, "clusters": [{
            "cluster_id": "sim_a0", "canonical_asset_id": "a0", "canonical_replica_id": "r0",
            "reclaimable_bytes": 0, "max_distance": 2, "members": [member(i) for i in range(3)],
        }]}
    if path == "/api/summary":
        return {
            "assets_count": 3, "replicas_count": 3, "duplicate_groups": 0,
            "sources_count": 1, "members_count": 0,
            "sources": [{"id": "disk", "name": "Disk", "kind": "local", "location": "/fixture"}],
        }
    if path == "/api/duplicates/overview":
        return {"source_id": "", "category": "", "limit": 80, "offset": 0,
                "breakdown": {"categories": []}, "insights": []}
    return {"status": "ok", "version": "0.10.0", "assets": [], "tags": [], "jobs": [],
            "providers": [], "clusters": [], "stacks": [], "candidates": [], "logs": []}


def check(browser, dist, width, height):
    page = browser.new_page(locale="zh-CN", viewport={"width": width, "height": height},
                            service_workers="block")
    forbidden = []
    preferences = []
    preferred_id = ""

    def intercept(route):
        nonlocal preferred_id
        req = route.request
        url = urlsplit(req.url)
        if url.hostname == "review.test":
            file = (dist / (url.path.lstrip("/") or "index.html")).resolve()
            if dist in file.parents and file.is_file():
                return route.fulfill(path=str(file))
            return route.abort()
        if url.path == "/api/media/file":
            return route.fulfill(content_type="image/svg+xml", body=(
                '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1000 750">'
                '<rect width="1000" height="750" fill="#245075"/>'
                '<circle cx="490" cy="370" r="100" fill="#f1b561"/></svg>'))
        data = mock_api(url.path)
        if req.method == "POST" and url.path == "/api/similar/preference":
            body = req.post_data_json
            preferences.append(body)
            if body["confirm"]:
                preferred_id = body["preferred_asset_id"]
            data = {"cluster_id": "sim_a0", "preferred_asset_id": body["preferred_asset_id"],
                    "applied": body["confirm"]}
        elif url.path == "/api/similar":
            data["clusters"][0]["preferred_asset_id"] = preferred_id
        elif req.method not in ("GET", "OPTIONS") and url.path.startswith(
                ("/api/cleanup/", "/api/jobs/cleanup", "/api/assets/", "/api/similar")):
            forbidden.append((req.method, url.path))
        return route.fulfill(json=data, headers={
            "Access-Control-Allow-Origin": ORIGIN, "Access-Control-Allow-Headers": "*",
            "Access-Control-Allow-Methods": "GET, POST, DELETE, PUT, PATCH, OPTIONS",
        })

    page.route("**/*", intercept)
    page.goto(ORIGIN, wait_until="domcontentloaded")
    page.locator(".nav-item").filter(has_text="去重清理").first.click()
    similar = page.get_by_role("tab", name=re.compile("画面相似"))
    similar.click()
    expect(page.get_by_text("sample-1.jpg", exact=True).first).to_be_visible()
    risky = page.get_by_role("button", name=re.compile("选其余|标为待清理|移入废纸篓|批量清理|预览清理本地"))

    def assert_safe():
        expect(similar).to_have_attribute("aria-selected", "true")
        expect(risky).to_have_count(0, timeout=500)
        expect(page.locator(".batch-bar, .dedupe-grid [data-select-id]")).to_have_count(0, timeout=500)
        if forbidden:
            raise AssertionError(f"Unexpected writes or cleanup requests: {forbidden}")

    assert_safe()
    for modifier in ("Control", "Meta"):
        page.keyboard.press(f"{modifier}+a")
        assert not page.evaluate("window.getSelection().toString()")
        assert_safe()
        for key in ("Delete", "Backspace", f"{modifier}+Backspace"):
            page.keyboard.press(key)
            assert_safe()
    assert not preferences, "Shortcut changed photo preferences"
    page.get_by_role("button", name="并排比较").click()
    compare = page.get_by_role("dialog")
    expect(compare).to_be_visible()
    left, right = compare.get_by_label("左侧照片"), compare.get_by_label("右侧照片")
    right.select_option("2")
    left.select_option("2")
    expect(left).to_have_value("2")
    expect(right).to_have_value("0")
    compare.get_by_role("button", name="2×").click()
    frames = compare.locator(".compare-frame")
    expect(frames.locator("> div").first).to_have_css("transform", "matrix(2, 0, 0, 2, 0, 0)")
    box = frames.first.bounding_box()
    page.mouse.move(box["x"] + 50, box["y"] + 50)
    page.mouse.down()
    page.mouse.move(box["x"] + 75, box["y"] + 60)
    page.mouse.up()
    transforms = frames.locator("> div").evaluate_all(
        "els => els.map(el => new DOMMatrix(getComputedStyle(el).transform).toString())")
    assert len(transforms) == 2 and transforms[0] == transforms[1]
    assert transforms[0] != "matrix(2, 0, 0, 2, 0, 0)"
    compare.locator("summary").first.click()
    expect(compare.get_by_text("/fixture/sample-2.jpg", exact=True)).to_be_visible()
    page.keyboard.press("Delete")
    assert_safe()
    page.keyboard.press("Escape")
    expect(compare).to_have_count(0)
    assert not preferences, "Comparison changed photo preferences"

    # Each action must preview before committing and then reflect the next GET.
    for index, choice, label in [(1, "a1", "优选"), (2, "a2", "改选"), (2, "", "取消优选")]:
        tile = page.locator(".dedupe-item").filter(has_text=f"sample-{index}.jpg")
        tile.get_by_role("button", name=label, exact=True).click()
        confirm = page.get_by_role("button", name="确认优选" if choice else "确认取消优选")
        expect(confirm).to_be_enabled()
        expected = {"cluster_id": "sim_a0", "member_ids": ["a0", "a1", "a2"],
                    "preferred_asset_id": choice, "max_distance": 8, "confirm": False}
        assert preferences == [expected], preferences
        confirm.click()
        expect(tile.get_by_role("button", name="取消优选" if choice else "优选",
                                exact=True)).to_be_enabled()
        assert preferences == [expected, {**expected, "confirm": True}], preferences
        preferences.clear()
        assert_safe()
    page.close()
    print(f"PASS {width}x{height}: no cleanup controls, batch selection or cleanup writes. Preference cycle verified.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dist", type=Path, default=DIST)
    parser.add_argument("--channel", help="e.g. chrome for locally installed Google Chrome")
    args = parser.parse_args()
    if not (args.dist / "index.html").is_file():
        parser.error("Build the desktop frontend first (make test-desktop)")
    with sync_playwright() as playwright:
        chromium = playwright.chromium.launch(channel=args.channel, headless=True)
        try:
            for viewport in [(880, 620), (1040, 680)]:
                check(chromium, args.dist.resolve(), *viewport)
        finally:
            chromium.close()
