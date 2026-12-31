"""Exercise the built Sources workspace with synthetic Core responses only.

Run after make test-desktop with Python Playwright and Chromium installed.
Use --screenshots /tmp/sources-preview to retain the browser captures.
"""

import argparse
import json
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright

from e2e_similar_review import DIST, ORIGIN, mock_api


def source(key, name, kind, location, count, size):
    return dict(id=key, name=name, kind=kind, location=location, read_only=True,
                last_scan_at="2026-12-30T08:32:00Z",
                stats=dict(total_items=count, unique_assets=count, contributed_assets=count,
                           exclusive_assets=count, duplicate_items=0, total_bytes=size << 20))


def exercise(browser, dist, screenshots, width, height, locale, theme, zoom):
    page = browser.new_page(locale=locale, viewport=dict(width=width, height=height),
                            color_scheme=theme, service_workers="block")
    page.set_default_timeout(5000)
    version = json.loads((Path(__file__).resolve().parents[1] / "version.json").read_text())
    en = locale == "en-US"
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    page.add_init_script("""
        localStorage.setItem("homeroll_appearance_v1", JSON.stringify({language: "system"}));
        localStorage.setItem("homeroll_font_percent_v1", "%d");
        window.EventSource = class extends EventTarget {
            constructor() { super(); window.fixtureStream = this; }
            close() { if (window.fixtureStream === this) window.fixtureStream = null; }
        };
    """ % zoom)
    sources = [
        source("ssd", "Travel SSD", "local", "/Volumes/Travel SSD/DCIM", 1280, 4064),
        source("mac", "Family Photos – 2024, 2025, 2026 (originals)", "local", "/fixture/" + "long-path-" * 22, 620, 2321),
        source("phone", "手机直传 · iPhone", "local", "/fixture/Phone", 320, 768),
        source("cloud", "Family OSS", "s3-oss", "s3://photos", 580, 1024),
    ]
    sources[1]["stats"].update(contributed_assets=606, exclusive_assets=606, duplicate_items=14)
    states = dict(ssd="online", mac="online", phone="online", cloud="managed")
    writes, jobs = [], []
    unavailable = False

    def intercept(route):
        req = route.request
        url = urlsplit(req.url)
        if url.hostname == "review.test":
            file = (dist / (url.path.lstrip("/") or "index.html")).resolve()
            if dist in file.parents and file.is_file():
                return route.fulfill(path=str(file))
            return route.abort()
        data = mock_api(url.path)
        status = 200
        if req.method not in ("GET", "OPTIONS") and url.path not in ("/api/ui/state", "/api/updater/config"):
            writes.append((req.method, url.path, req.post_data_json))
        if url.path in ("/api/updater/config", "/api/updater/state"):
            data = dict(phase="idle", channel="dev", auto_check=False, auto_download=False,
                        installed_version=version["version"], installed_build=version["build"])
        elif url.path == "/api/summary":
            data.update(sources=sources, sources_count=len(sources), replicas_count=2800,
                        library=dict(path="/fixture/Originals", source_id="library", photos=354, videos=12,
                                     bytes=2080 << 20, total_bytes=512 << 30, available_bytes=180 << 30),
                        assets_count=2786, reclaimable_bytes=42 << 20, duplicate_groups=14,
                        dedupe_breakdown=dict(total_multi_assets=14, reclaimable_copies=14,
                                              reclaimable_groups=14, reclaimable_bytes=42 << 20, categories=[]))
        elif url.path == "/api/archive/config":
            data = dict(configured=True, target_kind="local", target_location="/fixture/archive",
                        volume_name="Archive", volume_online=True, screenshot_mode="original",
                        burst_mode="all", keep_one_source=True)
        elif url.path == "/api/sources/health":
            if unavailable:
                status = 503
            data = dict(sources=[dict(source_id=key, state=value,
                                      archived_bytes=640 << 20 if key == "ssd" else 0,
                                      archived_assets=200 if key == "ssd" else 0)
                                 for key, value in states.items()])
        elif url.path == "/api/jobs":
            data = dict(jobs=jobs)
        elif url.path == "/api/jobs/rescan" and req.method == "POST":
            stamp = f"2026-12-31T12:0{len(jobs)}:00Z"
            data = dict(id=f"scan-{len(jobs)}", kind="rescan", location="ssd",
                        source_name="Travel SSD", started_at=stamp, updated_at=stamp,
                        status="running", media_indexed=0, scanned_files=0, bytes_hashed=0,
                        new_assets=0, duplicate_hits=0, skipped_unchanged=0)
            jobs.insert(0, data)
            status = 202
        return route.fulfill(status=status, json=data, headers={
            "Access-Control-Allow-Origin": ORIGIN, "Access-Control-Allow-Headers": "*",
            "Access-Control-Allow-Methods": "GET, POST, OPTIONS",
        })

    def event(status):
        job = jobs[0]
        job.update(status=status, updated_at=job["started_at"].replace(":00Z", ":01Z"),
                   media_indexed=48, scanned_files=50, skipped_unchanged=32,
                   error=("Drive unavailable" if en else "磁盘连接中断") if status == "failed" else "")
        page.evaluate("""job => window.fixtureStream.dispatchEvent(
            new MessageEvent(job.status === "running" ? "job_progress" : "job_completed",
                             {data: JSON.stringify({payload: {job}})}))""", job)

    page.route("**/*", intercept)
    page.goto(ORIGIN, wait_until="domcontentloaded")
    page.locator('.nav-item[title*="⌘3"]').click()
    board = page.locator(".src-workspace[data-health-ready=true]")
    expect(board).to_be_visible()
    expect(page.locator("html")).to_have_attribute("data-theme", theme)
    assert page.evaluate("parseFloat(document.documentElement.style.fontSize)") == 16 * zoom / 100
    disk = board.locator('[data-source-id="ssd"]')
    rescan = disk.locator('[data-source-action="rescan"]')
    refresh = board.locator('[data-source-action="refresh"]')
    check = disk.locator('[data-source-action="check"]')
    one_scan = ("POST", "/api/jobs/rescan", {"source_id": "ssd"})

    def inspect(state):
        expect(disk.locator(f'[data-source-state="{state}"]')).to_be_visible()
        overflow = board.evaluate("""root => [document.documentElement, root,
            ...root.querySelectorAll('[data-source-id], [data-source-action]')]
            .filter(el => el.clientWidth && (el.scrollWidth > el.clientWidth + 1 ||
                el.getBoundingClientRect().right > innerWidth + 1 || el.getBoundingClientRect().left < -1))
            .map(el => [el.className, el.clientWidth, el.scrollWidth])""")
        assert not overflow, (state, width, locale, overflow)
        if screenshots and state in ("online", "offline", "failed"):
            page.screenshot(path=str(screenshots / f"{width}-{locale}-{state}.png"), animations="disabled")

    inspect("online")
    expect(disk.locator('[data-source-state]')).to_have_text("Online" if en else "在线")
    expect(board.locator('[data-source-id="phone"] [data-source-state]')).to_have_text(
        "Inbox available" if en else "暂存区可用")
    expect(board.locator('[data-source-id="phone"] [data-source-action="mobile"]')).to_be_visible()
    expect(board.locator('[data-source-id="cloud"] [data-source-state="managed"]')).to_be_visible()
    expect(disk).to_contain_text("671.09 MB")
    expect(board.locator(".src-overview-line")).to_contain_text("44.04 MB")
    expect(board.locator('[data-source-id="cloud"] [data-source-action="rescan"]')).to_have_count(0)
    expect(rescan).to_be_enabled()
    expect(disk).to_be_in_viewport()
    states["ssd"] = "offline"
    refresh.click()
    inspect("offline")
    expect(check).to_be_enabled()
    expect(rescan).to_have_count(0)
    details = disk.locator(".src-details > summary")
    details.focus()
    page.keyboard.press("Enter")
    expect(disk.locator(".src-details-body")).to_contain_text("Reconnect" if en else "重新连接")
    page.keyboard.press("Space")
    expect(disk.locator(".src-details-body")).not_to_be_visible()
    states["ssd"] = "denied"
    check.focus()
    page.keyboard.press("Enter")
    inspect("denied")
    states["ssd"] = "online"
    refresh.click()
    expect(disk.locator('[data-source-state="online"]')).to_be_visible()
    unavailable = True
    refresh.click()
    expect(page.locator(".src-health-error")).to_be_visible()
    unavailable = False
    page.locator('[data-source-action="refresh"]').click()
    expect(disk.locator('[data-source-state="online"]')).to_be_visible()
    assert not writes, writes
    rescan.click()
    inspect("running")
    assert writes == [one_scan], writes
    event("running")
    expect(board.locator(".group-section").first).to_contain_text("48")
    event("failed")
    inspect("failed")
    expect(rescan).to_be_enabled()
    expect(rescan).to_have_text("Retry" if en else "重试")
    rescan.focus()
    page.keyboard.press("Shift+Tab")
    expect(rescan).not_to_be_focused()
    page.keyboard.press("Tab")
    expect(rescan).to_be_focused()
    page.keyboard.press("Enter")
    inspect("running")
    event("completed")
    expect(disk.locator('[data-source-state="online"]')).to_be_visible()
    mac = board.locator('[data-source-id="mac"]')
    mac.locator(".src-details > summary").click()
    path = mac.locator(".src-full-path")
    expect(path).to_have_text(sources[1]["location"])
    assert path.evaluate("e => e.scrollWidth <= e.clientWidth + 1")
    tabs = page.locator(".src-mode-segmented [role=tab]")
    tabs.first.focus()
    page.keyboard.press("Shift+ArrowRight")
    expect(tabs.first).to_have_attribute("aria-selected", "true")
    for key, tab in [("ArrowRight", tabs.last), ("ArrowLeft", tabs.first)]:
        page.keyboard.press(key)
        expect(tab).to_be_focused()
        expect(tab).to_have_attribute("aria-selected", "true")
    tabs.last.click()
    setup = page.locator(".src-workspace")
    expect(setup.locator(".src-config-card")).to_have_count(5)
    phone = setup.locator('[data-source-action="mobile"]')
    expect(phone).to_be_enabled()
    assert setup.evaluate("e => e.scrollWidth <= e.clientWidth + 1")
    if screenshots:
        toast = page.locator(".apple-toast")
        if toast.is_visible():
            toast.click()
        page.screenshot(path=str(screenshots / f"{width}-{locale}-setup.png"), animations="disabled")
    phone.click()
    expect(page.locator(".nav-item[aria-current=page] .nav-pill")).to_be_visible()
    assert writes == [one_scan, one_scan], writes
    assert not errors, errors
    page.close()
    print(f"PASS {width}x{height} {locale} {theme} {zoom}%: reconnect, scoped retry, keyboard and bounds")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dist", type=Path, default=DIST)
    parser.add_argument("--screenshots", type=Path)
    args = parser.parse_args()
    if not (args.dist / "index.html").is_file():
        parser.error("Build the desktop frontend first (make test-desktop)")
    if args.screenshots:
        args.screenshots.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        try:
            for size in [(880, 620), (1040, 680)]:
                for appearance in [("zh-CN", "light", 100), ("en-US", "dark", 120)]:
                    exercise(browser, args.dist.resolve(), args.screenshots, *size, *appearance)
        finally:
            browser.close()
