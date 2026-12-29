"""DeskLoop macOS fixtures. Fail closed before launching an incompatible build."""
import json
import os
from pathlib import Path
import plistlib
import re
import select
import subprocess
import tempfile
from urllib.parse import urlsplit

MARKER = b"HOMEROLL_HIDDEN_FIXTURE_V1"
IDS = re.compile(r"com\.homeroll\.app\.dev\.(verify|upgradetest)\.[\w.-]+")
TMP = Path("/tmp").resolve()


def supports_hidden(app_path):
    try:
        contents = Path(app_path) / "Contents"
        name = plistlib.loads((contents / "Info.plist").read_bytes())["CFBundleExecutable"]
        return MARKER in (contents / "MacOS" / name).read_bytes()
    except (OSError, ValueError, KeyError, plistlib.InvalidFileException):
        return False


def prepare_bundle(app_path):
    app = Path(app_path).resolve()
    if TMP not in app.parent.parents or not supports_hidden(app):
        raise RuntimeError("Hidden verification requires a compatible disposable Dev bundle in /tmp")
    path = app / "Contents/Info.plist"
    info = plistlib.loads(path.read_bytes())
    if not IDS.fullmatch(info["CFBundleIdentifier"]) or info.get("HomeRollChannel") != "dev":
        raise RuntimeError("Refusing to launch a non-fixture bundle")
    info.update(LSUIElement=True, NSQuitAlwaysKeepsWindows=False, NSDisableAutomaticTermination=True)
    path.write_bytes(plistlib.dumps(info))


def isolated_env(env, app_path):
    app = Path(app_path).resolve()
    info = plistlib.loads((app / "Contents/Info.plist").read_bytes())
    url = urlsplit(env["HOMEROLL_CORE_URL"])
    if (not supports_hidden(app) or not IDS.fullmatch(info["CFBundleIdentifier"])
            or info.get("LSUIElement") is not True or TMP not in app.parent.parents
            or url.hostname != "127.0.0.1" or url.scheme != "http" or url.port in (None, 47891, 0)):
        raise RuntimeError("Unsafe fixture or Core address")
    for key in ("HOMEROLL_DB", "HOMEROLL_MCP_SOCKET"):
        if TMP not in Path(env[key]).resolve().parent.parents:
            raise RuntimeError("Expected a temporary ledger and socket")
    profile = app.parent / "profile"
    profile.mkdir(mode=0o700, exist_ok=True)
    return dict(env, HOME=str(profile), CFFIXED_USER_HOME=str(profile),
                HOMEROLL_VERIFY_HIDDEN="1", HOMEROLL_MOBILE_DISABLE_LAN="1",
                HOMEROLL_MOBILE_ADDR="off", NSQuitAlwaysKeepsWindows="NO")


class QuietGuard:
    """Monitor only the test bundle. User-initiated app switching is allowed."""
    def __init__(self, bundle_id):
        if not IDS.fullmatch(bundle_id):
            raise ValueError("Expected an isolated test bundle ID")
        self.bundle_id = bundle_id

    def __enter__(self):
        self.tmp = tempfile.TemporaryDirectory(dir="/tmp", prefix="hr-watch-")
        self.stop = Path(self.tmp.name) / "stop"
        self.proc = subprocess.Popen(["swift", str(Path(__file__).with_name("quiet_guard.swift")),
                                      self.bundle_id, str(self.stop)], stdout=subprocess.PIPE, text=True)
        if not select.select([self.proc.stdout], [], [], 40)[0] or self.proc.stdout.readline().strip() != "ready":
            self.proc.kill()
            self.proc.wait()
            self.tmp.cleanup()
            raise RuntimeError("Window observer unavailable, refusing GUI verification")
        return self

    def __exit__(self, kind, value, traceback):
        self.stop.touch()
        try:
            out, _ = self.proc.communicate(timeout=8)
            self.report = json.loads(out)
        finally:
            if self.proc.poll() is None:
                self.proc.kill()
                self.proc.wait()
            self.tmp.cleanup()
        r = self.report
        if r["errors"] or r["activation"] or r["visible"] or r["remaining"] or (kind is None and not r["observed_processes"]):
            raise RuntimeError(f"Hidden fixture verification failed: {r}")
