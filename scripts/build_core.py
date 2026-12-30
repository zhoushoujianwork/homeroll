"""Build Core with optional, explicitly distributable Google Desktop client metadata."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

CORE = Path(__file__).resolve().parents[1] / "core"
SOURCE = CORE / "internal/connector/google_desktop_default.go"


def installed_config(raw):
    # Only the two installed-app fields belong in a distributable binary.
    # Never copy endpoints, a web secret, user grants or other JSON fields.
    try:
        if len(raw) > 65536:
            raise ValueError
        client = json.loads(raw)["installed"]
        pair = {k: client[k].strip() for k in ("client_id", "client_secret")}
        if not all(pair.values()) or not pair["client_id"].endswith(".apps.googleusercontent.com"):
            raise ValueError
        if any(not v.isascii() or not v.isprintable() for v in pair.values()):
            raise ValueError
    except (ValueError, KeyError, TypeError, AttributeError, RecursionError):
        raise SystemExit("Expected Google OAuth Desktop client JSON (installed)") from None
    return json.dumps({"installed": pair}, separators=(",", ":"))


def build(args):
    env = os.environ.copy()
    raw = env.pop("ROLLMORI_BUNDLE_GOOGLE_DESKTOP_JSON", "")
    path = env.pop("ROLLMORI_BUNDLE_GOOGLE_DESKTOP_FILE", "")
    if path:
        if raw:
            raise SystemExit("Specify only one bundled Google Desktop client")
        try:
            with open(path, "rb") as f:
                raw = f.read(65537)
        except OSError:
            raise SystemExit("Cannot read Google Desktop client file") from None
    cmd = ["go", "build"]
    if path or raw:
        client = installed_config(raw)
        # Go records ldflags in build information. Keep the pair out of
        # arguments and the checkout, using a private transient source overlay.
        with tempfile.TemporaryDirectory(prefix="rollmori-build-") as tmp:
            generated = Path(tmp) / SOURCE.name
            generated.write_text("package connector\n\nvar bundledGoogleDesktopClient = "
                                 + json.dumps(client) + "\n", encoding="utf8")
            overlay = Path(tmp) / "overlay.json"
            overlay.write_text(json.dumps({"Replace": {str(SOURCE): str(generated)}}))
            return subprocess.call(cmd + ["-overlay", str(overlay)] + args, cwd=CORE, env=env)
    return subprocess.call(cmd + args, cwd=CORE, env=env)


if __name__ == "__main__":
    sys.exit(build(sys.argv[1:]))
