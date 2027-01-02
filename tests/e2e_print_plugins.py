"""Verify the unified photoprint/v1 plugin catalog and multi-printer UI without hardware."""
from pathlib import Path
import tempfile

from playwright.sync_api import expect, sync_playwright
from e2e_coverage_ui import isolated_core, open_fixture


MOCK_PLUGINS = [
    {
        "schema_version": "photoprint/v1",
        "id": "canon-selphy-cp1500",
        "name": "Canon SELPHY CP1500",
        "vendor": "Canon",
        "models": ["SELPHY CP1500"],
        "version": "1.0.0",
        "status": "experimental",
        "transport": "ipp-bonjour",
        "platforms": ["macos", "linux"],
        "requirements": ["ippfind", "ipptool"],
        "summary": {"zh": "佳能热升华照片打印机", "en": "Canon dye-sub photo printer"},
        "setup_hint": {"zh": "连接同一局域网后搜索。", "en": "Connect to the same LAN and search."},
        "capabilities": {
            "creative_print": True,
            "direct_print": True,
            "status_readback": True,
            "color_profiles": True,
            "borderless": True,
        },
        "limits": {"formats": ["image/jpeg"], "max_bytes": 67108864, "max_pixels": 64000000},
        "media": [
            {
                "id": "jpn_hagaki_100x148mm",
                "name": {"zh": "明信片 (P) · 100 × 148 mm", "en": "Postcard (P) · 100 × 148 mm"},
                "width_mm": 100,
                "height_mm": 148,
                "dpi": 300,
                "default": True,
            }
        ],
    },
    {
        "schema_version": "photoprint/v1",
        "id": "epson-picturemate-pm400",
        "name": "Epson PictureMate PM-400",
        "vendor": "Epson",
        "models": ["PM-400"],
        "version": "1.2.0",
        "status": "ready",
        "transport": "ipp-bonjour",
        "platforms": ["macos", "linux", "windows"],
        "summary": {"zh": "爱普生便携照片喷墨机", "en": "Epson compact photo inkjet"},
        "setup_hint": {"zh": "启用 Wi-Fi Direct 或局域网打印。", "en": "Join LAN Wi-Fi before searching."},
        "capabilities": {
            "creative_print": True,
            "direct_print": True,
            "status_readback": True,
            "color_profiles": True,
            "borderless": True,
        },
        "limits": {"formats": ["image/jpeg"], "max_bytes": 67108864, "max_pixels": 64000000},
        "media": [
            {
                "id": "na_index-4x6_4x6in",
                "name": {"zh": "4×6 英寸 · 102 × 152 mm", "en": "4×6 in · 102 × 152 mm"},
                "width_mm": 101.6,
                "height_mm": 152.4,
                "dpi": 300,
                "default": True,
            },
            {
                "id": "na_5x7_5x7in",
                "name": {"zh": "5×7 英寸 · 127 × 178 mm", "en": "5×7 in · 127 × 178 mm"},
                "width_mm": 127,
                "height_mm": 177.8,
                "dpi": 300,
            },
        ],
    },
    {
        "schema_version": "photoprint/v1",
        "id": "fujifilm-instax-wide",
        "name": "Fujifilm Instax Link Wide",
        "vendor": "Fujifilm",
        "models": ["Instax Link Wide"],
        "version": "0.9.0",
        "status": "community",
        "transport": "bluetooth",
        "platforms": ["macos"],
        "summary": {"zh": "富士拍立得宽幅相纸插件", "en": "Fujifilm Instax Wide photo plugin"},
        "setup_hint": {"zh": "开机并靠近电脑蓝牙范围。", "en": "Power on within Bluetooth range."},
        "capabilities": {
            "creative_print": True,
            "direct_print": False,
            "status_readback": False,
            "color_profiles": False,
            "borderless": False,
        },
        "limits": {"formats": ["image/jpeg"], "max_bytes": 33554432, "max_pixels": 32000000},
        "media": [
            {
                "id": "instax_wide_86x108mm",
                "name": {"zh": "宽幅相纸 · 86 × 108 mm", "en": "Wide Film · 86 × 108 mm"},
                "width_mm": 86,
                "height_mm": 108,
                "dpi": 318,
                "default": True,
            }
        ],
    },
    {
        "schema_version": "photoprint/v1",
        "id": "dnp-ds-rx1hs",
        "name": "DNP DS-RX1HS",
        "vendor": "DNP",
        "models": ["DS-RX1HS"],
        "version": "1.0.0",
        "status": "community",
        "transport": "usb",
        "platforms": ["macos", "windows"],
        "summary": {"zh": "DNP 商用热升华照片打印机", "en": "DNP thermal dye-sub printer"},
        "setup_hint": {"zh": "通过 USB 直连本机。", "en": "Connect via USB cable."},
        "capabilities": {
            "creative_print": True,
            "direct_print": True,
            "status_readback": True,
            "color_profiles": True,
            "borderless": True,
        },
        "limits": {"formats": ["image/jpeg"], "max_bytes": 67108864, "max_pixels": 64000000},
        "media": [
            {
                "id": "na_index-4x6_4x6in",
                "name": {"zh": "6 寸相纸 · 102 × 152 mm", "en": "4×6 Photo · 102 × 152 mm"},
                "width_mm": 101.6,
                "height_mm": 152.4,
                "dpi": 300,
                "default": True,
            }
        ],
    },
    {
        "schema_version": "photoprint/v1",
        "id": "brother-vc500w",
        "name": "Brother VC-500W",
        "vendor": "Brother",
        "models": ["VC-500W"],
        "version": "0.5.0",
        "status": "community",
        "transport": "spooler",
        "platforms": ["macos", "windows"],
        "summary": {"zh": "兄弟彩色标签与小幅照片机", "en": "Brother color roll printer"},
        "setup_hint": {"zh": "先在系统打印队列中添加设备。", "en": "Add device in system print queue."},
        "capabilities": {
            "creative_print": True,
            "direct_print": True,
            "status_readback": False,
            "color_profiles": False,
            "borderless": True,
        },
        "limits": {"formats": ["image/jpeg"], "max_bytes": 33554432, "max_pixels": 32000000},
        "media": [
            {
                "id": "brother_roll_50x100mm",
                "name": {"zh": "50 mm 卷纸 · 50 × 100 mm", "en": "50 mm Roll · 50 × 100 mm"},
                "width_mm": 50,
                "height_mm": 100,
                "dpi": 313,
                "default": True,
            }
        ],
    },
]


