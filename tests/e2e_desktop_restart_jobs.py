#!/usr/bin/env python3
"""Verify a signed desktop quits and reconnects without killing its background work."""

import os
from pathlib import Path
import plistlib
import subprocess
import sys
import tempfile
import time
import uuid

from e2e_functional import make_scene_png
from test_updater_upgrade import (
    find_macos_signing_identity,
    http_json,
    pick_free_port,
    prepare_signed_bundle,
    read_bundle_version_info,
    terminate_bundle_processes,
    wait_core_healthy,
    wait_ui_version,
)

DEV_APP = Path(os.environ.get("HOMEROLL_VERIFY_APP", "/Applications/HomeRoll Dev.app"))
CORE = Path(__file__).resolve().parents[1] / "core/bin/homeroll-core"

# Mark PhotoKit-independent helpers executable and run them with this suite's
# interpreter. Each gate makes quitting at a particular progress point repeatable.
INDEX_HELPER = """import json, os, pathlib, sys, time
images = 0
for line in sys.stdin:
    request = json.loads(line)
    response = {"ready": True}
    if request["op"] == "image":
        images += 1
        gate = pathlib.Path(os.environ["HR_TEST_INDEX_GATE"])
        deadline = time.monotonic() + 25
        while images > 1 and not gate.exists() and time.monotonic() < deadline:
            time.sleep(.05)
        response["vector"] = [1.0] + [0.0] * 767
    print(json.dumps(response), flush=True)
"""

REVIEW_HELPER = """import json, os, pathlib, sys, time
items = json.load(sys.stdin)
gate = pathlib.Path(os.environ["HR_TEST_REVIEW_GATE"])
deadline = time.monotonic() + 25
while not gate.exists() and time.monotonic() < deadline:
    time.sleep(.05)
print(json.dumps([{"asset_id": item["asset_id"], "face_count": 2} for item in items]))
"""


def wait_for(call, predicate, label, timeout=20):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        last = call()
        if predicate(last):
            return last
        time.sleep(0.1)
    raise AssertionError(f"{label}: {last!r}")


def listener_pid(port, binary):
    output = subprocess.run(
        ["/usr/sbin/lsof", "-ti", f"TCP:{port}", "-sTCP:LISTEN"],
        capture_output=True, text=True,
    )
    pids = output.stdout.split()
    if not pids:
        return None
    assert len(pids) == 1, pids
    pid = int(pids[0])
    proc = subprocess.run(
        ["/bin/ps", "-ww", "-p", str(pid), "-o", "command="],
        capture_output=True, text=True,
    )
    command = proc.stdout.strip()
    assert command.startswith(f"{binary} serve --addr 127.0.0.1:{port}"), command
    return pid


def write_helper(path, body):
    path.write_text(f"#!{sys.executable}\n" + body)
    path.chmod(0o700)


