#!/usr/bin/env python3
"""Prepare HomeRoll official website media into site/assets.

Generates optimized WebP UI screenshots (EN + ZH, 1600px wide), web-compressed
story MP4s + WebVTT subtitles + WebP posters, favicons, and 1200x630 OG cards.
Usage: /usr/bin/python3 site/prep_media.py
"""
import shutil
import subprocess
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont

SITE = Path(__file__).resolve().parent
ASSETS = SITE / "assets"
LOCAL_VIDEO_OUT = Path.home() / "Movies/HomeRoll-Media/tour-01"
SHOTS_IN = Path("/Users/mikas/.gemini/antigravity-cli/brain/5338eba9-b636-4a95-bebb-3b4cbf8d20a7/scratch/homeroll-ep01/site-assets")
VIDEO_IN = Path("/Volumes/1TB/github/app-growth-ops/projects/homeroll/outputs/channels/tour-01")
ICON_IN = Path("/Volumes/1TB/github/homeroll/desktop/src-tauri/icons/icon.png")
FONT_BOLD = Path.home() / ".cache/commit-trail-video/fonts/NotoSansSC-Black.ttf"
FONT_MED = Path.home() / ".cache/commit-trail-video/fonts/NotoSansSC-Medium.ttf"

SHOTS = {
    "library": "timeline",
    "sources": "sources",
    "provenance": "provenance",
    "dedupe": "dedupe",
    "archive-flow": "archive-flow",
    "archive": "trial-done",
    "family": "family",
    "ai": "ai",
}


def screens():
    out = ASSETS / "screens"
    out.mkdir(parents=True, exist_ok=True)
    for lang in ("en", "zh"):
        for name, cap in SHOTS.items():
            src = SHOTS_IN / f"screen-{cap}-{lang}.png"
            im = Image.open(src).convert("RGB")
            w = 1600
            im = im.resize((w, round(im.height * w / im.width)), Image.LANCZOS)
            im.save(out / f"{name}-{lang}.webp", "WEBP", quality=82, method=6)
            print("screen", name, lang, im.size)


def videos():
    # Keep video binaries strictly outside the source repository (local ~/Movies/HomeRoll-Media)
    out = LOCAL_VIDEO_OUT
    out.mkdir(parents=True, exist_ok=True)
    for lang in ("en", "zh"):
        src = VIDEO_IN / f"tour-01-{lang}.mp4"
        dst = out / f"story-{lang}.mp4"
        subprocess.run([
            "ffmpeg", "-y", "-loglevel", "error", "-i", str(src),
            "-c:v", "libx264", "-preset", "medium", "-crf", "26", "-pix_fmt", "yuv420p",
            "-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart", str(dst),
        ], check=True)
        subprocess.run([
            "ffmpeg", "-y", "-loglevel", "error", "-i", str(VIDEO_IN / f"tour-01-{lang}.srt"),
            str(out / f"story-{lang}.vtt"),
        ], check=True)
        shutil.copyfile(VIDEO_IN / f"tour-01-{lang}.webp", out / f"poster-{lang}.webp")
        print("video", lang, round(dst.stat().st_size / 1e6, 2), "MB")


def icons():
    ASSETS.mkdir(parents=True, exist_ok=True)
    im = Image.open(ICON_IN).convert("RGBA")
    for size, name in ((512, "icon-512.png"), (180, "apple-touch-icon.png"), (64, "favicon.png")):
        im.resize((size, size), Image.LANCZOS).save(ASSETS / name)
    shutil.copyfile(Path("/Volumes/1TB/github/homeroll/desktop/src-tauri/icons/icon.svg"), ASSETS / "icon.svg")
    print("icons ok")


def og():
    icon = Image.open(ICON_IN).convert("RGBA").resize((136, 136), Image.LANCZOS)
    specs = {
        "en": (
            ["Stop paying three times", "for the same photos."],
            "One unique, local-first family photo library. MIT open source.",
        ),
        "zh": (
            ["同一张家庭照片，", "别再付三份存储费。"],
            "先建唯一照片库，再让 AI 留住美好 · MIT 开源免费",
        ),
    }
    for lang, (lines, sub) in specs.items():
        W, H = 1200, 630
        bg = Image.new("RGB", (W, H), "#1c0c14")
        px = bg.load()
        for y in range(H):
            for x in range(W):
                t = x / W * 0.58 + y / H * 0.42
                px[x, y] = (int(28 + 46 * t), int(12 + 16 * t), int(20 + 30 * t))
        d = ImageDraw.Draw(bg)
        bg.paste(icon, (72, 66), icon)
        f_name = ImageFont.truetype(str(FONT_BOLD), 48)
        f_title = ImageFont.truetype(str(FONT_BOLD), 68 if lang == "zh" else 62)
        f_sub = ImageFont.truetype(str(FONT_MED), 30)
        f_foot = ImageFont.truetype(str(FONT_MED), 25)
        d.text((232, 104), "HomeRoll", font=f_name, fill="#fff1f2")
        y = 252
        for ln in lines:
            d.text((72, y), ln, font=f_title, fill="#ffffff")
            y += 88
        d.text((72, y + 18), sub, font=f_sub, fill="#ffb085")
        d.text((72, 556), "github.com/zhoushoujianwork/homeroll · Free & MIT Open Source", font=f_foot, fill="#e5c2ce")
        bg.save(ASSETS / f"og-{lang}.png", optimize=True)
        print("og", lang)


if __name__ == "__main__":
    screens()
    icons()
    og()
    videos()