def exercise_live_catalog(browser, base):
    page, writes, errors = open_fixture(browser, base, 1040, 680, "zh-CN", "dark",
                                        extra_routes=("/api/printing/plugins",))
    printing = page.locator(".nav-item").filter(has_text="照片打印")
    with page.expect_response(lambda r: r.url.endswith("/printing/plugins") and r.status == 200):
        printing.click()
    expect(page.locator('.photo-print[aria-busy="false"]')).to_be_visible()
    expect(page.locator(".print-plugins")).to_be_visible()
    expect(page.locator(".print-plugin-card")).to_have_count(1)
    expect(page.locator(".print-plugin-name")).to_contain_text("Canon SELPHY CP1500")
    overflow = page.evaluate("document.documentElement.scrollWidth > document.documentElement.clientWidth")
    assert not overflow, "Unexpected horizontal overflow on live single-plugin view"
    assert not errors and not any(path == "/api/printing/submit" for path, _ in writes), (writes, errors)
    page.close()
    print("PASS live /api/printing/plugins catalog")


def exercise_multi_plugin(browser, base, width, height, locale, theme):
    page, writes, errors = open_fixture(browser, base, width, height, locale, theme)
    headers = {
        "Access-Control-Allow-Origin": base,
        "Access-Control-Allow-Headers": "*",
        "Access-Control-Allow-Methods": "POST, OPTIONS",
    }
    status_calls = []

    def fulfill_json(route, payload, status=200):
        if route.request.method == "OPTIONS":
            return route.fulfill(headers=headers, json={})
        return route.fulfill(headers=headers, status=status, json=payload)

    page.route("**/api/printing/plugins", lambda route: fulfill_json(route, {
        "schema_version": "photoprint/v1",
        "plugins": MOCK_PLUGINS,
    }))
    page.route("**/api/printing/discover", lambda route: fulfill_json(route, {
        "schema_version": "photoprint/v1",
        "plugins": [
            {**MOCK_PLUGINS[0], "device_count": 0},
            {**MOCK_PLUGINS[1], "device_count": 1},
            {**MOCK_PLUGINS[2], "device_count": 1},
            {**MOCK_PLUGINS[3], "device_count": 0, "error": "USB device offline"},
            {**MOCK_PLUGINS[4], "device_count": 0},
        ],
        "devices": [
            {
                "id": "epson-picturemate-pm400-112233",
                "plugin": "epson-picturemate-pm400",
                "name": "Epson PM-400 · 192.168.1.44",
                "media": ["na_index-4x6_4x6in", "na_5x7_5x7in"],
                "transport": "IPPS",
                "address_hint": "192.168.1.44",
            },
            {
                "id": "fujifilm-instax-wide-aabbcc",
                "plugin": "fujifilm-instax-wide",
                "name": "Instax Link Wide · Living Room",
                "media": ["instax_wide_86x108mm"],
                "transport": "bluetooth",
            },
        ],
    }))

    def handle_status(route):
        if route.request.method == "OPTIONS":
            return route.fulfill(headers=headers, json={})
        body = route.request.post_data_json or {}
        status_calls.append(body)
        if not body.get("device_id"):
            return route.fulfill(headers=headers, status=404, json={"error": "no job"})
        return route.fulfill(headers=headers, status=200, json={
            "device_id": body["device_id"],
            "printer_state": "idle",
            "reasons": [],
            "accepting": True,
            "media_ready": ["na_index-4x6_4x6in"],
            "updated_at": "2027-01-02T00:00:00Z",
        })

    page.route("**/api/printing/status", handle_status)

    printing = page.locator(".nav-item").filter(has_text="照片打印" if locale == "zh-CN" else "Photo Printing")
    printing.click()
    expect(page.locator('.photo-print[aria-busy="false"]')).to_be_visible()

    # With 5 plugins (>2), panel starts collapsed into a compact summary bar.
    toggle = page.locator(".print-plugins-head")
    expect(toggle).to_have_attribute("aria-expanded", "false")
    toggle.click()
    expect(toggle).to_have_attribute("aria-expanded", "true")
    expect(page.locator(".print-plugin-card")).to_have_count(5)

    # Search and vendor pills scale smoothly for many plugins.
    search = page.locator('.print-plugins-tools input[type="search"]')
    search.fill("Instax")
    expect(page.locator(".print-plugin-card")).to_have_count(1)
    search.press("Escape")
    expect(page.locator(".print-plugin-card")).to_have_count(5)

    page.locator(".print-vendor-pill", has_text="Epson").click()
    expect(page.locator(".print-plugin-card")).to_have_count(1)
    page.locator(".print-plugin-card-head").first.click()
    # Selecting Epson offline switches offline preview paper options to Epson's 4x6 / 5x7.
    expect(page.locator('.print-settings select').first.locator("option")).to_have_count(2)

    # Discover devices across multiple plugins.
    find_btn = page.get_by_role("button", name="查找打印机" if locale == "zh-CN" else "Find Printers")
    find_btn.click()
    expect(page.locator(".print-device-card")).to_have_count(2)

    # Select Fujifilm (status_readback=false, direct_print=false, color_profiles=false, borderless=false)
    instax_card = page.locator(".print-device-card").filter(has_text="Instax Link Wide")
    instax_card.click()
    # Plugin catalog collapses automatically to keep focus on printing controls.
    expect(toggle).to_have_attribute("aria-expanded", "false")
    # Status readback must NOT be queried for a plugin with status_readback=false.
    assert not any(c.get("device_id") == "fujifilm-instax-wide-aabbcc" for c in status_calls), status_calls
    direct_btn = page.get_by_role("button", name="原件直印" if locale == "zh-CN" else "Print original")
    expect(direct_btn).to_be_disabled()

    # Switch to Epson (status_readback=true, direct_print=true)
    epson_card = page.locator(".print-device-card").filter(has_text="Epson PM-400")
    epson_card.click()
    expect(direct_btn).to_be_enabled()
    expect(page.locator(".print-monitor")).to_be_visible()

    # Verify zero horizontal overflow in both window sizes and themes.
    overflow = page.evaluate("document.documentElement.scrollWidth > document.documentElement.clientWidth")
    assert not overflow, f"Horizontal overflow at {width}x{height} {locale} {theme}"
    assert not errors and not any(path == "/api/printing/submit" for path, _ in writes), (writes, errors)
    page.close()
    print("PASS multi-plugin catalog & device selection", width, height, locale, theme)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as folder, isolated_core(Path(folder).resolve()) as base, sync_playwright() as pw:
        browser = pw.chromium.launch(headless=True)
        exercise_live_catalog(browser, base)
        for scenario in [(880, 620, "zh-CN", "light"), (1040, 680, "en-US", "dark")]:
            exercise_multi_plugin(browser, base, *scenario)
        browser.close()
