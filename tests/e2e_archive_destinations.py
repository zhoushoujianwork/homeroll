#!/usr/bin/env python3
"""Exercise archive destinations and family metadata using only a temporary Core and loopback S3."""

from __future__ import annotations

import base64
import hashlib
import json
import os
import subprocess
import tempfile
import threading
import time
from contextlib import contextmanager
from functools import partial
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from urllib.parse import parse_qs, unquote, urlsplit
from xml.sax.saxutils import escape

from e2e_functional import http_json, make_scene_png, pick_free_port

CREDENTIALS = {"access_key_id": "fixture-access-91e2", "secret_access_key": "fixture-secret-67c4"}
BUCKET = "archive-fixture"


class Bucket(HTTPServer):
    def __init__(self):
        super().__init__(("127.0.0.1", 0), S3Handler)
        self.objects: dict[str, bytes] = {}
        self.metadata: dict[str, dict] = {}
        self.puts: list[str] = []
        self.fail_after: int | None = None

    def media(self, prefix):
        return sorted(v for k, v in self.objects.items() if k.startswith(prefix + "/homeroll-archive/"))


class S3Handler(BaseHTTPRequestHandler):
    server: Bucket

    def log_message(self, *args):
        pass

    def reply(self, status, data=b"", headers=None):
        self.send_response(status)
        self.send_header("Content-Length", str(len(data)))
        for name, value in (headers or {}).items():
            self.send_header(name, value)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(data)

    def handle_object(self):
        url = urlsplit(self.path)
        bucket, _, key = unquote(url.path).lstrip("/").partition("/")
        if bucket != BUCKET or CREDENTIALS["access_key_id"] not in self.headers.get("Authorization", ""):
            return self.reply(403)
        store = self.server
        if self.command == "PUT":
            body = self.rfile.read(int(self.headers["Content-Length"]))
            store.puts.append(key)
            if self.headers.get("If-None-Match") == "*" and key in store.objects:
                return self.reply(412)
            if store.fail_after is not None and len(store.objects) >= store.fail_after:
                # A provider may include an account identifier in an error.
                return self.reply(503, b"temporary outage for " + CREDENTIALS["access_key_id"].encode())
            meta = {k: v for k, v in self.headers.items() if k.lower().startswith("x-amz-meta-")}
            meta["ETag"] = '"' + hashlib.md5(body, usedforsecurity=False).hexdigest() + '"'
            meta["x-amz-checksum-sha256"] = base64.b64encode(hashlib.sha256(body).digest()).decode()
            store.objects[key] = body
            store.metadata[key] = meta
            return self.reply(200, headers=meta)
        query = parse_qs(url.query)
        if "list-type" in query:
            prefix = query.get("prefix", [""])[0]
            items = "".join(
                f"<Contents><Key>{escape(k)}</Key><Size>{len(v)}</Size></Contents>"
                for k, v in store.objects.items() if k.startswith(prefix)
            )
            return self.reply(200, f"<ListBucketResult>{items}</ListBucketResult>".encode())
        if key not in store.objects:
            return self.reply(404)
        self.reply(200, store.objects[key], store.metadata[key])

    do_HEAD = do_GET = do_PUT = handle_object


@contextmanager
def isolated_core(tmp: Path):
    binary = Path(__file__).resolve().parents[1] / "core/bin/homeroll-core"
    address = f"127.0.0.1:{pick_free_port()}"
    base = "http://" + address
    args = [binary, "serve", "--db", tmp / "ledger.db", "--addr", address, "--mcp-socket", tmp / "bridge.sock"]
    env = dict(os.environ, HOME=str(tmp), HOMEROLL_MOBILE_DISABLE_LAN="1", HOMEROLL_MOBILE_ADDR="off")
    with subprocess.Popen(args, cwd=tmp, env=env) as proc:
        try:
            for _ in range(100):
                if proc.poll() is not None:
                    raise RuntimeError("isolated Core exited during startup")
                try:
                    if http_json(base, "GET", "/health")[0] == 200:
                        break
                except OSError:
                    time.sleep(0.05)
            else:
                raise RuntimeError("isolated Core did not become ready")
            yield base
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()


