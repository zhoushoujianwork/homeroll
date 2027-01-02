"""Exercise complete gallery interactions against intercepted synthetic media."""
import os
import subprocess
import tempfile
from pathlib import Path
from urllib.parse import urlsplit

from PIL import Image
from playwright.sync_api import expect, sync_playwright
from e2e_similar_review import DIST, ORIGIN, mock_api


def exercise(browser, tmp, width, height, theme):
    page = browser.new_page(locale="zh-CN", viewport=dict(width=width, height=height),
                            color_scheme=theme, service_workers="block")
    page.set_default_timeout(6000)
    errors, requests = [], []
    page.on("pageerror", lambda error: errors.append(error.stack))
    names = ["落日.jpg", "海岸.jpg", "海风.webm"]
    assets = [dict(id=f"a{i}", media_type="video" if i == 2 else "photo", category="family",
                   original_name=name, capture_time="2026-01-02", canonical_replica_id=f"r{i}",
                   canonical_uri="/fixture/" + name, primary_sha256=str(i)*64, tags=["旅行", "收藏"],
                   source_name="相机", source_kind="local", source_id="camera")
              for i, name in enumerate(names)]
    assets[0]["live_video_id"] = "live"
    headers = {"Access-Control-Allow-Origin": ORIGIN, "Access-Control-Allow-Headers": "*",
               "Access-Control-Allow-Methods": "*"}

    def intercept(route):
        url = urlsplit(route.request.url)
        if url.hostname == "review.test":
            file = (DIST / (url.path.lstrip("/") or "index.html")).resolve()
            if DIST in file.parents and file.is_file():
                return route.fulfill(path=str(file))
            return route.abort()
        data = mock_api(url.path)
        if url.path == "/api/archive/config":
            data = dict(configured=False, target_location="", target_kind="local")
        if url.path == "/api/assets":
            data["assets"] = assets
        elif url.path == "/api/assets/live/copies":
            requests.append(url.query)
            data = dict(asset_id="live", copies=[dict(status="verified", replica_id="clip",
                                                      uri="/fixture/live.mov", source_kind="local")])
        elif url.path.startswith("/api/media/"):
            video = url.path.endswith("/video")
            return route.fulfill(path=str(tmp / ("clip.webm" if video else "photo.jpg")),
                                 content_type="video/webm" if video else "image/jpeg", headers=headers)
        return route.fulfill(json=data, headers=headers)

    page.route("**/*", intercept)
    page.goto(ORIGIN, wait_until="domcontentloaded")
    find = page.locator
    live = find(".photo-frame:has(.live-photo-badge)")
    live.hover()
    clip = find(".live-hover-video.is-playing")
    expect(clip).to_have_js_property("muted", True)
    expect(live.locator(".tile-date")).to_be_hidden()
    expect(live.locator(".live-photo-badge")).to_be_visible()
    page.mouse.move(1, 1)
    expect(clip).to_have_count(0)
    page.emulate_media(reduced_motion="reduce")
    live.hover()
    page.wait_for_timeout(450)
    assert requests == ["purpose=live"]
    live.click()
    expect(find(".viewer-inspector")).to_have_count(0)
    page.keyboard.down("Space")
    held = find(".live-photo-video.is-playing")
    expect(held).to_have_js_property("muted", True)
    expect(held).to_have_js_property("controls", False)
    page.keyboard.up("Space")
    expect(find(".live-photo-video")).to_have_count(0)
    expect(find(".canvas-tools")).to_be_visible()
    find(".live-photo-toggle").click()
    expect(find(".live-photo-video.is-playing")).to_have_js_property("paused", False)
    assert requests == ["purpose=live"] * 3
    find(".live-photo-toggle").click()
    find(".canvas-image").dblclick()
    expect(find(".photo-canvas")).to_have_attribute("data-zoom", "2")
    page.mouse.down()
    page.mouse.move(width // 2 + 80, height // 2)
    page.mouse.up()
    assert "translate(0px, 0px)" not in find(".canvas-image").get_attribute("style")
    page.keyboard.press("ArrowRight")
    expect(find(".photo-canvas")).to_have_attribute("data-zoom", "1")
    page.keyboard.press("i")
    expect(find(".viewer-inspector")).to_be_visible()
    find(".tag-inline-input").fill("i j k")
    expect(find(".viewer-header strong")).to_have_text(names[1])
    if os.getenv("GALLERY_SHOTS"):
        page.screenshot(path=str(Path(os.environ["GALLERY_SHOTS"]) / f"info-{width}.png"))
    find(".viewer-info").click()
    find(".viewer-next").click()
    movie = find(".lightbox-video")
    expect(find(".movie-controls")).to_be_visible()
    expect(movie).to_have_js_property("paused", False)
    movie.evaluate("video => video.focus()")
    page.keyboard.press("Space")
    expect(movie).to_have_js_property("paused", True)
    find(".movie-buttons select").select_option("1.5")
    expect(movie).to_have_js_property("playbackRate", 1.5)
    find(".viewer-prev").click()
    expect(movie).to_have_count(0)
    page.keyboard.press("Escape")
    expect(find(".photo-viewer")).to_have_count(0)
    find("[data-time-view=month]").click()
    expect(find(".time-cover > span")).to_have_count(3)
    assert not errors, errors
    print("PASS gallery", width, theme)
    page.close()


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory, sync_playwright() as pw:
        tmp = Path(directory)
        Image.new("RGB", (960, 640), "#3c7383").save(tmp / "photo.jpg")
        subprocess.run(["ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i",
                        "testsrc2=s=320x180:r=12:d=12", "-c:v", "libvpx", "-deadline", "realtime",
                        str(tmp / "clip.webm")], check=True)
        browser = pw.chromium.launch(headless=True)
        exercise(browser, tmp, 880, 620, "dark")
        exercise(browser, tmp, 1040, 680, "light")
        browser.close()
