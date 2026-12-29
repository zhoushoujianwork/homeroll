"""Exercise date navigation on an isolated, intercept-only library."""
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright
from e2e_similar_review import DIST, ORIGIN, mock_api


def check(browser, width, height, theme):
    page = browser.new_page(locale="zh-CN", timezone_id="Asia/Singapore", color_scheme=theme,
                            viewport={"width": width, "height": height}, service_workers="block")
    writes = []
    dates = ["2025-08-10T16:01:00Z", "2025-01-03", None]

    def intercept(route):
        req = route.request
        url = urlsplit(req.url)
        if url.hostname == "review.test":
            file = (DIST / (url.path.lstrip("/") or "index.html")).resolve()
            if DIST in file.parents and file.is_file():
                return route.fulfill(path=str(file))
            return route.abort()
        if req.method not in ("GET", "OPTIONS") and url.path.startswith(("/api/assets", "/api/cleanup", "/api/jobs")):
            writes.append(url.path)
        data = mock_api(url.path)
        if url.path == "/api/assets":
            data["assets"] = [
                dict(id=f"a{i}", media_type="photo", capture_time=date, category="family",
                     original_name=f"test{i}.jpg", source_kind="local", canonical_replica_id=f"r{i}",
                     canonical_uri=f"/fixture/test{i}.jpg", primary_sha256=str(i)*64)
                for i, date in enumerate(dates)]
        return route.fulfill(json=data, headers={"Access-Control-Allow-Origin": ORIGIN,
                             "Access-Control-Allow-Headers": "*", "Access-Control-Allow-Methods": "*"})
    page.route("**/*", intercept)
    page.goto(ORIGIN, wait_until="domcontentloaded")
    page.set_default_timeout(4000)

    def bucket(key):
        return page.locator(f'[data-time-bucket="{key}"]')

    try:
        switch = page.locator("[data-time-view=all]")
        expect(switch).to_have_attribute("aria-pressed", "true")
        expect(page.locator(".tile-date").first).to_have_text("2025-08-11")
        switch.press("ArrowRight")
        expect(page.locator("[data-time-bucket]")).to_have_count(2)
        bucket("2025").press("ArrowRight")
        expect(bucket("unknown")).to_be_focused()
        keys = ["2025", "2025-08", "2025-08-11"]
        for key in keys:
            bucket(key).click()
        expect(page.locator("[data-time-bucket]")).to_have_count(0)
        for key in reversed(keys):
            page.locator("[data-time-back]").click()
            expect(bucket(key)).to_be_focused()
        bucket("unknown").click()
        expect(page.locator("[data-time-bucket]")).to_have_count(0)
        page.keyboard.press("Escape")
        expect(bucket("unknown")).to_be_focused()
        switch.click()
        expect(page.locator("[data-time-back]")).to_have_count(0)
        assert not writes, writes
        print("PASS", width, theme)
    except Exception:
        print(page.locator("body").inner_text()[:1000])
        raise
    finally:
        page.close()


if __name__ == "__main__":
    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        check(browser, 880, 620, "dark")
        check(browser, 1040, 680, "light")
        browser.close()