def assert_private(raw: bytes):
    assert all(v.encode() not in raw for v in CREDENTIALS.values()), "credential leaked"


def checked_api(base, path, payload=None, expected=200):
    code, res = http_json(base, "POST" if payload is not None else "GET", "/api/" + path, payload)
    assert_private(json.dumps(res).encode())
    assert code == expected, (path, code, res)
    return res


def run_archive(api, plan, expected="completed"):
    trial = plan.get("trial", False)
    payload = {"preview_id": plan["preview_id"], "confirm": True}
    if trial:
        payload["trial"] = True
    if any(p["target_kind"] == "s3-oss" for p in plan["plans"]):
        payload.update(CREDENTIALS)
    started = api("jobs/archive", payload, 202)
    assert started["kind"] == "archive_align" and started.get("archive_trial", False) is trial, started
    for _ in range(300):
        jobs = api("jobs")["jobs"]
        job = next(j for j in jobs if j["id"] == started["id"])
        assert job.get("archive_trial", False) is trial, job
        if job["status"] != "running":
            assert job["status"] == expected, job
            return job
        time.sleep(0.05)
    raise RuntimeError("archive job timed out")


def exercise(tmp: Path, base: str, store: Bucket):
    api = partial(checked_api, base)

    def configure(kind, directory, prefix):
        cloud = {"endpoint": f"http://127.0.0.1:{store.server_port}", "region": "us-east-1",
                 "bucket": BUCKET, "prefix": prefix, "path_style": True}
        api("archive/config", {
            "target_kind": kind, "target_location": str(directory), "cloud": cloud,
            "screenshot_mode": "original", "burst_mode": "all", "keep_one_source": True,
        })
        cfg = api("archive/config")
        assert cfg["target_kind"] == kind and cfg["cloud"] == cloud, cfg
        return cfg

    def counts():
        cfg = api("archive/config")
        return tuple(cfg[k + "_archived_count"] for k in ("local", "cloud", "both"))

    def preview():
        cfg = api("archive/config")
        before = list(store.puts)
        result = api("archive/preview", {"config": cfg})
        assert store.puts == before, "preview uploaded to S3"
        expected = ["local", "s3-oss"] if cfg["target_kind"] == "both" else [cfg["target_kind"]]
        assert [p["target_kind"] for p in result["plans"]] == expected, result
        return result

    def apply(plan, expected="completed"):
        job = run_archive(api, plan, expected)
        return {t["target_kind"]: t["status"] for t in job["archive_targets"]}

    def files(directory):
        return sorted(p.read_bytes() for p in directory.rglob("*") if p.is_file())

    source, local, dual = tmp / "source", tmp / "local", tmp / "dual"
    make_scene_png(source / "IMG_20250110_100000.png", 80)
    make_scene_png(source / "IMG_20250220_100000 旅行.png", 90, tint=1)
    originals = files(source)
    assert api("scan/local", {"source_name": "Fixture", "kind": "local", "path": str(source)})["new_assets"] == 2

    configure("local", local, "unused")
    plan = preview()
    assert not files(local)
    cfg = api("archive/config")
    api("archive/config", {"target_location": str(tmp / "other")})
    api("archive/preview", {"config": cfg}, 409)
    api("jobs/archive", {"preview_id": plan["preview_id"], "confirm": True}, 409)
    assert not files(local) and not files(tmp / "other")
    configure("local", local, "unused")
    plan = preview()
    assert apply(plan) == {"local": "completed"}
    api("jobs/archive", {"preview_id": plan["preview_id"], "confirm": True}, 409)
    assert files(local) == originals and not store.puts and counts() == (2, 0, 0)

    configure("s3-oss", tmp / "inactive", "cloud")
    plan = preview()
    api("jobs/archive", {"preview_id": plan["preview_id"], "confirm": True}, 400)
    assert not store.puts
    assert apply(plan) == {"s3-oss": "completed"}
    assert not files(tmp / "inactive") and store.media("cloud") == originals
    assert counts() == (0, 2, 0)

    cfg = configure("both", dual, "shared")
    plan = preview()
    before = list(store.puts)
    api("jobs/archive", {"preview_id": plan["preview_id"], "confirm": False, **CREDENTIALS}, 400)
    assert not files(dual) and store.puts == before

    # Stop accepting uploads after one success. The local side must remain usable.
    store.fail_after = len(store.objects) + 1
    assert apply(plan, "failed") == {"local": "completed", "s3-oss": "failed"}
    assert files(dual) == originals and len(store.media("shared")) == 1
    assert counts() == (2, 1, 1)
    assert api("summary")["archived_assets_count"] == 1
    assert not api("archive/config").get("last_aligned_at")
    mtimes = {p: p.stat().st_mtime_ns for p in dual.rglob("*") if p.is_file()}
    store.fail_after = None
    before = len(store.puts)
    retry = preview()
    assert [p.get("already_archived_count", 0) for p in retry["plans"]] == [2, 1]
    assert apply(retry) == {"local": "completed", "s3-oss": "completed"}
    assert counts() == (2, 2, 2) and len(store.puts) == before + 1
    assert all(p.stat().st_mtime_ns == m for p, m in mtimes.items())
    assert files(dual) == store.media("shared") == originals
    assert api("summary")["archived_assets_count"] == 2
    assert api("archive/config")["last_plan_id"] == retry["preview_id"]
    assert not preview()["preview_id"]

    # The same cloud connection carries a separate JSON ledger, never another media copy.
    previous = dict(store.objects)
    sync = {**cfg["cloud"], **CREDENTIALS, "use_archive_cloud": True, "device_name": "qa", "action": "both"}
    # Do not silently send a family snapshot to a destination edited in another window.
    before = list(store.puts)
    status, error = http_json(base, "POST", "/api/sync/cloud", {**sync, "prefix": "old-connection"})
    assert_private(json.dumps(error).encode())
    assert 400 <= status < 500 and store.puts == before, (status, error)
    result = api("sync/cloud", sync)
    key = "shared/homeroll-sync/devices/qa.json"
    assert result["pushed_key"] == key and store.objects.keys() - previous.keys() == {key}
    assert all(store.objects[k] == data for k, data in previous.items())
    snapshot = store.objects[key]
    assert_private(snapshot)
    assert len(json.loads(snapshot)["assets"]) == 2
    assert all(base64.b64encode(data) not in snapshot for data in originals)
    assert files(source) == originals
    for db in tmp.glob("ledger.db*"):
        assert_private(db.read_bytes())


