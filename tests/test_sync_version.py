"""Exercise version checks and writes exclusively in disposable copies."""
import json
from pathlib import Path
import shutil
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))
import sync_version as version


class SyncVersionTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.manifest = self.root / "version.json"
        self.base = version.load_version_manifest(ROOT)
        self.lock = self.root / version.CARGO_LOCK_TARGET
        self.release = self.root / version.RELEASE_CONFIG
        for rel in [*version.JSON_VERSION_TARGETS, version.CARGO_TOML_TARGET,
                    version.CARGO_LOCK_TARGET, version.INFO_PLIST_TARGET,
                    version.GO_VERSION_TARGET, version.RELEASE_CONFIG]:
            dest = self.root / rel
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / rel, dest)
        self.set_manifest()

    def set_manifest(self, **changes):
        self.manifest.write_text(json.dumps({**self.base, **changes}), encoding="utf-8")

    def snapshot(self):
        return {p: p.read_bytes() for p in self.root.rglob("*") if p.is_file()}

    def test_invalid_manifest_stops_before_writes(self):
        for key, values in {
            "version": ["v1.2.3", "1.2", "0.1.2-dev", "01.0.1", "0.1.00", "0.1.2\n", "１.2.3", 1],
            "build": [True, False, 0, -1, "3", 3.1],
            "min_macos": ["13", "13.0.0.1", "13.beta", "013.0", True],
        }.items():
            for value in values:
                with self.subTest(key=key, value=value):
                    self.set_manifest(**{key: value})
                    before = self.snapshot()
                    with self.assertRaisesRegex(ValueError, key):
                        version.sync_all(self.root, write=True)
                    self.assertEqual(before, self.snapshot())

    def test_check_write_and_idempotence(self):
        self.set_manifest(version="23.45.67", build=9999, min_macos="15.1.2")
        before = self.snapshot()
        ok, messages = version.sync_all(self.root, write=False)
        self.assertFalse(ok)
        self.assertEqual(before, self.snapshot())
        self.assertIn(version.CARGO_LOCK_TARGET, "\n".join(messages))
        self.assertIn(version.RELEASE_CONFIG, "\n".join(messages))
        ok, messages = version.sync_all(self.root, write=True)
        self.assertTrue(ok, messages)
        expected_lock = before[self.lock].replace(
            f'name = "homeroll-desktop"\nversion = "{self.base["version"]}"'.encode(),
            b'name = "homeroll-desktop"\nversion = "23.45.67"',
        )
        self.assertEqual(expected_lock, self.lock.read_bytes())
        expected_config = json.loads(before[self.release])
        expected_config["bundle"]["macOS"]["minimumSystemVersion"] = "15.1.2"
        self.assertEqual(json.loads(self.release.read_bytes()), expected_config)
        self.assertEqual(version.sync_all(self.root, write=False), (True, []))
        self.assertEqual(version.sync_all(self.root, write=True), (True, []))

    def test_unknown_or_duplicate_cargo_package_is_not_rewritten(self):
        contents = self.lock.read_text(encoding="utf-8")
        for body in [contents.replace("homeroll-desktop", "other"), contents * 2]:
            self.lock.write_text(body, encoding="utf-8")
            ok, _ = version.sync_all(self.root, write=True)
            self.assertFalse(ok)
            self.assertEqual(body, self.lock.read_text(encoding="utf-8"))

    def test_missing_release_field_is_restored(self):
        data = json.loads(self.release.read_bytes())
        del data["bundle"]["macOS"]["minimumSystemVersion"]
        self.release.write_text(json.dumps(data), encoding="utf-8")
        self.assertFalse(version.sync_all(self.root, write=False)[0])
        self.assertTrue(version.sync_all(self.root, write=True)[0])
        self.assertTrue(version.sync_all(self.root, write=False)[0])


if __name__ == "__main__":
    unittest.main()
