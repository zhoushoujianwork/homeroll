"""Verify that signing failure cannot replace the installed Core."""
import os
import pathlib
import platform
import shutil
import subprocess
import tempfile
import unittest


INSTALLER = pathlib.Path(__file__).resolve().parents[1] / "scripts" / "install-core.sh"


@unittest.skipUnless(platform.system() == "Darwin", "macOS codesign required")
class SignedCoreInstallTest(unittest.TestCase):
    def test_publish_after_signing_and_preserve_on_failure(self):
        with tempfile.TemporaryDirectory(prefix="hr-core-install-") as directory:
            root = pathlib.Path(directory)
            dest = root / "homeroll-core"
            source = root / "new-core"
            shutil.copyfile("/usr/bin/true", source)
            env = dict(os.environ, DEV_SIGN_IDENTITY="-")
            subprocess.run([INSTALLER, source, dest], env=env, check=True)
            original = dest.read_bytes()
            old_inode = dest.stat().st_ino

            shutil.copyfile("/usr/bin/false", source)
            env["DEV_SIGN_IDENTITY"] = "RollMori Test Identity That Does Not Exist"
            failed = subprocess.run([INSTALLER, source, dest], env=env, capture_output=True)
            self.assertNotEqual(failed.returncode, 0)
            self.assertEqual(dest.read_bytes(), original)
            self.assertEqual(dest.stat().st_ino, old_inode)

            env["DEV_SIGN_IDENTITY"] = "-"
            subprocess.run([INSTALLER, source, dest], env=env, check=True)
            subprocess.run(["/usr/bin/codesign", "--verify", "--strict",
                            "-R=identifier \"com.homeroll.core\"", dest], check=True)
            self.assertNotEqual(dest.stat().st_ino, old_inode)
            self.assertNotEqual(dest.read_bytes(), original)
            self.assertEqual(list(root.glob(".homeroll-core.*")), [])


if __name__ == "__main__":
    unittest.main()
