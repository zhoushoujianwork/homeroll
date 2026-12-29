#!/usr/bin/env python3
"""Generate RollMori Minimal Scheme 2 (Golden-Hour Gradient 'RM') app icons and favicon.

Produces:
  - Release icon set: desktop/src-tauri/icons/
      icon.svg, icon.png (1024), 32x32.png, 128x128.png, 128x128@2x.png, icon.icns, icon.ico
  - Dev icon set:     desktop/src-tauri/icons/dev/
      icon.svg, icon.png (1024), 32x32.png, 128x128.png, 128x128@2x.png, icon.icns, icon.ico
  - Web favicon:      desktop/public/favicon.svg
"""

from __future__ import annotations

import math
import subprocess
import tempfile
from pathlib import Path
from PIL import Image

REPO_ROOT = Path(__file__).resolve().parent.parent
ICONS_DIR = REPO_ROOT / "desktop" / "src-tauri" / "icons"
DEV_ICONS_DIR = ICONS_DIR / "dev"
FAVICON_PATH = REPO_ROOT / "desktop" / "public" / "favicon.svg"
CHROME_BIN = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
ICONUTIL_BIN = "/usr/bin/iconutil"

ICO_SIZES = [(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)]
ICONSET_SPECS = [
    ("icon_16x16.png", 16),
    ("icon_16x16@2x.png", 32),
    ("icon_32x32.png", 32),
    ("icon_32x32@2x.png", 64),
    ("icon_128x128.png", 128),
    ("icon_128x128@2x.png", 256),
    ("icon_256x256.png", 256),
    ("icon_256x256@2x.png", 512),
    ("icon_512x512.png", 512),
    ("icon_512x512@2x.png", 1024),
]


def squircle_path(x: float, y: float, w: float, h: float, n: float = 5.0, steps: int = 180) -> str:
    """Generate Apple-style continuous superellipse (squircle) SVG path."""
    cx = x + w / 2.0
    cy = y + h / 2.0
    rx = w / 2.0
    ry = h / 2.0
    pts = []
    for i in range(steps):
        t = (2.0 * math.pi * i) / steps
        ct = math.cos(t)
        st = math.sin(t)
        px = cx + rx * (abs(ct) ** (2.0 / n)) * (1 if ct >= 0 else -1)
        py = cy + ry * (abs(st) ** (2.0 / n)) * (1 if st >= 0 else -1)
        pts.append(f"{px:.2f},{py:.2f}")
    return "M " + " L ".join(pts) + " Z"


SQ_ICON = squircle_path(100, 100, 824, 824, n=5.0, steps=180)
SQ_INNER = squircle_path(104, 104, 816, 816, n=5.0, steps=180)


def build_minimal_2_svg(*, dev_badge: bool = False) -> str:
    """Minimal Scheme 2: Golden-Hour Modern Gradient 'RM' — sleek Swiss geometric white RM on editorial sunset gradient."""
    dev_defs = ""
    dev_layer = ""
    if dev_badge:
        dev_defs = """
    <filter id="devBadgeShadowM2" x="-25%" y="-25%" width="150%" height="175%">
      <feDropShadow dx="0" dy="10" stdDeviation="12" flood-color="#280614" flood-opacity="0.46"/>
      <feDropShadow dx="0" dy="2" stdDeviation="3" flood-color="#000000" flood-opacity="0.28"/>
    </filter>
    <linearGradient id="devBadgeGradM2" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#232329"/>
      <stop offset="100%" stop-color="#0E0E12"/>
    </linearGradient>
    <linearGradient id="devRimGradM2" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#FFFFFF" stop-opacity="0.42"/>
      <stop offset="50%" stop-color="#FFFFFF" stop-opacity="0.14"/>
      <stop offset="100%" stop-color="#FFFFFF" stop-opacity="0.24"/>
    </linearGradient>"""
        dev_layer = """
    <!-- Matte-Obsidian DEV Capsule Pill (x=572..876, y=738..864, rx=48; clear of y=330..694 RM monogram) -->
    <g filter="url(#devBadgeShadowM2)">
      <rect x="572" y="738" width="304" height="126" rx="48" fill="url(#devBadgeGradM2)"/>
      <rect x="574.5" y="740.5" width="299" height="121" rx="45.5" fill="none" stroke="url(#devRimGradM2)" stroke-width="4.5"/>
      <text x="727" y="802"
            text-anchor="middle"
            dominant-baseline="central"
            fill="#FFFFFF"
            font-family="-apple-system, BlinkMacSystemFont, 'SF Pro Display', 'SF Pro Rounded', 'Helvetica Neue', Arial, sans-serif"
            font-size="78"
            font-weight="800"
            letter-spacing="6">DEV</text>
    </g>"""

    return f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" width="1024" height="1024">
  <defs>
    <clipPath id="clipM2"><path d="{SQ_ICON}"/></clipPath>
    <filter id="dockM2" x="-15%" y="-15%" width="130%" height="135%">
      <feDropShadow dx="0" dy="20" stdDeviation="22" flood-color="#7A1D2B" flood-opacity="0.28"/>
      <feDropShadow dx="0" dy="4" stdDeviation="6" flood-color="#000000" flood-opacity="0.14"/>
    </filter>
    <filter id="glyphShadowM2" x="-20%" y="-20%" width="140%" height="145%">
      <feDropShadow dx="0" dy="14" stdDeviation="16" flood-color="#6B1420" flood-opacity="0.26"/>
    </filter>
    <!-- Lush golden-hour coral -> sunset rose -> deep plum-amber editorial gradient -->
    <linearGradient id="bgM2" x1="0.1" y1="0" x2="0.9" y2="1">
      <stop offset="0%" stop-color="#FF8A50"/>
      <stop offset="48%" stop-color="#EA4C56"/>
      <stop offset="100%" stop-color="#9A265E"/>
    </linearGradient>
    <radialGradient id="topBloomM2" cx="25%" cy="15%" r="65%">
      <stop offset="0%" stop-color="#FFD48A" stop-opacity="0.45"/>
      <stop offset="55%" stop-color="#FF7849" stop-opacity="0.06"/>
      <stop offset="100%" stop-color="#9A265E" stop-opacity="0"/>
    </radialGradient>
    <linearGradient id="glassM2" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#FFFFFF"/>
      <stop offset="100%" stop-color="#FFF5F7"/>
    </linearGradient>
    <linearGradient id="rimM2" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#FFFFFF" stop-opacity="0.42"/>
      <stop offset="40%" stop-color="#FFFFFF" stop-opacity="0.08"/>
      <stop offset="100%" stop-color="#4A0922" stop-opacity="0.25"/>
    </linearGradient>{dev_defs}
  </defs>

  <g filter="url(#dockM2)">
    <path d="{SQ_ICON}" fill="url(#bgM2)"/>
  </g>
  <g clip-path="url(#clipM2)">
    <path d="{SQ_ICON}" fill="url(#topBloomM2)"/>

    <g filter="url(#glyphShadowM2)" opacity="0.97">
      <path transform="translate(96 96) scale(13)" fill="none" stroke="white"
            stroke-width="5" stroke-linejoin="round" stroke-linecap="round"
            d="M11 45V19h8a7 7 0 0 1 0 14h-8m8 0 8 12m6 0V19l10 17 10-17v26"/>
    </g>{dev_layer}

    <path d="{SQ_INNER}" fill="none" stroke="url(#rimM2)" stroke-width="5"/>
  </g>
