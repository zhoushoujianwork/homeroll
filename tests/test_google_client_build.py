"""Exercise the build with a synthetic public desktop client. No account or network."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts/build_core.py"
CONFIG = "ROLLMORI_BUNDLE_GOOGLE_DESKTOP_JSON"
FILE = "ROLLMORI_BUNDLE_GOOGLE_DESKTOP_FILE"


class ClientBuild(unittest.TestCase):
    def test_desktop_only(self):
        secret = "client-build-synthetic-marker-4902"
        ignored = "unrelated-field-should-never-ship"
        client = {"client_id": "synthetic.apps.googleusercontent.com", "client_secret": secret}
        with tempfile.TemporaryDirectory() as tmp:
            binary = Path(tmp) / "core-test"
            cmd = [sys.executable, str(SCRIPT), "-o", str(binary), "./cmd/homeroll-core"]
            env = {k: v for k, v in os.environ.items() if k not in (CONFIG, FILE)}
            for bad in ("not json", json.dumps({"web": client}), json.dumps({"installed": {}})):
                p = subprocess.run(cmd, env={**env, CONFIG: bad}, capture_output=True)
                self.assertNotEqual(p.returncode, 0)
                self.assertNotIn(secret.encode(), p.stdout + p.stderr)
                self.assertFalse(binary.exists())
            path = Path(tmp) / "app.json"
            path.write_text(json.dumps({"installed": {**client, "token_uri": ignored}}))
            p = subprocess.run(cmd, env={**env, FILE: str(path)}, capture_output=True, check=True)
            self.assertNotIn(secret.encode(), p.stdout + p.stderr)
            data = binary.read_bytes()
            self.assertIn(secret.encode(), data)
            self.assertNotIn(ignored.encode(), data)
            self.assertNotIn(secret.encode(), subprocess.check_output(["go", "version", "-m", binary]))
            subprocess.run(cmd, env=env, check=True)
            self.assertNotIn(secret.encode(), binary.read_bytes())


if __name__ == "__main__":
    unittest.main()
