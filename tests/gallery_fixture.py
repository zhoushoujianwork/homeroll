"""Synthetic macOS gallery for isolated Core tests. Requires ffmpeg, Swift and make build-swift."""
from datetime import datetime, timezone
import math
import os
from pathlib import Path
import random
import shutil
import subprocess
from urllib.parse import urlsplit

from PIL import Image, ImageColor, ImageDraw

from e2e_archive_destinations import checked_api

# Use ImageIO and AVFoundation to give two new files the same content identifier.
# Core still has to validate the exported pair via its normal verify-live helper.
LIVE_EXPORT = """
import AVFoundation
import ImageIO
import UniformTypeIdentifiers

let id = UUID().uuidString
let urls = CommandLine.arguments.dropFirst().map { URL(fileURLWithPath:$0) }
let image = CGImageSourceCreateWithURL(urls[0] as CFURL, nil)!
let dest = CGImageDestinationCreateWithURL(urls[2] as CFURL, UTType.jpeg.identifier as CFString, 1, nil)!
CGImageDestinationAddImage(dest, CGImageSourceCreateImageAtIndex(image, 0, nil)!,
                           [kCGImagePropertyMakerAppleDictionary: ["17":id]] as CFDictionary)
guard CGImageDestinationFinalize(dest) else { fatalError("JPEG export failed") }
let movie = AVURLAsset(url: urls[1])
let session = AVAssetExportSession(asset: movie, presetName: AVAssetExportPresetPassthrough)!
let item = AVMutableMetadataItem()
item.identifier = .quickTimeMetadataContentIdentifier
item.dataType = kCMMetadataBaseDataType_UTF8 as String
item.value = id as NSString
session.metadata = [item]
try await session.export(to: urls[3], as: .mov)
"""


def landscape(index, destination):
    """Draw deterministic travel illustrations at camera aspect ratio."""
    rng = random.Random(index)
    sky, glow, mountains, water, shadow = map(ImageColor.getrgb, (
        ("#467db5", "#ffd08e", "#a37389", "#549ab5", "#163350"),
        ("#312956", "#fc9977", "#88416e", "#d96e68", "#291f47"),
        ("#287fa0", "#f8f5cd", "#4e9b97", "#30b7b1", "#0a4353"),
        ("#13173d", "#778ed6", "#485f9b", "#375090", "#0b1632"),
        ("#cc614d", "#ffd182", "#be573b", "#d77948", "#542439"),
    )[index % 5])

    def blend(a, b, t):
        return tuple(round(x + (y-x)*t) for x, y in zip(a, b))

    image = Image.new("RGB", (1200, 800))
    draw = ImageDraw.Draw(image)
    horizon = 496
    for y in range(800):
        color = blend(sky, glow, y/horizon) if y < horizon else blend(water, shadow, (y-horizon)/304)
        draw.line((0, y, 1200, y), color)
    if index % 5 == 3:
        for _ in range(160):
            draw.point((rng.randrange(1200), rng.randrange(360)), "white")
    sun = rng.randint(350, 850)
    height = rng.randint(150, 285)
    draw.ellipse((sun-77, height-77, sun+77, height+77), "#fff5d3")
    for layer in range(5):
        phase = rng.random()*6
        line = []
        for x in range(1201):
            ridge = sum(math.sin(x * 2**i/142 + phase*(i+1)) * 2**(-i*.82) for i in range(8))
            y = 342 + 35*layer + ridge*38 - abs(x-600)*.14
            line.append((x, min(horizon, int(y))))
        draw.polygon([(0, horizon), *line, (1200, horizon)], blend(mountains, shadow, layer/4))
    for _ in range(1900):
        x, y = rng.randrange(1200), rng.randrange(304)
        glint = abs(x-sun) < rng.random()*(54+y*.5)
        color = blend(water, glow if glint else shadow, rng.random() if glint else y/380+rng.random()*.17)
        draw.line((x, horizon+y, x+rng.randrange(5, 36), horizon+y), color, width=2)
    for x in range(0, 1200, 7):
        distance = x if index % 2 else 1200-x
        if distance > 430:
            continue
        base = 810-int((430-distance)*.28)
        tip = base-rng.randint(70, 245)*(430-distance)/430
        draw.polygon([(x-22, base+14), (x, tip), (x+22, base+14)], shadow)
        draw.line((x, base, x, 800), shadow, width=10)
    image.save(destination, quality=95)


def movie(image, output, seconds):
    subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-i", image, "-vf",
                    f"zoompan=z='1+on*0.002':x='iw/2-iw/zoom/2':y='ih/2-ih/zoom/2':d={24*seconds}:s=960x640:fps=24",
                    "-pix_fmt", "yuv420p", "-c:v", "libx264", "-movflags", "+faststart", output],
                   timeout=30, check=True)


def seed_gallery(tmp: Path, base: str):
    url = urlsplit(base)
    if url.hostname != "127.0.0.1" or url.scheme != "http" or url.port in (None, 0, 47891):
        raise ValueError("Expected an isolated loopback Core")
    camera, backup = tmp / "Camera", tmp / "Backup"
    camera.mkdir()
    backup.mkdir()
    names = ("湖畔", "暮色", "海湾", "星轨", "金秋", "远山", "夕照", "夏日", "星夜",
             "红枫", "清晨", "落日", "溪流", "月光", "深秋", "晴空", "余晖", "海岸")
    for i, name in enumerate(names):
        target = camera / (name + ".jpg")
        if i == 1:
            landscape(i, tmp / "still.jpg")
            movie(tmp / "still.jpg", tmp / "motion.mov", 3)
            subprocess.run(["swift", "-", tmp / "still.jpg", tmp / "motion.mov", target, target.with_suffix(".mov")],
                           input=LIVE_EXPORT, text=True, timeout=45, check=True)
        else:
            landscape(i, target)
        if i == 2:
            movie(target, camera / "潮汐.mp4", 12)
        stamp = datetime(2025-i//6, 10 if i % 6 < 3 else 6, 15, 12-i % 6, tzinfo=timezone.utc).timestamp()
        os.utime(target, (stamp, stamp))
        if i == 1:
            os.utime(target.with_suffix(".mov"), (stamp, stamp))
        elif i == 2:
            os.utime(camera / "潮汐.mp4", (stamp+60, stamp+60))
        if i % 4 == 0:
            shutil.copy2(target, backup / target.name)

    for path, source in ((camera, "旅行相机"), (backup, "家庭硬盘")):
        checked_api(base, "scan/local", dict(source_name=source, kind="local", path=str(path)))
    assets = checked_api(base, "assets?collapse_live=1&limit=50")["assets"]
    by_name = {asset["original_name"]: asset for asset in assets}
    if len(assets) != len(names)+1 or not by_name["暮色.jpg"].get("live_video_id"):
        raise RuntimeError("Expected one verified Live Photo. Check HOMEROLL_APPLE_PHOTOS_BIN.")
    if len(by_name["湖畔.jpg"].get("copy_locations", [])) != 2:
        raise RuntimeError("Missing second location of shared gallery sample")
    for name, tags in (("湖畔.jpg", ["收藏", "旅行"]), ("暮色.jpg", ["黄昏"]), ("潮汐.mp4", ["旅行"]),
                       ("星轨.jpg", ["收藏"]), ("金秋.jpg", ["徒步"])):
        checked_api(base, "assets/tags", dict(asset_id=by_name[name]["id"], add=tags, source="user"))
    return {key: by_name[name]["id"] for key, name in
            (("photo", "湖畔.jpg"), ("live", "暮色.jpg"), ("video", "潮汐.mp4"))}