</svg>
'''


def build_favicon_svg() -> str:
    return (REPO_ROOT / "site/assets/rollmori.svg").read_text(encoding="utf-8")


def rasterize_svg_chrome(svg_path: Path, png_path: Path, size: int = 1024) -> None:
    """Render an SVG with transparent background at exact pixel size via headless Chrome."""
    html = f'''<!doctype html>
<html>
<head>
<meta charset="utf-8">
<style>
  html, body {{
    margin: 0; padding: 0;
    width: {size}px; height: {size}px;
    background: transparent;
    overflow: hidden;
  }}
  svg {{ display: block; width: {size}px; height: {size}px; }}
</style>
</head>
<body>
{svg_path.read_text(encoding="utf-8")}
</body>
</html>'''
    with tempfile.TemporaryDirectory(prefix="homeroll-icon-render-") as tmpdir:
        html_path = Path(tmpdir) / "render.html"
        html_path.write_text(html, encoding="utf-8")
        cmd = [
            CHROME_BIN,
            "--headless=new",
            "--disable-gpu",
            "--no-sandbox",
            "--hide-scrollbars",
            "--default-background-color=00000000",
            f"--window-size={size},{size}",
            "--force-device-scale-factor=1",
            f"--screenshot={png_path}",
            f"file://{html_path}",
        ]
        subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def build_icon_bundle(out_dir: Path, svg_content: str) -> None:
    """Write SVG master, rasterize 1024px PNG, and build PNG/ICNS/ICO icon set."""
    out_dir.mkdir(parents=True, exist_ok=True)
    svg_path = out_dir / "icon.svg"
    png_1024_path = out_dir / "icon.png"

    svg_path.write_text(svg_content, encoding="utf-8")
    rasterize_svg_chrome(svg_path, png_1024_path, size=1024)

    master = Image.open(png_1024_path).convert("RGBA")
    if master.size != (1024, 1024):
        master = master.resize((1024, 1024), Image.Resampling.LANCZOS)
        master.save(png_1024_path, format="PNG")

    # Tauri standard PNG sizes
    for filename, px in [("32x32.png", 32), ("128x128.png", 128), ("128x128@2x.png", 256)]:
        resized = master.resize((px, px), Image.Resampling.LANCZOS)
        resized.save(out_dir / filename, format="PNG")

    # Multi-size Windows ICO
    ico_path = out_dir / "icon.ico"
    master.save(ico_path, format="ICO", sizes=ICO_SIZES)

    # Full macOS .icns via temporary .iconset
    icns_path = out_dir / "icon.icns"
    with tempfile.TemporaryDirectory(prefix="homeroll-iconset-") as tmpdir:
        iconset_dir = Path(tmpdir) / "RollMori.iconset"
        iconset_dir.mkdir()
        for filename, px in ICONSET_SPECS:
            img = master if px == 1024 else master.resize((px, px), Image.Resampling.LANCZOS)
            img.save(iconset_dir / filename, format="PNG")
        subprocess.run(
            [ICONUTIL_BIN, "-c", "icns", str(iconset_dir), "-o", str(icns_path)],
            check=True,
        )


def main() -> None:
    print("Generating Release icon set (Minimal Scheme 2) ->", ICONS_DIR)
    build_icon_bundle(ICONS_DIR, build_minimal_2_svg(dev_badge=False))

    print("Generating Dev icon set     (Minimal Scheme 2) ->", DEV_ICONS_DIR)
    build_icon_bundle(DEV_ICONS_DIR, build_minimal_2_svg(dev_badge=True))

    FAVICON_PATH.parent.mkdir(parents=True, exist_ok=True)
    FAVICON_PATH.write_text(build_favicon_svg(), encoding="utf-8")
    print("Generated web favicon       ->", FAVICON_PATH)


if __name__ == "__main__":
    main()
