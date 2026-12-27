#!/usr/bin/env python3
"""Generate HomeRoll Scheme A (Warm Film Monogram 'HR') app icons and favicon.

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


def squircle_path(x: float, y: float, w: float, h: float, n: float = 5.0, steps: int = 160) -> str:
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


SQ_ICON = squircle_path(100, 100, 824, 824, n=5.0)
SQ_INNER = squircle_path(106, 106, 812, 812, n=5.0)
SQ_CLIP = SQ_ICON
SQ_FAVICON = squircle_path(6, 6, 116, 116, n=5.0, steps=120)
SQ_FAVICON_INNER = squircle_path(7.5, 7.5, 113, 113, n=5.0, steps=120)


def build_scheme_a_svg(*, dev_badge: bool = False) -> str:
    """Scheme A: Warm Film Monogram 'HR' — obsidian + terracotta + cream + camera lens R."""
    dev_defs = ""
    dev_layer = ""
    if dev_badge:
        dev_defs = """
    <filter id="devBadgeShadowA" x="-25%" y="-25%" width="150%" height="170%">
      <feDropShadow dx="0" dy="10" stdDeviation="12" flood-color="#000000" flood-opacity="0.54"/>
      <feDropShadow dx="0" dy="2" stdDeviation="3" flood-color="#001A40" flood-opacity="0.35"/>
    </filter>
    <linearGradient id="devBadgeGradA" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#289BFF"/>
      <stop offset="52%" stop-color="#0A7BFF"/>
      <stop offset="100%" stop-color="#0058CC"/>
    </linearGradient>
    <linearGradient id="devRimGradA" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#FFFFFF" stop-opacity="0.55"/>
      <stop offset="45%" stop-color="#FFFFFF" stop-opacity="0.18"/>
      <stop offset="100%" stop-color="#002A66" stop-opacity="0.45"/>
    </linearGradient>"""
        dev_layer = """
    <!-- High-contrast macOS DEV Capsule Badge (bottom-right, clear of H and R lens) -->
    <g filter="url(#devBadgeShadowA)">
      <rect x="554" y="734" width="324" height="134" rx="52" fill="url(#devBadgeGradA)"/>
      <rect x="557" y="737" width="318" height="128" rx="49" fill="none" stroke="url(#devRimGradA)" stroke-width="5"/>
      <text x="719" y="802"
            text-anchor="middle"
            dominant-baseline="central"
            fill="#FFFFFF"
            font-family="-apple-system, BlinkMacSystemFont, 'SF Pro Display', 'SF Pro Rounded', 'Helvetica Neue', Arial, sans-serif"
            font-size="84"
            font-weight="800"
            letter-spacing="6">DEV</text>
    </g>"""

    return f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" width="1024" height="1024">
  <defs>
    <clipPath id="sqClipA">
      <path d="{SQ_CLIP}"/>
    </clipPath>
    <filter id="dockShadowA" x="-15%" y="-15%" width="130%" height="135%">
      <feDropShadow dx="0" dy="22" stdDeviation="24" flood-color="#000000" flood-opacity="0.34"/>
      <feDropShadow dx="0" dy="4" stdDeviation="6" flood-color="#000000" flood-opacity="0.18"/>
    </filter>
    <filter id="markShadowA" x="-20%" y="-20%" width="140%" height="140%">
      <feDropShadow dx="0" dy="14" stdDeviation="16" flood-color="#0A0807" flood-opacity="0.48"/>
    </filter>
    <filter id="lensGlowA" x="-30%" y="-30%" width="160%" height="160%">
      <feDropShadow dx="0" dy="6" stdDeviation="10" flood-color="#000000" flood-opacity="0.45"/>
    </filter>

    <linearGradient id="bgGradA" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#2D2724"/>
      <stop offset="52%" stop-color="#1E1B19"/>
      <stop offset="100%" stop-color="#131110"/>
    </linearGradient>
    <radialGradient id="warmHaloA" cx="52%" cy="46%" r="54%">
      <stop offset="0%" stop-color="#E87A4F" stop-opacity="0.22"/>
      <stop offset="58%" stop-color="#C96442" stop-opacity="0.06"/>
      <stop offset="100%" stop-color="#131110" stop-opacity="0"/>
    </radialGradient>
    <linearGradient id="rimGradA" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#FFFFFF" stop-opacity="0.22"/>
      <stop offset="30%" stop-color="#FFFFFF" stop-opacity="0.05"/>
      <stop offset="100%" stop-color="#000000" stop-opacity="0.35"/>
    </linearGradient>

    <linearGradient id="creamGradA" x1="0" y1="0" x2="0.2" y2="1">
      <stop offset="0%" stop-color="#FFFDF9"/>
      <stop offset="55%" stop-color="#F5EFE6"/>
      <stop offset="100%" stop-color="#DFD5C7"/>
    </linearGradient>
    <linearGradient id="terraGradA" x1="0" y1="0" x2="0.3" y2="1">
      <stop offset="0%" stop-color="#F48A5E"/>
      <stop offset="48%" stop-color="#DA683F"/>
      <stop offset="100%" stop-color="#B54925"/>
    </linearGradient>
    <linearGradient id="roofGradA" x1="0" y1="0" x2="1" y2="0.8">
      <stop offset="0%" stop-color="#F6A274"/>
      <stop offset="50%" stop-color="#DF6D43"/>
      <stop offset="100%" stop-color="#BD4F29"/>
    </linearGradient>
    <radialGradient id="lensGlassA" cx="38%" cy="34%" r="68%">
      <stop offset="0%" stop-color="#3F3834"/>
      <stop offset="45%" stop-color="#1A1716"/>
      <stop offset="100%" stop-color="#0B0A09"/>
    </radialGradient>
    <radialGradient id="amberCoreA" cx="42%" cy="38%" r="60%">
      <stop offset="0%" stop-color="#FFE29E"/>
      <stop offset="48%" stop-color="#F29549"/>
      <stop offset="100%" stop-color="#C25128"/>
    </radialGradient>{dev_defs}
  </defs>

  <!-- Base Squircle with macOS Dock Shadow -->
  <g filter="url(#dockShadowA)">
    <path d="{SQ_ICON}" fill="url(#bgGradA)"/>
  </g>

  <g clip-path="url(#sqClipA)">
    <path d="{SQ_ICON}" fill="url(#warmHaloA)"/>

    <!-- Subtle 35mm Film Sprocket Holes on Left & Right Edges -->
    <g fill="#F6EFE6" opacity="0.11">
      <rect x="138" y="218" width="22" height="38" rx="6"/>
      <rect x="138" y="302" width="22" height="38" rx="6"/>
      <rect x="138" y="386" width="22" height="38" rx="6"/>
      <rect x="138" y="470" width="22" height="38" rx="6"/>
      <rect x="138" y="554" width="22" height="38" rx="6"/>
      <rect x="138" y="638" width="22" height="38" rx="6"/>
      <rect x="138" y="722" width="22" height="38" rx="6"/>

      <rect x="864" y="218" width="22" height="38" rx="6"/>
      <rect x="864" y="302" width="22" height="38" rx="6"/>
      <rect x="864" y="386" width="22" height="38" rx="6"/>
      <rect x="864" y="470" width="22" height="38" rx="6"/>
      <rect x="864" y="554" width="22" height="38" rx="6"/>
      <rect x="864" y="638" width="22" height="38" rx="6"/>
      <rect x="864" y="722" width="22" height="38" rx="6"/>
    </g>

    <!-- Main Sculpted Roof + HR Monogram -->
    <g filter="url(#markShadowA)">
      <!-- Subtle Architectural Home Roofline crowning the HR monogram -->
      <path d="M 244 358 L 512 198 L 780 358"
            fill="none" stroke="url(#roofGradA)" stroke-width="44"
            stroke-linecap="round" stroke-linejoin="round"/>
      <!-- Soft top highlight on roof -->
      <path d="M 248 352 L 512 194 L 776 352"
            fill="none" stroke="#FFD6BE" stroke-opacity="0.35" stroke-width="6"
            stroke-linecap="round" stroke-linejoin="round"/>

      <!-- Letter H (Warm Cream): left stem x=254..330, shared center stem x=472..548 -->
      <rect x="254" y="396" width="76" height="360" rx="38" fill="url(#creamGradA)"/>
      <rect x="292" y="540" width="220" height="72" rx="36" fill="url(#creamGradA)"/>

      <!-- Letter R (Warm Terracotta) seamlessly joined to center spine -->
      <!-- R diagonal leg drawn behind bowl/lens for clean overlap -->
      <path d="M 634 610 L 748 726"
            fill="none" stroke="url(#terraGradA)" stroke-width="76" stroke-linecap="round"/>
      <!-- R bowl outer shape with generous even bezel around lens -->
      <path d="M 514 396 L 650 396 C 742 396 798 448 798 518 C 798 588 742 640 650 640 L 514 640 Z"
            fill="url(#terraGradA)"/>

      <!-- Shared center pillar on top so H reads razor-sharp over R join -->
      <rect x="472" y="396" width="76" height="360" rx="38" fill="url(#creamGradA)"/>

      <!-- Camera Lens Aperture centered cleanly inside the R bowl -->
      <g filter="url(#lensGlowA)">
        <circle cx="654" cy="518" r="72" fill="url(#lensGlassA)"/>
        <circle cx="654" cy="518" r="68" fill="none" stroke="#FFD9C2" stroke-opacity="0.30" stroke-width="4"/>
        <circle cx="654" cy="518" r="44" fill="none" stroke="#F49A6E" stroke-opacity="0.48" stroke-width="5"/>
        <circle cx="654" cy="518" r="26" fill="url(#amberCoreA)"/>
        <ellipse cx="637" cy="496" rx="13" ry="7.5" transform="rotate(-32 637 496)" fill="#FFFFFF" opacity="0.64"/>
        <circle cx="673" cy="538" r="4.5" fill="#FFE8C2" opacity="0.58"/>
      </g>
    </g>{dev_layer}

    <!-- Inner Glass Bevel Rim -->
    <path d="{SQ_INNER}" fill="none" stroke="url(#rimGradA)" stroke-width="8"/>
  </g>
</svg>
'''


def build_favicon_svg() -> str:
    """Crisp full-bleed squircle favicon (128x128 viewBox, tight 6..122 padding, no shadow filters)."""
    # Map 824x824 inner squircle (100..924) cleanly into 116x116 (6..122):
    # scale = 116 / 824 = 0.1407767, tx = 6 - 100 * scale = -8.0777
    scale = 116.0 / 824.0
    tx = 6.0 - 100.0 * scale
    return f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 128 128" width="128" height="128">
  <defs>
    <clipPath id="favSqClip">
      <path d="{SQ_FAVICON}"/>
    </clipPath>
    <linearGradient id="favBg" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#2D2724"/>
      <stop offset="52%" stop-color="#1E1B19"/>
      <stop offset="100%" stop-color="#131110"/>
    </linearGradient>
    <radialGradient id="favHalo" cx="52%" cy="46%" r="54%">
      <stop offset="0%" stop-color="#E87A4F" stop-opacity="0.24"/>
      <stop offset="58%" stop-color="#C96442" stop-opacity="0.06"/>
      <stop offset="100%" stop-color="#131110" stop-opacity="0"/>
    </radialGradient>
    <linearGradient id="favRim" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#FFFFFF" stop-opacity="0.24"/>
      <stop offset="35%" stop-color="#FFFFFF" stop-opacity="0.05"/>
      <stop offset="100%" stop-color="#000000" stop-opacity="0.35"/>
    </linearGradient>
    <linearGradient id="favCream" x1="0" y1="0" x2="0.2" y2="1">
      <stop offset="0%" stop-color="#FFFDF9"/>
      <stop offset="55%" stop-color="#F5EFE6"/>
      <stop offset="100%" stop-color="#DFD5C7"/>
    </linearGradient>
    <linearGradient id="favTerra" x1="0" y1="0" x2="0.3" y2="1">
      <stop offset="0%" stop-color="#F48A5E"/>
      <stop offset="48%" stop-color="#DA683F"/>
      <stop offset="100%" stop-color="#B54925"/>
    </linearGradient>
    <linearGradient id="favRoof" x1="0" y1="0" x2="1" y2="0.8">
      <stop offset="0%" stop-color="#F6A274"/>
      <stop offset="50%" stop-color="#DF6D43"/>
      <stop offset="100%" stop-color="#BD4F29"/>
    </linearGradient>
    <radialGradient id="favLensGlass" cx="38%" cy="34%" r="68%">
      <stop offset="0%" stop-color="#3F3834"/>
      <stop offset="45%" stop-color="#1A1716"/>
      <stop offset="100%" stop-color="#0B0A09"/>
    </radialGradient>
    <radialGradient id="favAmberCore" cx="42%" cy="38%" r="60%">
      <stop offset="0%" stop-color="#FFE29E"/>
      <stop offset="48%" stop-color="#F29549"/>
      <stop offset="100%" stop-color="#C25128"/>
    </radialGradient>
  </defs>

  <path d="{SQ_FAVICON}" fill="url(#favBg)"/>
  <g clip-path="url(#favSqClip)">
    <path d="{SQ_FAVICON}" fill="url(#favHalo)"/>
    <g transform="translate({tx:.4f} {tx:.4f}) scale({scale:.6f})">
      <path d="M 244 358 L 512 198 L 780 358"
            fill="none" stroke="url(#favRoof)" stroke-width="50"
            stroke-linecap="round" stroke-linejoin="round"/>
      <rect x="254" y="396" width="76" height="360" rx="38" fill="url(#favCream)"/>
      <rect x="292" y="540" width="220" height="72" rx="36" fill="url(#favCream)"/>
      <path d="M 634 610 L 748 726"
            fill="none" stroke="url(#favTerra)" stroke-width="76" stroke-linecap="round"/>
      <path d="M 514 396 L 650 396 C 742 396 798 448 798 518 C 798 588 742 640 650 640 L 514 640 Z"
            fill="url(#favTerra)"/>
      <rect x="472" y="396" width="76" height="360" rx="38" fill="url(#favCream)"/>
      <circle cx="654" cy="518" r="72" fill="url(#favLensGlass)"/>
      <circle cx="654" cy="518" r="46" fill="none" stroke="#F49A6E" stroke-opacity="0.52" stroke-width="6"/>
      <circle cx="654" cy="518" r="28" fill="url(#favAmberCore)"/>
      <ellipse cx="637" cy="496" rx="14" ry="8" transform="rotate(-32 637 496)" fill="#FFFFFF" opacity="0.68"/>
    </g>
    <path d="{SQ_FAVICON_INNER}" fill="none" stroke="url(#favRim)" stroke-width="1.5"/>
  </g>
</svg>
'''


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
        iconset_dir = Path(tmpdir) / "HomeRoll.iconset"
        iconset_dir.mkdir()
        for filename, px in ICONSET_SPECS:
            img = master if px == 1024 else master.resize((px, px), Image.Resampling.LANCZOS)
            img.save(iconset_dir / filename, format="PNG")
        subprocess.run(
            [ICONUTIL_BIN, "-c", "icns", str(iconset_dir), "-o", str(icns_path)],
            check=True,
        )


def main() -> None:
    print("Generating Release icon set ->", ICONS_DIR)
    build_icon_bundle(ICONS_DIR, build_scheme_a_svg(dev_badge=False))

    print("Generating Dev icon set     ->", DEV_ICONS_DIR)
    build_icon_bundle(DEV_ICONS_DIR, build_scheme_a_svg(dev_badge=True))

    FAVICON_PATH.parent.mkdir(parents=True, exist_ok=True)
    FAVICON_PATH.write_text(build_favicon_svg(), encoding="utf-8")
    print("Generated web favicon       ->", FAVICON_PATH)


if __name__ == "__main__":
    main()
