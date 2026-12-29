"""Verify pointer dragging and confirmed tier changes against a synthetic inventory."""
from urllib.parse import urlsplit
from playwright.sync_api import expect, sync_playwright
from e2e_similar_review import DIST, ORIGIN, mock_api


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

    def intercept(route):
        nonlocal pending
        req = route.request
        url = urlsplit(req.url)
        if url.hostname == "review.test":
            file = (DIST / (url.path.lstrip("/") or "index.html")).resolve()
            if DIST in file.parents and file.is_file():
                return route.fulfill(path=str(file))
            return route.abort()
        data = mock_api(url.path)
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
    card = panel.locator(".tier-card").filter(has_text="SSD")
    bottom = panel.locator('[data-bottom="true"]')
    expect(panel.locator(".tier-retain").first).to_be_enabled()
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
        panel.get_by_text("预览释放", exact=True).click()
        expect(panel.locator(".tier-cloud-counts")).to_contain_text("20")
        panel.get_by_text("查看下一批", exact=True).click()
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
    page.close()


if __name__ == "__main__":
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        for size in [(880, 620), (1040, 680)]:
            check(browser, *size)
        browser.close()
