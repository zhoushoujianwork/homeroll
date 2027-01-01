"""Run after make build-core test-desktop. All printer requests are intercepted."""
from pathlib import Path
import tempfile

from playwright.sync_api import expect, sync_playwright
from e2e_coverage_ui import isolated_core, open_fixture


def exercise(browser, base, width, height, locale, theme):
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme)
    codes = [409, 404]
    calls = []
    headers = {"Access-Control-Allow-Origin": base, "Access-Control-Allow-Headers": "*",
               "Access-Control-Allow-Methods": "POST, OPTIONS"}

    def respond(route):
        request = route.request
        if request.method == "OPTIONS":
            return route.fulfill(headers=headers, json={})
        calls.append(request.post_data_json)
        return route.fulfill(headers=headers, status=codes.pop(0), json={"error": "fixture"})

    page.route("**/api/printing/status", respond)
    nav = page.locator(".nav-item")
    printing = nav.filter(has_text="照片打印" if locale == "zh-CN" else "Photo Printing")
    monitor = page.locator(".print-monitor")
    with page.expect_response(lambda r: r.url.endswith("/printing/status") and r.status == 404):
        printing.click()
    expect(page.locator('.photo-print[aria-busy="false"]')).to_be_visible()
    expect(monitor).to_have_count(0)
    assert calls == [{}, {}]
    nav.first.click()
    codes.extend([409, 409])
    printing.click()
    expect(monitor.get_by_role("alert")).to_be_visible()
    assert len(calls) == 4
    codes.append(502)
    refresh = monitor.get_by_role("button")
    refresh.focus()
    refresh.press("Enter")
    expect(refresh).to_be_enabled()
    expect(monitor.get_by_role("alert")).to_be_visible()
    assert len(calls) == 5
    codes.append(404)
    refresh.click()
    expect(monitor).to_have_count(0)
    assert calls == [{}] * 6 and not errors, (calls, errors)
    assert not any(path == "/api/printing/submit" for path, _ in writes)
    page.close()
    print("PASS empty, contention, failure and refresh", width, locale)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as folder, isolated_core(Path(folder).resolve()) as base, sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        for scenario in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            exercise(browser, base, *scenario)
        browser.close()
