"""Compare full and playback-only verification on a disposable loopback Core."""
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import time

from e2e_archive_destinations import checked_api, isolated_core


def exercise(tmp, base):
    source = tmp / "Camera"
    source.mkdir()
    video = source / "pair.mov"
    subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i",
                    "testsrc2=s=320x180:r=24:d=3", "-c:v", "libx264", str(video)], check=True)
    # Pad with a valid QuickTime free-space atom for deterministic hash work.
    padding = 8 * 1024 * 1024 - video.stat().st_size
    with video.open("ab") as stream:
        stream.write(padding.to_bytes(4, "big") + b"free" + bytes(padding - 8))
    for name in ("second.mov", "third.mov"):
        shutil.copyfile(video, source / name)
    checked_api(base, "scan/local", dict(source_name="Camera", kind="local", path=str(source)))
    assets = checked_api(base, "assets?limit=10")["assets"]
    assert len(assets) == 1
    path = "assets/" + assets[0]["id"] + "/copies"
    values = {"full": [], "live": []}
    for i in range(22):
        for mode in (("full", "live") if i % 2 == 0 else ("live", "full")):
            start = time.perf_counter()
            trace = checked_api(base, path + ("?purpose=live" if mode == "live" else ""))
            ms = (time.perf_counter() - start) * 1000
            assert len(trace["copies"]) == (1 if mode == "live" else 3)
            assert all(c["status"] == "verified" for c in trace["copies"])
            if i >= 2:
                values[mode].append(ms)
    report = {key: dict(p50_ms=round(sorted(xs)[9], 2), p95_ms=round(sorted(xs)[18], 2))
              for key, xs in values.items()}
    print(json.dumps(report))
    assert report["live"]["p50_ms"] <= report["full"]["p50_ms"] * .70, report


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as folder, isolated_core(Path(folder)) as base:
        exercise(Path(folder), base)
