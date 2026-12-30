"""Run after make build-core test-desktop. No live service or personal data."""
import os
import tempfile
from functools import partial
from pathlib import Path
from urllib.parse import urlsplit

from e2e_archive_destinations import checked_api, isolated_core, make_scene_png
from e2e_functional import http_json
from e2e_similar_review import DIST, mock_api
from playwright.sync_api import expect, sync_playwright


def open_fixture(browser, base, width, height, locale, theme, extra_routes=()):
    writes = []
    errors = []
    page = browser.new_page(locale=locale, viewport=dict(width=width, height=height),
                            color_scheme=theme, service_workers="block")
    page.on("pageerror", lambda e: errors.append(str(e)))
    page.set_default_timeout(6000)

    def route_request(route):
        req = route.request
        url = urlsplit(req.url)
        if req.url == base + "/api/events":
            return route.continue_()
        if url.netloc == urlsplit(base).netloc:
            path = (DIST / (url.path.lstrip("/") or "index.html")).resolve()
            if DIST in path.parents and path.is_file():
                return route.fulfill(path=str(path))
            return route.abort()
        status, data = 200, mock_api(url.path)
        if req.method == "POST" and url.path not in ("/api/ui/state", "/api/updater/config"):
            writes.append((url.path, req.post_data_json))
        if req.method != "OPTIONS" and url.path in {*extra_routes,
                "/api/archive/coverage", "/api/archive/config", "/api/archive/preview",
                "/api/jobs/archive", "/api/jobs", "/api/archive/tiers", "/api/archive/results"}:
            status, data = http_json(base, req.method, url.path + "?" + url.query,
                                     req.post_data_json if req.method == "POST" else None)
        return route.fulfill(status=status, json=data, headers={
            "Access-Control-Allow-Origin": base, "Access-Control-Allow-Headers": "*",
            "Access-Control-Allow-Methods": "GET, POST, OPTIONS"})

    page.add_init_script("""localStorage.setItem("homeroll_appearance_v1",JSON.stringify({language:"system"}))""")
    page.add_init_script("const stream = window.EventSource; window.EventSource = class extends stream {"
                         "constructor() {super('" + base + "/api/events');}}")
    page.route("**/*", route_request)
    page.goto(base, wait_until="domcontentloaded")
    return page, writes, errors


def exercise(browser, root, base, width, height, locale, theme):
    api = partial(checked_api, base)
    target = root / "Disk"
    target.mkdir()
    # Identical display names must remain distinguishable even when truncated.
    names = ["A1B2C3D4 · 手机直传 · iPhone", "1234ABCD · 手机直传 · iPhone"]
    for i, name in enumerate(("Camera", "Phone")):
        make_scene_png(root / name / "example.png", 42, tint=i)
        api("scan/local", dict(kind="local", path=str(root / name), source_name=names[i]))
    api("archive/config", dict(target_kind="local", target_location=str(target),
                               screenshot_mode="original", burst_mode="all"))
    sources = api("archive/coverage")["sources"]
    selected = next(s["source_id"] for s in sources if s["name"] == names[0])
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme)
    page.locator(".nav-item").filter(has_text="归档同步" if locale == "zh-CN" else "Archive").first.click()
    card = page.locator(".archive-coverage")
    picker = card.locator("select")
    picker.select_option(label=names[1])
    picker.select_option(label=names[0])
    expect(picker).to_have_value(selected)
    expect(picker).to_have_attribute("title", names[0])
    opener = card.locator("[data-repair-group=missing]")
    expect(opener).to_be_enabled()
    if locale == "en-US":
        page.evaluate("document.documentElement.style.fontSize='20px'")
    dialog = page.locator("dialog.archive-repair[open]")
    confirm = dialog.locator("button.primary")

    def inspect(element, key):
        element.scroll_into_view_if_needed()
        assert element.evaluate("e => e.scrollWidth <= e.clientWidth+1 && e.getBoundingClientRect().right <= innerWidth")
        if os.environ.get("COVERAGE_SCREENSHOTS"):
            page.screenshot(path=str(Path(os.environ["COVERAGE_SCREENSHOTS"]) / f"{key}-{width}.png"))

    inspect(card, "coverage")
    opener.click()
    expect(confirm).to_be_enabled()
    expect(dialog).to_contain_text(names[0])
    expect(dialog).not_to_contain_text(names[1])
    # No compression in this fixture. Finder, source coverage and write preview agree.
    size = (root / "Camera/example.png").stat().st_size
    assert 1000 <= size < 1000000
    displayed = f"{size / 1000:.2f} KB"
    expect(card.locator(".list-row").first).to_contain_text(displayed)
    expect(dialog).to_contain_text(displayed)
    inspect(dialog, "preview")
    page.keyboard.press("Escape")
    expect(dialog).to_have_count(0)
    expect(opener).to_be_focused()
    assert len(writes) == 1 and writes[0][0] == "/api/archive/preview", [w[0] for w in writes]
    assert writes[0][1]["repair_source_id"] == selected
    assert not list(target.rglob("*.png"))
    page.keyboard.press("Enter")
    expect(confirm).to_be_enabled()
    confirm.click()
    expect(dialog).to_have_count(0)
    expect(card.locator(".list-row")).to_have_count(4, timeout=15000)
    expect(opener).to_have_count(0, timeout=15000)
    assert [w[0] for w in writes] == ["/api/archive/preview"] * 2 + ["/api/jobs/archive"], writes
    assert writes[-1][1]["confirm"] is True
    assert not errors, errors
    assert [p.read_bytes() for p in target.rglob("*.png")] == [(root / "Camera/example.png").read_bytes()]
    page.close()


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with sync_playwright() as pw:
        for size in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            with tempfile.TemporaryDirectory(prefix="hr-ui-") as tmp, isolated_core(Path(tmp)) as base:
                browser = pw.chromium.launch(headless=True)
                exercise(browser, Path(tmp), base, *size)
                browser.close()
                print("PASS coverage, cancel, focus, scoped confirmation and refresh", size)
