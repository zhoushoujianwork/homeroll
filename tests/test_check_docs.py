"""Exercise the public documentation checker with synthetic files only."""
from pathlib import Path
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "scripts"))
from check_docs import check


class CheckDocsTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve() / "repo"
        (self.root / "docs").mkdir(parents=True)
        (self.root / ".claude").mkdir()
        (self.root / ".agents/skills").mkdir(parents=True)
        for name in ("README.md", "CONTRIBUTING.md", "AGENTS.md"):
            (self.root / name).touch()
        (self.root / "CLAUDE.md").symlink_to("AGENTS.md")
        (self.root / ".claude/skills").symlink_to("../.agents/skills")
        self.page = self.root / "docs/guide.md"
        self.index = self.root / "docs/README.md"
        self.page.touch()
        self.index.write_text("[Guide](guide.md)\n", encoding="utf-8")

    def test_links_and_examples(self):
        (self.root / "docs/a b.md").touch()
        self.index.write_text("[Guide](guide.md) [Other](a%20b.md)", encoding="utf-8")
        self.page.write_text("""[root](../README.md#heading) [dir](../docs)
[external](https://example.org) [anchor](#here) [mail](mailto:abc@example.org)
[space](<a b.md>) [encoded](a%20b.md?mode=raw "title")
`[example](missing)` ``[example](missing)``
````md
```
[example](missing)
````
~~~text
[example](missing)
~~~
""", encoding="utf-8")
        self.assertEqual(list(check(self.root)), [])

    def test_links_must_exist_and_stay_in_repo(self):
        (self.root.parent / "outside.md").touch()
        (self.root / "outside").symlink_to("../outside.md")
        self.page.write_text("""# Intro
[bad](missing.md) ![image](absent.png)
[reference]: ../../outside.md
[encoded](%2e%2e/%2e%2e/outside.md)
[alias](../outside)
""", encoding="utf-8")
        errors = list(check(self.root))
        self.assertEqual([e.split(":")[1] for e in errors], ["2", "2", "3", "4", "5"])
        self.assertEqual(sum("outside repository" in e for e in errors), 3)

    def test_unlisted_guide(self):
        self.index.write_text("`[Guide](guide.md)`", encoding="utf-8")
        self.assertEqual(list(check(self.root)), ["docs/README.md:1: add a link to guide.md"])
        self.index.write_text("[Guide](./guide.md#section)", encoding="utf-8")
        self.assertEqual(list(check(self.root)), [])

    def test_local_paths_in_examples(self):
        self.page.write_text("`/Users/example/photos`\n~~~\n/Volumes/dev/github/repo\n~~~\n", encoding="utf-8")
        errors = list(check(self.root))
        self.assertEqual(len(errors), 2)
        self.assertTrue(all("machine-specific" in e and "/Users/" not in e for e in errors))

    def test_optional_root_docs_checked_when_present(self):
        (self.root / "README.zh-CN.md").write_text("[broken](nope.md)\n", encoding="utf-8")
        (self.root / "SECURITY.md").write_text("[ok](docs/guide.md)\n", encoding="utf-8")
        errors = list(check(self.root))
        self.assertEqual(errors, ["README.zh-CN.md:1: missing link target nope.md"])

    def test_symlinks_are_exact_and_live(self):
        alias = self.root / "CLAUDE.md"
        alias.unlink()
        alias.symlink_to(self.root / "AGENTS.md")
        (self.root / ".agents/skills").rmdir()
        self.assertEqual(len(list(check(self.root))), 2)
        alias.unlink()
        alias.touch()
        self.assertEqual(len(list(check(self.root))), 2)


if __name__ == "__main__":
    unittest.main()
