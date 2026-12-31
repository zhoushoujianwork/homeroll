"""Verify pointer dragging and confirmed tier changes against a synthetic inventory."""
from urllib.parse import parse_qs, urlsplit
from playwright.sync_api import expect, sync_playwright
from e2e_similar_review import DIST, ORIGIN, mock_api


def check_segments(results, active):
    for name in ("recent", "gallery", "disks", "history"):
        expect(results.locator(f"button[data-results-{name}]")).to_have_attribute(
            "aria-pressed", "true" if name == active else "false")


def check_preview(page, results, copies):
    gallery = results.locator(".results-gallery")
    photos = gallery.locator("button")
    expect(photos).to_have_count(24)
    columns = photos.evaluate_all("""buttons =>
        buttons.filter(b => b.offsetTop === buttons[0].offsetTop).length""")
    assert 1 < columns < 24
    gallery.locator("button").first.focus()
    page.keyboard.press("Shift+Tab")
    assert not gallery.evaluate("grid => grid.contains(document.activeElement)")
    page.keyboard.press("Tab")
    expect(photos.first).to_be_focused()
    photos.first.click()
    expect(results.locator(".results-detail")).to_contain_text(copies[0]["path"])
    for key, index in [("ArrowRight", 1), ("ArrowDown", columns + 1),
                       ("ArrowUp", 1), ("ArrowLeft", 0)]:
        page.keyboard.press(key)
        expect(photos.nth(index)).to_be_focused()
        expect(results.locator(".results-detail")).to_contain_text(copies[index]["path"])
        assert photos.evaluate_all("buttons => buttons.filter(b => b.tabIndex === 0).length") == 1

    dialog = page.locator("dialog.archive-quicklook[open]")

    def current(index):
        expect(dialog).to_be_visible()
        expect(dialog).to_contain_text(copies[index]["name"])
        expect(dialog).to_contain_text(copies[index]["path"])

    def restored(index):
        expect(dialog).to_have_count(0)
        expect(photos.nth(index)).to_be_focused()
        expect(results.locator(".results-detail")).to_contain_text(copies[index]["path"])

    page.keyboard.press("Space")
    current(0)
    assert dialog.evaluate("""d => d.matches(':modal') && d.contains(document.activeElement)
        && d.scrollWidth <= d.clientWidth + 1 && d.getBoundingClientRect().height <= innerHeight""")
    expect(dialog.locator("[data-quick-prev]")).to_be_disabled()
    page.keyboard.press("Control+Shift+p")
    expect(dialog).to_be_visible()
    assert dialog.evaluate("d => d.contains(document.activeElement)")
    page.keyboard.press("ArrowRight")
    current(1)
    page.keyboard.press("ArrowLeft")
    current(0)
    dialog.locator("[data-quick-next]").click()
    current(1)
    page.keyboard.press("Escape")
    restored(1)
    page.keyboard.press("Enter")
    current(1)
    page.keyboard.press("Space")
    restored(1)
    photos.last.dblclick()
    current(23)
    expect(dialog.locator("[data-quick-next]")).to_be_disabled()
    dialog.locator("[data-quick-prev]").click()
    current(22)
    dialog.locator("[data-quick-close]").click()
    restored(22)
    results.locator("[data-results-preview]").click()
    current(22)
    page.keyboard.press("Escape")
    restored(22)
    page.keyboard.press("Space")
    current(22)
    page.keyboard.press("Meta+w")
    restored(22)