def exercise(tmp, version, build, identity, bundle_id):
    from quiet_fixture import isolated_env

    app = tmp / "HomeRoll Restart Test.app"
    prepare_signed_bundle(
        DEV_APP, app, bundle_id=bundle_id, version=version, build=build,
        channel="dev", sign_identity=identity,
    )
    plist = plistlib.loads((app / "Contents/Info.plist").read_bytes())
    executable = app / "Contents/MacOS" / plist["CFBundleExecutable"]
    port = pick_free_port()
    base = f"http://127.0.0.1:{port}"
    review_gate, index_gate = tmp / "review-go", tmp / "index-go"
    review_helper, index_helper = tmp / "vision-helper", tmp / "index-helper"
    write_helper(review_helper, REVIEW_HELPER)
    write_helper(index_helper, INDEX_HELPER)
    env = dict(
        os.environ,
        HOMEROLL_CORE_URL=base,
        HOMEROLL_CHANNEL="dev",
        HOMEROLL_VERIFY_QUIT_FILE=str(tmp / "quit-request"),
        HOMEROLL_CORE_BIN=str(CORE),
        HOMEROLL_DB=str(tmp / "ledger.db"),
        HOMEROLL_MCP_SOCKET=str(tmp / "bridge.sock"),
        HOMEROLL_UPDATE_FEED_URL="http://127.0.0.1:1/unused",
        HOMEROLL_VISION_HELPER=str(review_helper),
        HOMEROLL_PHOTO_INDEX_HELPER=str(index_helper),
        HR_TEST_REVIEW_GATE=str(review_gate),
        HR_TEST_INDEX_GATE=str(index_gate),
    )

    env = isolated_env(env, app)

    def launch():
        return subprocess.Popen(
            [executable], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )

    def get(path):
        code, body = http_json(base, "GET", f"/api/{path}")
        assert code == 200, (path, code, body)
        return body

    def post(path, data, expected=200):
        code, body = http_json(base, "POST", f"/api/{path}", data)
        assert code == expected, (path, code, body)
        return body

    def task(kind):
        return get(f"ai/photo-tasks/{kind}")

    source = tmp / "photos"
    for number in range(4):
        make_scene_png(source / f"photo-{number}.png", 48, tint=number)

    initial = relaunched = None
    core_proc = subprocess.Popen(
        [CORE, "serve", "--addr", f"127.0.0.1:{port}"], env=env,
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    try:
        wait_core_healthy(base)
        before_pid = listener_pid(port, CORE)
        if before_pid != core_proc.pid or not (tmp / "bridge.sock").is_socket():
            raise RuntimeError("Restart fixture failed to bind its own endpoints")
        initial = launch()
        wait_ui_version(base, version, build, sock_path=env["HOMEROLL_MCP_SOCKET"], bundle_id=bundle_id)

        scan = post("jobs/scan/local", {"source_name": "Restart fixture", "path": str(source)}, 202)

        def scan_state():
            return next(job for job in get("jobs")["jobs"] if job["id"] == scan["id"])

        finished_scan = wait_for(scan_state, lambda job: job["status"] == "completed", "source scan")
        assert finished_scan["media_indexed"] == 4, finished_scan

        plan = post("ai/discovery/preview", {"limit": 4})
        assert plan["total"] == 4, plan
        index = post("ai/discovery/build?background=1", {
            "preview_id": plan["preview_id"], "confirm": True,
        }, 202)
        review = post("ai/photo-review?background=1", {"limit": 4}, 202)
        assert review["status"] == "running", review

        def has_index_progress(task_snapshot):
            return task_snapshot["status"] == "running" and any(
                event.get("indexed", 0) == 1 for event in task_snapshot["events"]
            )
        partial = wait_for(lambda: task("index"), has_index_progress, "one photo indexed before quit")

        Path(env["HOMEROLL_VERIFY_QUIT_FILE"]).touch(exist_ok=False)
        initial.wait(timeout=12)
        wait_for(lambda: get("ui/state"), lambda ui: ui.get("connected_ui") == 0, "Desk window closed")
        assert listener_pid(port, CORE) == before_pid
        assert task("index") == partial

        review_gate.touch()
        completed_review = wait_for(
            lambda: task("review"), lambda job: job["status"] == "completed", "review completed while Desk was closed",
        )
        assert completed_review["id"] == review["id"]
        assert sum(event.get("stage") == "item" for event in completed_review["events"]) == 4

        relaunched = launch()
        wait_ui_version(base, version, build, sock_path=env["HOMEROLL_MCP_SOCKET"], bundle_id=bundle_id)
        assert listener_pid(port, CORE) == before_pid
        assert task("index") == partial
        assert task("review") == completed_review
        assert scan_state() == finished_scan

        index_gate.touch()
        completed_index = wait_for(
            lambda: task("index"), lambda job: job["status"] == "completed", "index completed after Desk reopened",
        )
        assert completed_index["id"] == index["id"]
        done = completed_index["events"][-1]
        assert done.get("stage") == "done" and done.get("indexed") == 4, done
        print("Desk restart verified: same Core PID, scan history, review completed while closed, index 1/4 → 4/4.")
    finally:
        try:
            review_gate.touch()
            index_gate.touch()
            terminate_bundle_processes(app)
            for proc in [initial, relaunched]:
                if proc is not None:
                    proc.wait(timeout=8)
        finally:
            core_proc.terminate()
            try:
                core_proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                core_proc.kill()
                core_proc.wait(timeout=5)


if __name__ == "__main__":
    if sys.platform != "darwin":
        raise SystemExit("This check requires the signed macOS HomeRoll Dev app")
    version, build, _, _ = read_bundle_version_info(DEV_APP)
    identity = find_macos_signing_identity() or "-"
    from quiet_fixture import QuietGuard
    bundle_id = f"com.homeroll.app.dev.verify.{uuid.uuid4().hex}"
    with QuietGuard(bundle_id) as guard, tempfile.TemporaryDirectory(prefix="hr-restart-", dir="/tmp") as directory:
        exercise(Path(directory), version, build, identity, bundle_id)
    print("Hidden desktop verification:", guard.report)