def exercise_local_trial(tmp: Path, base: str, store: Bucket):
    api = partial(checked_api, base)
    source, local = tmp / "source", tmp / "archive"
    before = list(store.puts)
    for i in range(12):
        prefix = "Screenshot" if i % 3 == 0 else "IMG"
        make_scene_png(source / f"{prefix}_202503{i + 1:02}_100000.png", 80, tint=i)
    video = source / "VID_20250401_100000.mp4"
    video.write_bytes(b"fixture video")
    originals = {p: p.read_bytes() for p in source.iterdir()}
    assert api("scan/local", {"path": str(source), "source_name": "Trial"})["new_assets"] == 13

    cloud = {"endpoint": f"http://127.0.0.1:{store.server_port}", "region": "us-east-1",
             "bucket": BUCKET, "prefix": "unused-trial", "path_style": True}
    for kind in ("both", "s3-oss"):
        cfg = api("archive/config", {"target_kind": kind, "target_location": str(local), "cloud": cloud})
        api("archive/preview", {"config": cfg, "trial": True}, 400)
    cfg = api("archive/config", {"target_kind": "local", "screenshot_mode": "compress", "burst_mode": "all"})

    trial = api("archive/preview", {"config": cfg, "trial": True})
    plan, = trial["plans"]
    assert trial["trial"] and trial["preview_id"] and plan["target_kind"] == "local", trial
    assert plan["total_items"] == len(plan["items"]) == 10, plan
    assert plan["copy_count"] + plan["compress_count"] == 10 and plan["compress_count"] > 0, plan
    selected = {Path(item["source_uri"]) for item in plan["items"]}
    assert len(selected) == 10 and selected <= originals.keys() - {video}, selected
    request = {"preview_id": trial["preview_id"], "trial": True, "confirm": True}
    api("jobs/archive", {**request, "confirm": False}, 400)
    api("jobs/archive", {"preview_id": trial["preview_id"], "confirm": True}, 409)
    assert not local.exists() and not api("jobs")["jobs"]

    done = run_archive(api, trial)
    assert done["total_items"] == done["processed_items"] == 10, done
    assert done["copied_count"] + done["compressed_count"] == 10, done
    assert done["archive_targets"][0]["status"] == "completed", done
    api("jobs/archive", request, 409)
    cfg = api("archive/config")
    assert cfg["local_archived_count"] == 10 and not cfg.get("last_aligned_at") and not cfg.get("last_plan_id"), cfg
    assert api("summary")["archived_assets_count"] == 10
    trial_files = {}
    for item in plan["items"]:
        path = local / item["target_rel_path"]
        data = path.read_bytes()
        if item["action"] == "archive_compress":
            assert path.suffix == ".jpg" and data.startswith(b"\xff\xd8"), path
        else:
            assert data == originals[Path(item["source_uri"])], path
        trial_files[path] = path.stat().st_mtime_ns
    assert len(trial_files) == 10 and sum(p.is_file() for p in local.rglob("*")) == 10

    # Subsequent previews skip the ten indexed files. Full confirmation must
    # never be accepted with a trial flag, or vice versa.
    remaining, = api("archive/preview", {"config": cfg, "trial": True})["plans"]
    assert {Path(i["source_uri"]) for i in remaining["items"]} == originals.keys() - selected - {video}
    full = api("archive/preview", {"config": cfg})
    assert not full.get("trial") and full["plans"][0]["already_archived_count"] == 10
    api("jobs/archive", {**request, "preview_id": full["preview_id"]}, 409)
    done = run_archive(api, full)
    assert done["copied_count"] + done.get("compressed_count", 0) == 3 and done["skipped_archived"] == 10, done
    assert all(path.stat().st_mtime_ns == mtime for path, mtime in trial_files.items())
    assert {p: p.read_bytes() for p in source.iterdir()} == originals
    cfg = api("archive/config")
    assert cfg["local_archived_count"] == 13 and cfg["last_plan_id"] == full["preview_id"], cfg
    assert not api("archive/preview", {"config": cfg, "trial": True})["preview_id"]

    # Use sparse files only for preview. The two smaller images fit individually
    # but exceed the combined budget even if their JPEG estimates would fit.
    big = tmp / "large"
    for i, size in enumerate((51, 51, 101)):
        path = big / f"Screenshot_2025050{i + 1}_100000.png"
        make_scene_png(path, 90, tint=i)
        with path.open("r+b") as f:
            f.truncate(size * 1024 * 1024)
    assert api("scan/local", {"path": str(big), "source_name": "Large"})["new_assets"] == 3
    bounded, = api("archive/preview", {"config": api("archive/config"), "trial": True})["plans"]
    assert bounded["total_items"] == 1 and bounded["items"][0]["size_bytes"] == 51 * 1024 * 1024, bounded
    assert store.puts == before


if __name__ == "__main__":
    os.environ["no_proxy"] = "127.0.0.1,localhost"
    with tempfile.TemporaryDirectory(prefix="hr-archive-") as root, Bucket() as bucket:
        thread = threading.Thread(target=bucket.serve_forever, daemon=True)
        thread.start()
        try:
            with isolated_core(Path(root)) as url:
                exercise(Path(root), url, bucket)
            with tempfile.TemporaryDirectory(prefix="hr-trial-") as trial_root:
                with isolated_core(Path(trial_root)) as url:
                    exercise_local_trial(Path(trial_root), url, bucket)
        finally:
            bucket.shutdown()
            thread.join()
    print("PASS local, cloud, dual, partial retry, confirmation, credential isolation, shared family ledger")
    print("PASS local trial limits, preview scope, source integrity, indexed resume and full alignment")