def check(browser, width, height):
    page = browser.new_page(locale="zh-CN", viewport={"width": width, "height": height}, service_workers="block")
    page.set_default_timeout(4000)
    state = {"revision": "one", "warnings": [],
             "layout": {"levels": [["a", "b"], ["c"]], "release": {"a": "keep", "b": "keep", "c": "keep"}},
             "nodes": [dict(id=i, kind="local", name=name, location="/fixture/"+i, count=3,
                            bytes=4444, can_target=True, can_release=True, online=True)
                       for i, name in zip("abc", ["Mac", "SSD", "NAS"])]}
    pending = None
    calls = []
    offsets = []
    requests = []
    copies = [dict(asset_id=f"a{i}", record_id=f"r{i}", name=f"IMG_{i}.jpg",
                   path=f"/fixture/c/HomeRoll-Originals/00/{i:064x}.jpg", bytes=1024,
                   archived_at="2026-12-15T02:00:00Z", media_type="photo") for i in range(25)]

    copies[24]["name"] = "旅行" * 36 + ".mov"
    copies[24]["media_type"] = "video"

    def intercept(route):
        nonlocal pending
        req = route.request
        url = urlsplit(req.url)
        if url.hostname == "review.test":
            file = (DIST / (url.path.lstrip("/") or "index.html")).resolve()
            if DIST in file.parents and file.is_file():
                return route.fulfill(path=str(file))
            return route.abort()
        requests.append((url.hostname, req.method, url.path))
        if url.path == "/api/archive/results/thumb":
            assert req.method == "GET"
            assert parse_qs(url.query)["record_id"][0] in {c["record_id"] for c in copies}
            if parse_qs(url.query)["record_id"] == ["r24"]:
                return route.fulfill(status=404)
            return route.fulfill(content_type="image/svg+xml", body=(
                '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 80">'
                '<rect width="100" height="80" fill="#245075"/></svg>'))
        data = mock_api(url.path)
        if url.path == "/api/archive/results" and req.method != "OPTIONS":
            query = parse_qs(url.query)
            assert req.method == "GET" and query["limit"] == ["24"]
            offset = int(query["offset"][0])
            offsets.append(offset)
            data = dict(total=25, bytes=25600, covered=25, eligible=30,
                        items=copies[offset:offset + 24], has_more=offset + 24 < len(copies),
                        disks=[dict(name="NAS", path="/fixture/c", online=True, free_bytes=250000,
                                    total_bytes=1000000, count=25, bytes=25600)],
                        history=[dict(day="2026-12-15", count=25, bytes=25600)])
        if url.path == "/api/archive/config":
            data = dict(configured=True, target_kind="local", target_location="/fixture/c", volume_name="NAS",
                        volume_online=True, screenshot_mode="original", burst_mode="all", keep_one_source=True)
        if url.path == "/api/archive/tiers":
            data = state
        if req.method == "POST" and url.path.startswith("/api/archive/tiers/"):
            body = req.post_data_json
            action = url.path.removeprefix("/api/archive/tiers/")
            calls.append(action)
            if action == "preview":
                pending = body["layout"]
                data = dict(state, layout=pending, preview_id="layout")
            elif action == "apply":
                assert body == {"preview_id": "layout", "confirm": True}
                state.update(layout=pending, revision="two")
                data = state
            elif action == "run/preview" and body["action"] == "release":
                page_two = body.get("offset") == 20
                data = dict(preview_id="paid" if page_two else "", next_offset=0 if page_two else 20,
                            items=[dict(source="/fixture/photo.jpg", targets=["/b/photo.jpg"], bytes=234,
                                        cloud_uri="s3://fixture/photo.jpg", storage_class="DeepColdArchive",
                                        restore_expires_at="2030-01-01T12:00:00Z")] if page_two else [],
                            warnings=[], cloud=dict(local_missing=0, unmapped=0, checked=1 if page_two else 20,
                                                    blocked=0 if page_two else 20, ready=int(page_two),
                                                    download_bytes=234 if page_two else 0))
                if calls.count("run/preview") <= 3:
                    data["safety"] = {
                        "verified": dict(count=0, bytes=0),
                        "missing": dict(count=0, bytes=0),
                        "unverified": dict(count=0 if page_two else 20, bytes=0 if page_two else 4680),
                        "pending_cloud": dict(count=int(page_two), bytes=234 if page_two else 0),
                        "examples": [] if page_two else [dict(source="/fixture/" + "相册" * 36 + ".jpg",
                                                               reason="unverified")],
                    }
            elif action == "run/apply":
                assert body == dict(preview_id="paid", confirm=True, confirm_downloads=True)
                data = dict(completed=1, warnings=[])
            elif action == "run/preview":
                assert body == {"action": "copy", "revision": "two"}
                data = {"preview_id": "run", "warnings": [], "items": [
                    {"source": "/fixture/photo.jpg", "targets": ["/b/photo.jpg", "/c/photo.jpg"], "bytes": 234}]}
        return route.fulfill(json=data, headers={"Access-Control-Allow-Origin": ORIGIN,
                            "Access-Control-Allow-Headers": "*", "Access-Control-Allow-Methods": "GET, POST, OPTIONS"})

    page.route("**/*", intercept)
    page.goto(ORIGIN, wait_until="domcontentloaded")
    page.locator(".nav-item").filter(has_text="归档同步").first.click()
    panel = page.locator(".archive-tiers[data-ready=true]")
    results = page.locator(".archive-results[data-ready=true]")
    expect(results).to_be_visible()
    assert offsets and not any(offsets)
    page.locator('[data-archive-pane="tiers"]').click()
    card = panel.locator(".tier-card").filter(has_text="SSD")
    bottom = panel.locator('[data-bottom="true"]')
    expect(panel.locator(".tier-retain").first).to_be_enabled()
    bottom.scroll_into_view_if_needed()
    card.locator("strong").drag_to(bottom.locator("b").first)
    expect(bottom.locator(".tier-card")).to_have_count(2)
    panel.locator(".tier-retain").first.select_option("90")
    assert not calls
    panel.get_by_text("预览分层设置", exact=True).click()
    panel.get_by_text("确认保存布局", exact=True).click()
    panel.get_by_text("预览分层归档", exact=True).click()
    expect(panel.locator(".tier-paths")).to_contain_text("/b/photo.jpg")
    expect(panel.locator(".tier-paths")).to_contain_text("/c/photo.jpg")
    panel.get_by_text("返回", exact=True).click()
    assert calls == ["preview", "apply", "run/preview"]
    assert state["layout"]["release"]["a"] == "90"
    assert state["layout"]["levels"] == [["a"], ["c", "b"]]
    assert panel.evaluate("e=>e.scrollWidth<=e.clientWidth+1")
    for attempt in range(2):
        if attempt == 0:
            page.locator('[data-archive-pane="overview"]').click()
            results.locator("[data-results-release]").click()
        else:
            panel.get_by_text("预览释放", exact=True).click()
        expect(panel.locator(".tier-cloud-counts")).to_contain_text("20")
        safety = panel.locator("[data-tier-safety]")
        if attempt == 0:
            expect(safety.locator('[data-safety-kind="unverified"]')).to_contain_text("20")
            expect(safety.locator('[data-safety-kind="verified"]')).to_contain_text("0 项")
            expect(panel.get_by_text("确认移入废纸篓", exact=True)).to_have_count(0)
            summary = safety.locator("details > summary")
            summary.focus()
            page.keyboard.press("Enter")
            expect(safety.locator("details li")).to_contain_text(".jpg")
            assert panel.evaluate("e=>e.scrollWidth<=e.clientWidth+1")
            assert "run/apply" not in calls
        else:
            expect(safety).to_have_count(0)  # Older Core without the optional breakdown.
        panel.get_by_text("查看下一批", exact=True).click()
        if attempt == 0:
            expect(safety.locator('[data-safety-kind="pending_cloud"]')).to_contain_text("1 项")
            expect(safety.locator("details")).to_have_count(0)
        consent = panel.locator(".tier-download input")
        confirm = panel.get_by_text("确认移入废纸篓", exact=True)
        expect(confirm).to_be_disabled()
        expect(consent).not_to_be_checked()
        expect(panel.locator(".tier-paths")).to_contain_text("s3://fixture/photo.jpg")
        consent.check()
        expect(confirm).to_be_enabled()
        assert "run/apply" not in calls
        if attempt == 0:
            panel.get_by_text("返回", exact=True).click()
        else:
            confirm.click()
            expect(panel.locator('[role="status"]')).to_contain_text("1")
    assert calls.count("run/apply") == 1
    page.locator('[data-archive-pane="overview"]').click()
    tier_calls = calls.copy()
    requests.clear()
    check_segments(results, "recent")
    results.locator("[data-results-gallery]").click()
    gallery = results.locator(".results-gallery")
    expect(gallery).to_be_visible()
    check_segments(results, "gallery")
    check_preview(page, results, copies)
    results.locator("[data-results-next]").click()
    expect(gallery.locator("button")).to_have_count(1)
    assert offsets[-1] == 24
    expect(results.locator(".results-detail")).to_have_count(0)
    gallery.locator("button").first.click()
    expect(results.locator(".results-detail")).to_contain_text(copies[-1]["path"])
    page.keyboard.press("Space")
    offline = page.locator(".archive-quicklook[open]")
    expect(offline).to_contain_text("本地预览不可用")
    expect(offline).to_contain_text("视频封面预览")
    assert offline.evaluate("d => d.scrollWidth <= d.clientWidth + 1")
    page.keyboard.press("Escape")
    expect(gallery.locator("button").first).to_be_focused()
    results.locator("[data-results-prev]").click()
    expect(gallery.locator("button")).to_have_count(24)
    assert offsets[-1] == 0
    assert results.evaluate("e=>e.scrollWidth<=e.clientWidth+1")
    expect(results.locator(".results-detail")).to_have_count(0)
    results.locator("[data-results-disks]").click()
    check_segments(results, "disks")
    expect(results.locator(".results-disks")).to_contain_text("/fixture/c")
    expect(results.locator(".results-disks progress")).to_have_attribute("value", "750000")
    results.locator("[data-results-history]").click()
    check_segments(results, "history")
    expect(results.locator(".results-history")).to_contain_text("2026-12-15")
    results.locator("[data-results-recent]").click()
    check_segments(results, "recent")
    expect(gallery).to_have_count(0)
    page.emulate_media(color_scheme="dark", reduced_motion="reduce")
    expect(page.locator("html")).to_have_attribute("data-theme", "dark")
    for _ in range(4):
        page.keyboard.press("Control+=")
    expect(page.locator("html")).to_have_css("font-size", "22.4px")
    results.locator("[data-results-gallery]").click()
    results.locator("[data-results-gallery]").click()
    check_segments(results, "gallery")
    assert results.evaluate("e=>e.scrollWidth<=e.clientWidth+1")
    gallery.locator("button").first.dblclick()
    large = page.locator("dialog.archive-quicklook[open]")
    expect(large).to_be_visible()
    assert large.evaluate("d => d.scrollWidth <= d.clientWidth + 1 && d.getBoundingClientRect().height <= innerHeight")
    page.keyboard.press("Escape")
    expect(gallery.locator("button").first).to_be_focused()
    assert calls == tier_calls
    # Background UI state heartbeats are expected. Gallery browsing remains read-only.
    assert any(path == "/api/archive/results/thumb" for _, _, path in requests)
    for host, method, path in requests:
        assert host in ("127.0.0.1", "localhost"), host
        assert method in ("GET", "OPTIONS") or (method == "POST" and path == "/api/ui/state"), path
        if method == "GET" and path in ("/api/cleanup/logs", "/api/s3/credentials/status"):  # Background status reads.
            continue
        assert not path.startswith(("/api/media/", "/api/cloud/", "/api/s3/", "/api/cleanup/")), path
    page.close()


if __name__ == "__main__":
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        for size in [(880, 620), (1040, 680)]:
            check(browser, *size)
        browser.close()
