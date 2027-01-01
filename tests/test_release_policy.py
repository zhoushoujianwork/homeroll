"""Exercise actual hooks against disposable local remotes only."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
POLICY = ROOT / "scripts/release_policy.py"


class ReleasePolicy(unittest.TestCase):
    def run_cmd(self, *args, reject=False, **env):
        result = subprocess.run(args, cwd=self.repo, text=True, capture_output=True,
                                env={**self.env, **env})
        self.assertEqual(result.returncode == 0, not reject, (args, result.stderr))
        return result.stdout.strip()

    def git(self, *args, **kw):
        return self.run_cmd("git", *args, **kw)

    def policy(self, action, **kw):
        return self.run_cmd(sys.executable, "-B", str(POLICY), action, **kw)

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = Path(tmp.name)
        self.env = {k: v for k, v in os.environ.items() if not k.startswith(("GIT_", "ROLLMORI_"))}
        self.env.update(GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull)
        remote = self.repo / "remote.git"
        self.git("init", "--bare", str(remote))
        self.repo = self.repo / "client"
        self.repo.mkdir()
        self.git("init", "-b", "dev")
        self.git("config", "user.name", "Fixture")
        self.git("config", "user.email", "test@example.invalid")
        self.git("remote", "add", "origin", str(remote))
        self.file = self.repo / "version.json"
        self.file.write_text(json.dumps(dict(version="1.2.3", build=5)))
        (self.repo / "scripts").mkdir()
        (self.repo / "scripts/sync_version.py").write_text("import sys\nassert sys.argv[1:] == ['--check']\n")
        self.git("add", "version.json", "scripts/sync_version.py")
        self.git("commit", "-m", "fixture")
        self.policy("install")
        self.policy("install")
        self.git("push", "origin", "dev")
        self.auth = dict(ROLLMORI_RELEASE_VERSION="1.2.3")

    def test_precommit(self):
        self.file.write_text(json.dumps(dict(version="1.2.4", build=5)))
        self.git("add", "version.json")
        self.git("commit", "-m", "unchanged build", reject=True, ROLLMORI_RELEASE_VERSION="1.2.4")
        self.file.write_text(json.dumps(dict(version="1.2.4", build=6)))
        self.git("add", "version.json")
        self.git("commit", "-m", "implicit", reject=True)
        self.git("commit", "-m", "explicit", ROLLMORI_RELEASE_VERSION="1.2.4")

    def test_delivery(self):
        self.policy("dev")
        self.file.write_text("dirty")
        self.policy("dev", reject=True)
        self.git("restore", "version.json")
        self.git("commit", "--allow-empty", "-m", "ahead")
        self.policy("dev", reject=True)

    def test_release(self):
        self.git("push", "origin", "dev:main", reject=True, **self.auth)
        self.git("switch", "-c", "main")
        self.git("push", "origin", "main", reject=True)
        self.git("push", "origin", "main", **self.auth)
        tag = "v1.2.3"
        self.git("tag", tag)
        self.git("push", "origin", tag, reject=True, **self.auth)
        self.git("tag", "-d", tag)
        self.git("tag", "-a", tag, "-m", "test")
        self.git("tag", "-a", "v1.2.4", "-m", "wrong version")
        self.git("push", "origin", "v1.2.4", reject=True, **self.auth)
        self.git("push", "origin", tag, reject=True)
        self.git("push", "origin", tag, **self.auth)
        self.policy("ci", GITHUB_REF="refs/tags/" + tag)
        self.policy("ci", GITHUB_REF="refs/heads/main", reject=True)
        self.git("push", "origin", ":" + tag, reject=True, **self.auth)
        self.git("switch", "dev")
        self.git("commit", "--allow-empty", "-m", "newer")
        self.git("push", "origin", "dev")
        self.git("switch", "main")
        self.git("merge", "--ff-only", "dev")
        self.git("push", "origin", "main", **self.auth)
        self.git("switch", "--detach", tag)
        self.policy("ci", GITHUB_REF="refs/tags/" + tag, reject=True)

    def test_workflow(self):
        workflow = (ROOT / ".github/workflows/release.yml").read_text()
        self.assertIn("tags: ['v*']", workflow)
        for forbidden in ("workflow_dispatch:", "branches:", "git tag -a", "git push"):
            self.assertNotIn(forbidden, workflow)
        self.assertEqual(workflow.count("scripts/release_policy.py ci"), 2)
        self.assertIn("--verify-tag", workflow)


if __name__ == "__main__":
    unittest.main()
