"""Run after make test-desktop. LIVE_DIST may point at another local build.

--baseline reports timing regressions without enforcing latency budgets.
Integrity, motion preference, isolation and cleanup checks remain mandatory.
"""
import argparse
import json
import math
import os
from pathlib import Path
import subprocess
import tempfile
from urllib.parse import urlsplit

from PIL import Image
from playwright.sync_api import sync_playwright
from e2e_similar_review import DIST, ORIGIN, mock_api


SAMPLES = 20
LIMITS = {"p50_ms": 320, "p95_ms": 450, "release_max_ms": 180}

# Measure on the browser clock. A Playwright round trip is not part of the
# latency. 'playing' alone does not guarantee a frame reached the compositor.
PROBE = """
() => {
  const selector = "video.live-hover-video";
  const p = window.probe = {starts: [], releases: [], peak: 0, violations: [], entries: 0};
  const observed = new Set();
  const tiles = document.querySelectorAll(".photo-frame:has(.live-photo-badge)");
  for (const tile of tiles) {
    tile.addEventListener("pointerenter", e => {
      if (e.target !== tile) return;
      p.entries++;
      tile.enter = performance.now();
      tile.leave = undefined;
    }, true);
    tile.addEventListener("pointerleave", e => { if (e.target === tile) tile.leave = performance.now() }, true);
  }
  new MutationObserver(() => {
    const clips = document.querySelectorAll(selector);
    p.peak = Math.max(p.peak, clips.length);
    for (const clip of clips) {
      if (observed.has(clip)) continue;
      observed.add(clip);
      const tile = clip.tile = clip.closest(".photo-frame");
      const start = tile.enter;
      clip.requestVideoFrameCallback(() => {
        if (!clip.isConnected) return;
        if (!clip.muted || !tile.matches(":hover") || !Number.isFinite(start))
          p.violations.push("unexpected first frame");
        p.starts.push(performance.now() - start);
      });
    }
    for (const clip of observed) {
      if (clip.isConnected) continue;
      observed.delete(clip);
      if (!clip.paused || clip.getAttribute("src") || !Number.isFinite(clip.tile.leave))
        p.violations.push("clip removed without leave, pause or src release");
      p.releases.push(performance.now() - clip.tile.leave);
    }
  }).observe(document, {subtree: true, childList: true});
}
"""


def exercise(browser, tmp, dist):
    page = browser.new_page(locale="zh-CN", viewport=dict(width=1040, height=680),
                            reduced_motion="no-preference", service_workers="block")
    page.set_default_timeout(5000)
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))
    requests = dict(copies=0, video=0)
    assets = [dict(id=f"a{i}", media_type="photo", category="family", original_name=f"{i}.jpg",
                   capture_time="2026-01-02", canonical_replica_id=f"r{i}", live_video_id=f"live{i}",
                   canonical_uri=f"/fixture/{i}.jpg", primary_sha256=str(i)*64,
                   source_name="Camera", source_kind="local", source_id="camera") for i in range(3)]
    headers = {"Access-Control-Allow-Origin": ORIGIN, "Access-Control-Allow-Headers": "*",
               "Access-Control-Allow-Methods": "*"}

    def intercept(route):
        url = urlsplit(route.request.url)
        if url.hostname == "review.test":
            file = (dist / (url.path.lstrip("/") or "index.html")).resolve()
            if dist in file.parents and file.is_file():
                return route.fulfill(path=str(file))
            return route.abort()
        data = mock_api(url.path)
        if url.path == "/api/archive/config":
            data = dict(configured=False, target_location="", target_kind="local")
        elif url.path == "/api/assets":
            data["assets"] = assets
        elif url.path.endswith("/copies"):
            requests["copies"] += 1
            key = url.path.split("/")[-2]
            data = dict(asset_id=key, copies=[dict(status="verified", replica_id=key+"-clip",
                                                   uri="/fixture/live.mov", source_kind="local")])
        elif url.path.startswith("/api/media/"):
            video = url.path.endswith("/video")
            requests["video"] += int(video)
            return route.fulfill(path=str(tmp / ("clip.webm" if video else "photo.jpg")),
                                 content_type="video/webm" if video else "image/jpeg", headers=headers)
        return route.fulfill(json=data, headers=headers)

    page.route("**/*", intercept)
    page.goto(ORIGIN, wait_until="domcontentloaded")
    tiles = page.locator(".photo-frame:has(.live-photo-badge)")
    tiles.nth(2).wait_for()
    page.wait_for_function("Array.from(document.images).every(img => img.complete)")
    page.evaluate(PROBE)
    centers = tiles.evaluate_all("""tiles => tiles.map(t => {
      const r = t.getBoundingClientRect(); return [r.x + r.width/2, r.y + r.height/2];
    })""")

    for i in range(18):
        page.mouse.move(*centers[i % 3])
    page.mouse.move(1, 1)
    page.wait_for_timeout(500)
    rapid = requests.copy()
    page.emulate_media(reduced_motion="reduce")
    page.mouse.move(*centers[0])
    page.wait_for_timeout(500)
    page.mouse.move(1, 1)
    reduced = {key: count - rapid[key] for key, count in requests.items()}
    page.emulate_media(reduced_motion="no-preference")
    assert page.evaluate("probe.entries") == 19, "Not all simulated hovers reached a tile"

    # Move directly between adjacent tiles to expose simultaneous video layers.
    for i in range(SAMPLES):
        page.mouse.move(*centers[i % 3])
        page.wait_for_function("n => probe.starts.length >= n", arg=i+1)
    page.mouse.move(1, 1)
    page.wait_for_function("n => probe.releases.length >= n", arg=SAMPLES)
    probe = page.evaluate("probe")
    page.close()
    ordered = sorted(probe["starts"])
    result = dict(browser=browser.version, samples=len(ordered),
                  p50_ms=round(ordered[math.ceil(len(ordered)*.50)-1], 2),
                  p95_ms=round(ordered[math.ceil(len(ordered)*.95)-1], 2),
                  release_max_ms=round(max(probe["releases"]), 2),
                  peak_videos=probe["peak"], released=len(probe["releases"]),
                  rapid_requests=rapid, reduced_requests=reduced, total_requests=requests,
                  errors=errors + probe["violations"], limits=LIMITS)
    print(json.dumps(result, ensure_ascii=False), flush=True)
    assert not result["errors"], result
    assert result["samples"] == result["released"] == SAMPLES and result["peak_videos"] == 1, result
    assert not any(rapid.values()) and not any(reduced.values()), result
    assert result["release_max_ms"] <= LIMITS["release_max_ms"], result
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--baseline", action="store_true")
    args = parser.parse_args()
    dist = Path(os.getenv("LIVE_DIST", DIST)).resolve()
    if not (dist / "index.html").is_file():
        parser.error("Build the desktop bundle or specify LIVE_DIST")
    with tempfile.TemporaryDirectory() as directory, sync_playwright() as pw:
        tmp = Path(directory)
        Image.new("RGB", (960, 640), "#3c7383").save(tmp / "photo.jpg")
        subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i",
                        "testsrc2=s=640x360:r=24:d=3", "-c:v", "libvpx", "-deadline", "realtime",
                        str(tmp / "clip.webm")], check=True)
        browser = pw.chromium.launch(headless=True)
        report = exercise(browser, tmp, dist)
        browser.close()
    if not args.baseline:
        assert all(report[key] <= limit for key, limit in LIMITS.items()), report
